package ports

import (
	"context"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type RetrievalService interface {
	SearchTables(ctx context.Context, query string, limit int) ([]domain.ScoredTable, error)
	GetSchema(ctx context.Context, tables []string) ([]domain.Table, error)
	SearchDocs(ctx context.Context, query string, limit int) ([]domain.ScoredChunk, error)
}

type SQLService interface {
	GenerateSQL(ctx context.Context, question string, tables []string) (GenerateResult, error)
	ValidateSQL(ctx context.Context, sql string) (domain.ValidatedQuery, error)
	ExplainQuery(ctx context.Context, sql string) (ExplainResult, error)
	RunQuery(ctx context.Context, sql string, maxRows int) (domain.QueryResult, error)
}

type GenerateResult struct {
	Generated domain.GeneratedSQL
	Validated *domain.ValidatedQuery
	// Plan is the planner estimate for Validated; set whenever Validated is.
	Plan *domain.Plan
	// Rejection is set when the final attempt still failed the guard, the planner or the cost limit.
	Rejection *domain.RejectError
}

type ExplainResult struct {
	Query domain.ValidatedQuery
	Plan  domain.Plan
}

type Document struct {
	Source  string
	Content string
}

type IndexService interface {
	IndexSchema(ctx context.Context) (IndexReport, error)
	IngestDocs(ctx context.Context, docs []Document) (IndexReport, error)
	// SyncDocs ingests docs as the complete set, removing chunks of sources not in it.
	SyncDocs(ctx context.Context, docs []Document) (IndexReport, error)
	Stats(ctx context.Context) (Stats, error)
}

type IndexReport struct {
	Total     int
	Embedded  int
	Unchanged int
	Deleted   int
}

type Stats struct {
	EmbedModel string
	EmbedDim   int
	Tables     int
	Columns    int
	Sources    int
	Chunks     int
}
