package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

// fakeEmbedder maps each known word to its own axis, so similarity is fully predictable in tests.
type fakeEmbedder struct {
	vocab []string
	calls int
	err   error
}

func (f *fakeEmbedder) Model() string { return "fake" }
func (f *fakeEmbedder) Dim() int      { return len(f.vocab) }
func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, len(f.vocab))
		for j, w := range f.vocab {
			if strings.Contains(strings.ToLower(t), w) {
				v[j] = 1
			}
		}
		out[i] = v
	}
	return out, nil
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i] * b[i])
		na += float64(a[i] * a[i])
		nb += float64(b[i] * b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (sqrt(na) * sqrt(nb))
}

func sqrt(x float64) float64 {
	z := x
	for i := 0; i < 30; i++ {
		z -= (z*z - x) / (2 * z)
	}
	return z
}

type fakeSchemaIndex struct {
	entries map[domain.SchemaEntryKey]domain.SchemaEntry
	vectors map[domain.SchemaEntryKey][]float32
	upserts int
}

func newFakeSchemaIndex() *fakeSchemaIndex {
	return &fakeSchemaIndex{entries: map[domain.SchemaEntryKey]domain.SchemaEntry{}, vectors: map[domain.SchemaEntryKey][]float32{}}
}

func (f *fakeSchemaIndex) Hashes(context.Context) (map[domain.SchemaEntryKey]string, error) {
	out := map[domain.SchemaEntryKey]string{}
	for k, e := range f.entries {
		out[k] = e.ContentHash
	}
	return out, nil
}

func (f *fakeSchemaIndex) Upsert(_ context.Context, es []domain.SchemaEntry, vs [][]float32) error {
	for i, e := range es {
		f.entries[e.Key()] = e
		f.vectors[e.Key()] = vs[i]
		f.upserts++
	}
	return nil
}

func (f *fakeSchemaIndex) DeleteExcept(_ context.Context, keep []domain.SchemaEntryKey) (int, error) {
	k := map[domain.SchemaEntryKey]bool{}
	for _, x := range keep {
		k[x] = true
	}
	n := 0
	for key := range f.entries {
		if !k[key] {
			delete(f.entries, key)
			delete(f.vectors, key)
			n++
		}
	}
	return n, nil
}

func (f *fakeSchemaIndex) Search(_ context.Context, v []float32, limit int) ([]domain.SchemaHit, error) {
	var out []domain.SchemaHit
	for k, e := range f.entries {
		out = append(out, domain.SchemaHit{Entry: e, Score: cosine(v, f.vectors[k])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeSchemaIndex) Count(context.Context) (int, int, error) {
	t, c := 0, 0
	for _, e := range f.entries {
		if e.Kind == "table" {
			t++
		} else {
			c++
		}
	}
	return t, c, nil
}

type fakeDocIndex struct {
	chunks  map[string]map[int]domain.DocChunk
	vectors map[string]map[int][]float32
	embeds  int
}

func newFakeDocIndex() *fakeDocIndex {
	return &fakeDocIndex{chunks: map[string]map[int]domain.DocChunk{}, vectors: map[string]map[int][]float32{}}
}

func (f *fakeDocIndex) Hashes(_ context.Context, source string) (map[int]string, error) {
	out := map[int]string{}
	for i, c := range f.chunks[source] {
		out[i] = c.ContentHash
	}
	return out, nil
}

func (f *fakeDocIndex) Upsert(_ context.Context, cs []domain.DocChunk, vs [][]float32) error {
	for i, c := range cs {
		if f.chunks[c.Source] == nil {
			f.chunks[c.Source] = map[int]domain.DocChunk{}
			f.vectors[c.Source] = map[int][]float32{}
		}
		f.chunks[c.Source][c.Index] = c
		f.vectors[c.Source][c.Index] = vs[i]
		f.embeds++
	}
	return nil
}

func (f *fakeDocIndex) DeleteFrom(_ context.Context, source string, from int) (int, error) {
	n := 0
	for i := range f.chunks[source] {
		if i >= from {
			delete(f.chunks[source], i)
			n++
		}
	}
	return n, nil
}

func (f *fakeDocIndex) DeleteSourcesExcept(_ context.Context, keep []string) (int, error) {
	k := map[string]bool{}
	for _, s := range keep {
		k[s] = true
	}
	n := 0
	for s, cs := range f.chunks {
		if !k[s] {
			n += len(cs)
			delete(f.chunks, s)
			delete(f.vectors, s)
		}
	}
	return n, nil
}

func (f *fakeDocIndex) Search(_ context.Context, v []float32, limit int) ([]domain.ScoredChunk, error) {
	var out []domain.ScoredChunk
	for s, cs := range f.chunks {
		for i, c := range cs {
			out = append(out, domain.ScoredChunk{Chunk: c, Score: cosine(v, f.vectors[s][i])})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeDocIndex) Count(context.Context) (int, int, error) {
	n := 0
	for _, cs := range f.chunks {
		n += len(cs)
	}
	return len(f.chunks), n, nil
}

type fakeIntrospector struct{ tables []domain.Table }

func (f *fakeIntrospector) ListTables(context.Context) ([]domain.Table, error) { return f.tables, nil }

// fakeGuard allows public.* except names in deny, and rejects SQL containing "DELETE".
type fakeGuard struct{ deny map[string]bool }

func (g *fakeGuard) AllowsTable(q string) bool {
	return strings.HasPrefix(q, "public.") && !g.deny[q]
}

func (g *fakeGuard) Validate(sql string, maxRows int) (domain.ValidatedQuery, error) {
	if strings.Contains(strings.ToUpper(sql), "DELETE") {
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectStatementType, "only SELECT is allowed, got DeleteStmt")
	}
	if strings.Contains(sql, "payroll") {
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectTable, "table public.payroll is not in the allowlist")
	}
	return domain.ValidatedQuery{Original: sql, SQL: sql + " LIMIT " + itoa(maxRows), Tables: []string{"public.transactions"}}, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

type fakePlanner struct {
	cost float64
	seen []string
	// fail, when set, decides per SQL whether Explain errors.
	fail func(sql string) error
}

func (p *fakePlanner) Explain(_ context.Context, sql string) (domain.Plan, error) {
	p.seen = append(p.seen, sql)
	if p.fail != nil {
		if err := p.fail(sql); err != nil {
			return domain.Plan{}, err
		}
	}
	return domain.Plan{TotalCost: p.cost, PlanRows: 10, Raw: "[]"}, nil
}

type fakeExecutor struct {
	seen    []string
	maxRows []int
	err     error
}

func (e *fakeExecutor) Execute(_ context.Context, sql string, maxRows int) (domain.QueryResult, error) {
	e.seen = append(e.seen, sql)
	e.maxRows = append(e.maxRows, maxRows)
	if e.err != nil {
		return domain.QueryResult{}, e.err
	}
	return domain.QueryResult{SQL: sql, Columns: []string{"n"}, Rows: [][]any{{1}}, RowCount: 1}, nil
}

type fakeAudit struct{ records []domain.AuditRecord }

func (a *fakeAudit) Record(_ context.Context, r domain.AuditRecord) error {
	a.records = append(a.records, r)
	return nil
}

type fakeGenerator struct {
	responses []string
	errs      []error // errs[i], when set, is returned instead of responses[i]
	requests  []ports.GenerateRequest
}

func (g *fakeGenerator) Generate(_ context.Context, req ports.GenerateRequest) (domain.GeneratedSQL, error) {
	g.requests = append(g.requests, req)
	i := len(g.requests) - 1
	if i < len(g.errs) && g.errs[i] != nil {
		return domain.GeneratedSQL{}, g.errs[i]
	}
	sql := g.responses[min(i, len(g.responses)-1)]
	return domain.GeneratedSQL{Question: req.Question, SQL: sql, Explanation: "because"}, nil
}

type fakeChunker struct{}

// Chunk splits on blank lines so tests can control chunk boundaries.
func (fakeChunker) Chunk(source, text string) ([]domain.DocChunk, error) {
	var out []domain.DocChunk
	for _, p := range strings.Split(text, "\n\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, domain.DocChunk{Source: source, Index: len(out), Content: p, TokenCount: len(strings.Fields(p))})
		}
	}
	return out, nil
}

func paymentsTables() []domain.Table {
	return []domain.Table{
		{Schema: "public", Name: "transactions", Comment: "payment transactions",
			Columns: []domain.Column{{Name: "id", DataType: "uuid"}, {Name: "merchant_id", DataType: "bigint"}, {Name: "failure_code", DataType: "text", Comment: "failure reason"}},
			ForeignKeys: []domain.ForeignKey{
				{Column: "merchant_id", RefSchema: "public", RefTable: "merchants", RefColumn: "id"},
				{Column: "failure_code", RefSchema: "public", RefTable: "failure_codes", RefColumn: "code"},
			}},
		{Schema: "public", Name: "merchants", Comment: "merchant directory", Columns: []domain.Column{{Name: "id", DataType: "bigint"}, {Name: "name", DataType: "text"}}},
		{Schema: "public", Name: "failure_codes", Comment: "network response codes", Columns: []domain.Column{{Name: "code", DataType: "text"}}},
		{Schema: "public", Name: "users", Comment: "app users", Columns: []domain.Column{{Name: "id", DataType: "bigint"}, {Name: "kyc_tier", DataType: "text"}}},
		{Schema: "public", Name: "payroll", Comment: "salaries of payment staff", Columns: []domain.Column{{Name: "amount", DataType: "bigint"}}},
		{Schema: "hr", Name: "salaries", Comment: "payment salaries", Columns: []domain.Column{{Name: "amount", DataType: "bigint"}}},
	}
}

var vocab = []string{"payment", "merchant", "user", "failure", "kyc", "refund", "salar", "code"}
