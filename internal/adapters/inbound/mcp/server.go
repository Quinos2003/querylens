// Package mcp exposes the querylens services as MCP tools.
package mcp

import (
	"context"
	"errors"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

const instructions = `querylens gives read-only, validated access to a PostgreSQL database.
Typical flow: search_tables to find relevant tables, get_schema for their columns, then either write SQL yourself
or call generate_sql, check it with explain_query, and execute it with run_query.
search_docs returns business definitions and runbook notes. Every query is validated and runs read-only with a row cap;
rejections explain what to change.`

type Services struct {
	Retrieval ports.RetrievalService
	SQL       ports.SQLService
}

func NewServer(svc Services, version string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "querylens", Version: version}, &sdk.ServerOptions{Instructions: instructions})
	h := handlers{svc: svc}

	sdk.AddTool(s, &sdk.Tool{
		Name:        "search_tables",
		Description: "Find the tables most relevant to a natural-language question, ranked by semantic similarity. Tables reached only through a foreign key of a ranked table are marked via_foreign_key; include them when you need a join.",
	}, h.searchTables)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "get_schema",
		Description: "Get columns, types, nullability, primary and foreign keys, comments and sample values for the named tables. Names may be schema-qualified or bare (default schema).",
	}, h.getSchema)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "search_docs",
		Description: "Search ingested documentation (data dictionary, runbooks) for business definitions and context, e.g. how a metric is defined.",
	}, h.searchDocs)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "generate_sql",
		Description: "Turn a question into a PostgreSQL SELECT using the relevant schemas and docs. valid=true means it passed the safety guard and Postgres planned it within the cost limit; nothing is executed. Review the SQL, then call run_query.",
	}, h.generateSQL)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "validate_sql",
		Description: "Check SQL against the safety rules without touching the database. Returns the normalised SQL that would run (with the row LIMIT applied) or the reason it was rejected.",
	}, h.validateSQL)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "explain_query",
		Description: "Validate SQL and return the Postgres planner's estimated cost and row count without executing it. Warns when run_query would reject the query for cost.",
	}, h.explainQuery)
	sdk.AddTool(s, &sdk.Tool{
		Name:        "run_query",
		Description: "Validate and execute a read-only SELECT. Returns columns and rows, capped at max_rows. Rejected queries return a reason you can act on.",
	}, h.runQuery)
	return s
}

type handlers struct{ svc Services }

type searchInput struct {
	Query string `json:"query" jsonschema:"natural-language description of the data you need"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum results, default 5, at most 20"`
}

type tableHit struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Score          float64  `json:"score,omitempty"`
	MatchedColumns []string `json:"matched_columns,omitempty"`
	ViaForeignKey  bool     `json:"via_foreign_key,omitempty"`
}

type searchTablesOutput struct {
	Tables []tableHit `json:"tables"`
}

func (h handlers) searchTables(ctx context.Context, _ *sdk.CallToolRequest, in searchInput) (*sdk.CallToolResult, searchTablesOutput, error) {
	found, err := h.svc.Retrieval.SearchTables(ctx, in.Query, in.Limit)
	if err != nil {
		return nil, searchTablesOutput{}, err
	}
	out := searchTablesOutput{Tables: make([]tableHit, 0, len(found))}
	for _, t := range found {
		out.Tables = append(out.Tables, tableHit{Name: t.QualifiedName(), Description: t.Description, Score: round(t.Score), MatchedColumns: t.MatchedVia, ViaForeignKey: t.Expanded})
	}
	return nil, out, nil
}

type getSchemaInput struct {
	Tables []string `json:"tables" jsonschema:"table names, e.g. public.transactions or transactions"`
}

type column struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Nullable     bool     `json:"nullable"`
	PrimaryKey   bool     `json:"primary_key,omitempty"`
	Comment      string   `json:"comment,omitempty"`
	SampleValues []string `json:"sample_values,omitempty"`
}

type foreignKey struct {
	Column     string `json:"column"`
	References string `json:"references"`
}

type tableSchema struct {
	Name        string       `json:"name"`
	Comment     string       `json:"comment,omitempty"`
	Columns     []column     `json:"columns"`
	ForeignKeys []foreignKey `json:"foreign_keys,omitempty"`
}

type getSchemaOutput struct {
	Tables  []tableSchema `json:"tables"`
	Warning string        `json:"warning,omitempty"`
}

func (h handlers) getSchema(ctx context.Context, _ *sdk.CallToolRequest, in getSchemaInput) (*sdk.CallToolResult, getSchemaOutput, error) {
	tables, err := h.svc.Retrieval.GetSchema(ctx, in.Tables)
	out := getSchemaOutput{Tables: make([]tableSchema, 0, len(tables))}
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) || len(tables) == 0 {
			return nil, getSchemaOutput{}, err
		}
		out.Warning = err.Error()
	}
	for _, t := range tables {
		ts := tableSchema{Name: t.QualifiedName(), Comment: t.Comment, Columns: make([]column, 0, len(t.Columns))}
		for _, c := range t.Columns {
			ts.Columns = append(ts.Columns, column{Name: c.Name, Type: c.DataType, Nullable: c.Nullable, PrimaryKey: c.IsPrimaryKey, Comment: c.Comment, SampleValues: c.SampleValues})
		}
		for _, fk := range t.ForeignKeys {
			ts.ForeignKeys = append(ts.ForeignKeys, foreignKey{Column: fk.Column, References: fk.RefSchema + "." + fk.RefTable + "." + fk.RefColumn})
		}
		out.Tables = append(out.Tables, ts)
	}
	return nil, out, nil
}

type docHit struct {
	Source  string  `json:"source"`
	Heading string  `json:"heading,omitempty"`
	Content string  `json:"content"`
	Score   float64 `json:"score"`
}

type searchDocsOutput struct {
	Chunks []docHit `json:"chunks"`
}

func (h handlers) searchDocs(ctx context.Context, _ *sdk.CallToolRequest, in searchInput) (*sdk.CallToolResult, searchDocsOutput, error) {
	hits, err := h.svc.Retrieval.SearchDocs(ctx, in.Query, in.Limit)
	if err != nil {
		return nil, searchDocsOutput{}, err
	}
	out := searchDocsOutput{Chunks: make([]docHit, 0, len(hits))}
	for _, c := range hits {
		out.Chunks = append(out.Chunks, docHit{Source: c.Chunk.Source, Heading: c.Chunk.Heading, Content: c.Chunk.Content, Score: round(c.Score)})
	}
	return nil, out, nil
}

type generateInput struct {
	Question string   `json:"question" jsonschema:"the question to answer from the database"`
	Tables   []string `json:"tables,omitempty" jsonschema:"optional tables to use; found by search_tables when omitted"`
}

type rejection struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

type generateOutput struct {
	SQL         string     `json:"sql"`
	Explanation string     `json:"explanation"`
	Tables      []string   `json:"tables,omitempty"`
	Valid       bool       `json:"valid"`
	EstCost     *float64   `json:"estimated_cost,omitempty"`
	Warnings    []string   `json:"warnings,omitempty"`
	Rejection   *rejection `json:"rejection,omitempty"`
}

func (h handlers) generateSQL(ctx context.Context, _ *sdk.CallToolRequest, in generateInput) (*sdk.CallToolResult, generateOutput, error) {
	res, err := h.svc.SQL.GenerateSQL(ctx, in.Question, in.Tables)
	if err != nil {
		return nil, generateOutput{}, err
	}
	out := generateOutput{SQL: res.Generated.SQL, Explanation: res.Generated.Explanation, Tables: res.Generated.Tables}
	if res.Validated != nil {
		out.SQL, out.Valid, out.Warnings = res.Validated.SQL, true, res.Validated.Warnings
	}
	if res.Plan != nil {
		cost := res.Plan.TotalCost
		out.EstCost = &cost
	}
	if res.Rejection != nil {
		out.Rejection = &rejection{Code: string(res.Rejection.Code), Reason: res.Rejection.Reason}
	}
	return nil, out, nil
}

type sqlInput struct {
	SQL string `json:"sql" jsonschema:"a single PostgreSQL SELECT statement"`
}

type validateOutput struct {
	Valid     bool       `json:"valid"`
	SQL       string     `json:"sql,omitempty"`
	Tables    []string   `json:"tables,omitempty"`
	Warnings  []string   `json:"warnings,omitempty"`
	Rejection *rejection `json:"rejection,omitempty"`
}

// validateSQL reports a rejection as a normal result: answering "is this valid" with "no" is not a tool failure.
func (h handlers) validateSQL(ctx context.Context, _ *sdk.CallToolRequest, in sqlInput) (*sdk.CallToolResult, validateOutput, error) {
	v, err := h.svc.SQL.ValidateSQL(ctx, in.SQL)
	if r, ok := domain.AsReject(err); ok {
		return nil, validateOutput{Rejection: &rejection{Code: string(r.Code), Reason: r.Reason}}, nil
	}
	if err != nil {
		return nil, validateOutput{}, err
	}
	return nil, validateOutput{Valid: true, SQL: v.SQL, Tables: v.Tables, Warnings: v.Warnings}, nil
}

type explainOutput struct {
	SQL           string   `json:"sql"`
	TotalCost     float64  `json:"total_cost"`
	EstimatedRows float64  `json:"estimated_rows"`
	Warnings      []string `json:"warnings,omitempty"`
	Plan          string   `json:"plan"`
}

func (h handlers) explainQuery(ctx context.Context, _ *sdk.CallToolRequest, in sqlInput) (*sdk.CallToolResult, explainOutput, error) {
	res, err := h.svc.SQL.ExplainQuery(ctx, in.SQL)
	if err != nil {
		return nil, explainOutput{}, err
	}
	return nil, explainOutput{SQL: res.Query.SQL, TotalCost: res.Plan.TotalCost, EstimatedRows: res.Plan.PlanRows, Warnings: res.Query.Warnings, Plan: res.Plan.Raw}, nil
}

type runInput struct {
	SQL     string `json:"sql" jsonschema:"a single PostgreSQL SELECT statement"`
	MaxRows int    `json:"max_rows,omitempty" jsonschema:"maximum rows to return; capped by the server limit"`
}

type runOutput struct {
	SQL        string   `json:"sql"`
	Columns    []string `json:"columns"`
	Rows       [][]any  `json:"rows"`
	RowCount   int      `json:"row_count"`
	Truncated  bool     `json:"truncated"`
	DurationMS int64    `json:"duration_ms"`
}

func (h handlers) runQuery(ctx context.Context, _ *sdk.CallToolRequest, in runInput) (*sdk.CallToolResult, runOutput, error) {
	res, err := h.svc.SQL.RunQuery(ctx, in.SQL, in.MaxRows)
	if err != nil {
		return nil, runOutput{}, err
	}
	rows := res.Rows
	if rows == nil {
		rows = [][]any{}
	}
	return nil, runOutput{SQL: res.SQL, Columns: res.Columns, Rows: rows, RowCount: res.RowCount, Truncated: res.Truncated, DurationMS: res.Duration.Round(time.Millisecond).Milliseconds()}, nil
}

func round(f float64) float64 {
	return float64(int64(f*1000+0.5)) / 1000
}
