package service

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

const (
	defaultSearchLimit = 5
	maxSearchLimit     = 20
	// Column hits are rolled up into tables, so fetch more raw hits than tables requested.
	candidateMultiplier = 4
)

type RetrievalConfig struct {
	MinScore      float64
	DefaultSchema string
}

type Retrieval struct {
	cfg          RetrievalConfig
	embedder     ports.Embedder
	schema       ports.SchemaIndex
	docs         ports.DocIndex
	introspector ports.SchemaIntrospector
	guard        ports.QueryGuard
}

var _ ports.RetrievalService = (*Retrieval)(nil)

func NewRetrieval(cfg RetrievalConfig, e ports.Embedder, s ports.SchemaIndex, d ports.DocIndex, i ports.SchemaIntrospector, g ports.QueryGuard) *Retrieval {
	if cfg.DefaultSchema == "" {
		cfg.DefaultSchema = "public"
	}
	return &Retrieval{cfg: cfg, embedder: e, schema: s, docs: d, introspector: i, guard: g}
}

// SearchTables ranks tables by similarity, rolling column hits up to their table and adding
// foreign-key targets of the ranked tables so the caller has what it needs to join.
func (r *Retrieval) SearchTables(ctx context.Context, query string, limit int) ([]domain.ScoredTable, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is empty", domain.ErrInvalidInput)
	}
	limit = clampLimit(limit)
	vec, err := r.embedOne(ctx, query)
	if err != nil {
		return nil, err
	}
	hits, err := r.schema.Search(ctx, vec, limit*candidateMultiplier)
	if err != nil {
		return nil, fmt.Errorf("search schema index: %w", err)
	}
	tables, err := r.allowedTables(ctx)
	if err != nil {
		return nil, err
	}

	byName := map[string]*domain.ScoredTable{}
	for _, h := range hits {
		if h.Score < r.cfg.MinScore {
			continue
		}
		q := h.Entry.Schema + "." + h.Entry.Table
		t, ok := tables[q]
		if !ok {
			continue // stale index entry or not allowed
		}
		st := byName[q]
		if st == nil {
			st = &domain.ScoredTable{Schema: t.Schema, Name: t.Name, Description: t.Describe()}
			byName[q] = st
		}
		if h.Score > st.Score {
			st.Score = h.Score
		}
		if h.Entry.Kind == "column" {
			st.MatchedVia = append(st.MatchedVia, h.Entry.Column)
		}
	}

	ranked := make([]domain.ScoredTable, 0, len(byName))
	for _, st := range byName {
		ranked = append(ranked, *st)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		return ranked[i].QualifiedName() < ranked[j].QualifiedName()
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	seen := map[string]bool{}
	for _, st := range ranked {
		seen[st.QualifiedName()] = true
	}
	var expanded []domain.ScoredTable
	for _, st := range ranked {
		for _, fk := range tables[st.QualifiedName()].ForeignKeys {
			q := fk.RefSchema + "." + fk.RefTable
			ref, ok := tables[q]
			if !ok || seen[q] {
				continue
			}
			seen[q] = true
			expanded = append(expanded, domain.ScoredTable{Schema: ref.Schema, Name: ref.Name, Description: ref.Describe(), Expanded: true})
		}
	}
	sort.Slice(expanded, func(i, j int) bool { return expanded[i].QualifiedName() < expanded[j].QualifiedName() })
	if len(expanded) > maxSearchLimit {
		expanded = expanded[:maxSearchLimit]
	}
	return append(ranked, expanded...), nil
}

// GetSchema returns full definitions for the named tables. Names may be unqualified.
func (r *Retrieval) GetSchema(ctx context.Context, names []string) ([]domain.Table, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: no tables requested", domain.ErrInvalidInput)
	}
	tables, err := r.allowedTables(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.Table
	var missing []string
	seen := map[string]bool{}
	for _, n := range names {
		q := r.qualify(n)
		if seen[q] {
			continue
		}
		seen[q] = true
		t, ok := tables[q]
		if !ok {
			missing = append(missing, q)
			continue
		}
		out = append(out, t)
	}
	if len(missing) > 0 {
		return out, fmt.Errorf("%w: tables not found or not allowed: %s", domain.ErrNotFound, strings.Join(missing, ", "))
	}
	return out, nil
}

func (r *Retrieval) SearchDocs(ctx context.Context, query string, limit int) ([]domain.ScoredChunk, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("%w: query is empty", domain.ErrInvalidInput)
	}
	limit = clampLimit(limit)
	vec, err := r.embedOne(ctx, query)
	if err != nil {
		return nil, err
	}
	hits, err := r.docs.Search(ctx, vec, limit)
	if err != nil {
		return nil, fmt.Errorf("search doc index: %w", err)
	}
	out := hits[:0]
	for _, h := range hits {
		if h.Score >= r.cfg.MinScore {
			out = append(out, h)
		}
	}
	return out, nil
}

func (r *Retrieval) embedOne(ctx context.Context, text string) ([]float32, error) {
	vecs, err := r.embedder.Embed(ctx, []string{text})
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	if len(vecs) != 1 {
		return nil, fmt.Errorf("embed query: got %d vectors", len(vecs))
	}
	return vecs[0], nil
}

func (r *Retrieval) allowedTables(ctx context.Context) (map[string]domain.Table, error) {
	all, err := r.introspector.ListTables(ctx)
	if err != nil {
		return nil, fmt.Errorf("introspect: %w", err)
	}
	out := make(map[string]domain.Table, len(all))
	for _, t := range all {
		if r.guard.AllowsTable(t.QualifiedName()) {
			out[t.QualifiedName()] = t
		}
	}
	return out, nil
}

func (r *Retrieval) qualify(name string) string {
	name = strings.TrimSpace(name)
	if strings.Contains(name, ".") {
		return name
	}
	return r.cfg.DefaultSchema + "." + name
}

func clampLimit(n int) int {
	switch {
	case n <= 0:
		return defaultSearchLimit
	case n > maxSearchLimit:
		return maxSearchLimit
	}
	return n
}
