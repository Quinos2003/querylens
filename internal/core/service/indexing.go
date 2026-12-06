package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

type Indexer struct {
	embedder     ports.Embedder
	schema       ports.SchemaIndex
	docs         ports.DocIndex
	introspector ports.SchemaIntrospector
	chunker      ports.Chunker
	guard        ports.QueryGuard
}

var _ ports.IndexService = (*Indexer)(nil)

func NewIndexer(e ports.Embedder, s ports.SchemaIndex, d ports.DocIndex, i ports.SchemaIntrospector, c ports.Chunker, g ports.QueryGuard) *Indexer {
	return &Indexer{embedder: e, schema: s, docs: d, introspector: i, chunker: c, guard: g}
}

// IndexSchema embeds every allowed table and column, skipping entries whose description is unchanged
// and deleting entries for tables or columns that no longer exist or are no longer allowed.
func (x *Indexer) IndexSchema(ctx context.Context) (ports.IndexReport, error) {
	tables, err := x.introspector.ListTables(ctx)
	if err != nil {
		return ports.IndexReport{}, fmt.Errorf("introspect: %w", err)
	}
	var entries []domain.SchemaEntry
	for _, t := range tables {
		if !x.guard.AllowsTable(t.QualifiedName()) {
			continue
		}
		entries = append(entries, domain.SchemaEntry{Kind: "table", Schema: t.Schema, Table: t.Name, Description: t.Describe()})
		for _, c := range t.Columns {
			entries = append(entries, domain.SchemaEntry{Kind: "column", Schema: t.Schema, Table: t.Name, Column: c.Name, Description: t.DescribeColumn(c)})
		}
	}

	existing, err := x.schema.Hashes(ctx)
	if err != nil {
		return ports.IndexReport{}, fmt.Errorf("load hashes: %w", err)
	}
	keep := make([]domain.SchemaEntryKey, 0, len(entries))
	var changed []domain.SchemaEntry
	var texts []string
	for i := range entries {
		entries[i].ContentHash = x.hash(entries[i].Description)
		keep = append(keep, entries[i].Key())
		if existing[entries[i].Key()] != entries[i].ContentHash {
			changed = append(changed, entries[i])
			texts = append(texts, entries[i].Description)
		}
	}

	report := ports.IndexReport{Total: len(entries), Embedded: len(changed), Unchanged: len(entries) - len(changed)}
	if len(changed) > 0 {
		vecs, err := x.embedder.Embed(ctx, texts)
		if err != nil {
			return report, fmt.Errorf("embed schema: %w", err)
		}
		if err := x.schema.Upsert(ctx, changed, vecs); err != nil {
			return report, fmt.Errorf("store schema embeddings: %w", err)
		}
	}
	if report.Deleted, err = x.schema.DeleteExcept(ctx, keep); err != nil {
		return report, fmt.Errorf("prune schema embeddings: %w", err)
	}
	return report, nil
}

// IngestDocs chunks and embeds documents, re-embedding only chunks whose content changed.
func (x *Indexer) IngestDocs(ctx context.Context, docs []ports.Document) (ports.IndexReport, error) {
	var report ports.IndexReport
	for _, d := range docs {
		chunks, err := x.chunker.Chunk(d.Source, d.Content)
		if err != nil {
			return report, fmt.Errorf("chunk %s: %w", d.Source, err)
		}
		existing, err := x.docs.Hashes(ctx, d.Source)
		if err != nil {
			return report, fmt.Errorf("load hashes for %s: %w", d.Source, err)
		}
		var changed []domain.DocChunk
		var texts []string
		for i := range chunks {
			chunks[i].ContentHash = x.hash(chunks[i].Heading + "\x00" + chunks[i].Content)
			if existing[chunks[i].Index] != chunks[i].ContentHash {
				changed = append(changed, chunks[i])
				texts = append(texts, chunks[i].Content)
			}
		}
		report.Total += len(chunks)
		report.Embedded += len(changed)
		report.Unchanged += len(chunks) - len(changed)
		if len(changed) > 0 {
			vecs, err := x.embedder.Embed(ctx, texts)
			if err != nil {
				return report, fmt.Errorf("embed %s: %w", d.Source, err)
			}
			if err := x.docs.Upsert(ctx, changed, vecs); err != nil {
				return report, fmt.Errorf("store %s: %w", d.Source, err)
			}
		}
		n, err := x.docs.DeleteFrom(ctx, d.Source, len(chunks))
		if err != nil {
			return report, fmt.Errorf("prune %s: %w", d.Source, err)
		}
		report.Deleted += n
	}
	return report, nil
}

func (x *Indexer) SyncDocs(ctx context.Context, docs []ports.Document) (ports.IndexReport, error) {
	report, err := x.IngestDocs(ctx, docs)
	if err != nil {
		return report, err
	}
	keep := make([]string, len(docs))
	for i, d := range docs {
		keep[i] = d.Source
	}
	n, err := x.docs.DeleteSourcesExcept(ctx, keep)
	if err != nil {
		return report, fmt.Errorf("prune removed documents: %w", err)
	}
	report.Deleted += n
	return report, nil
}

func (x *Indexer) Stats(ctx context.Context) (ports.Stats, error) {
	s := ports.Stats{EmbedModel: x.embedder.Model(), EmbedDim: x.embedder.Dim()}
	var err error
	if s.Tables, s.Columns, err = x.schema.Count(ctx); err != nil {
		return s, err
	}
	if s.Sources, s.Chunks, err = x.docs.Count(ctx); err != nil {
		return s, err
	}
	return s, nil
}

// hash includes the model so switching embedding models re-embeds everything.
func (x *Indexer) hash(text string) string {
	sum := sha256.Sum256([]byte(x.embedder.Model() + "\x00" + text))
	return hex.EncodeToString(sum[:])
}
