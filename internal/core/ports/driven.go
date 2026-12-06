package ports

import (
	"context"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Model() string
	Dim() int
}

type SchemaIntrospector interface {
	// ListTables returns every table visible to the data role, with columns and foreign keys.
	ListTables(ctx context.Context) ([]domain.Table, error)
}

type SchemaIndex interface {
	Hashes(ctx context.Context) (map[domain.SchemaEntryKey]string, error)
	Upsert(ctx context.Context, entries []domain.SchemaEntry, vectors [][]float32) error
	DeleteExcept(ctx context.Context, keep []domain.SchemaEntryKey) (int, error)
	Search(ctx context.Context, vector []float32, limit int) ([]domain.SchemaHit, error)
	Count(ctx context.Context) (tables, columns int, err error)
}

type DocIndex interface {
	Hashes(ctx context.Context, source string) (map[int]string, error)
	Upsert(ctx context.Context, chunks []domain.DocChunk, vectors [][]float32) error
	DeleteFrom(ctx context.Context, source string, fromIndex int) (int, error)
	DeleteSourcesExcept(ctx context.Context, keep []string) (int, error)
	Search(ctx context.Context, vector []float32, limit int) ([]domain.ScoredChunk, error)
	Count(ctx context.Context) (sources, chunks int, err error)
}

type Chunker interface {
	Chunk(source, text string) ([]domain.DocChunk, error)
}

type GenerateRequest struct {
	Question string
	Tables   []domain.Table
	Docs     []domain.ScoredChunk
	// Feedback carries the guard's rejection of a previous attempt so the model can correct it.
	Feedback string
}

type SQLGenerator interface {
	Generate(ctx context.Context, req GenerateRequest) (domain.GeneratedSQL, error)
}

type QueryGuard interface {
	// Validate parses and checks sql against policy, adding or clamping LIMIT to maxRows.
	Validate(sql string, maxRows int) (domain.ValidatedQuery, error)
	// AllowsTable reports whether a schema-qualified table is in the allowlist.
	AllowsTable(qualified string) bool
}

type QueryPlanner interface {
	Explain(ctx context.Context, sql string) (domain.Plan, error)
}

type QueryExecutor interface {
	Execute(ctx context.Context, sql string, maxRows int) (domain.QueryResult, error)
}

type AuditLog interface {
	Record(ctx context.Context, rec domain.AuditRecord) error
}
