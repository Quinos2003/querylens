package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

type fakeRetrieval struct{}

func (fakeRetrieval) SearchTables(_ context.Context, q string, limit int) ([]domain.ScoredTable, error) {
	if q == "" {
		return nil, fmt.Errorf("%w: query is empty", domain.ErrInvalidInput)
	}
	return []domain.ScoredTable{
		{Schema: "public", Name: "transactions", Description: "payments", Score: 0.81234, MatchedVia: []string{"status"}},
		{Schema: "public", Name: "merchants", Description: "merchants", Expanded: true},
	}, nil
}

func (fakeRetrieval) GetSchema(_ context.Context, names []string) ([]domain.Table, error) {
	t := domain.Table{Schema: "public", Name: "transactions", Columns: []domain.Column{{Name: "id", DataType: "uuid", IsPrimaryKey: true}},
		ForeignKeys: []domain.ForeignKey{{Column: "merchant_id", RefSchema: "public", RefTable: "merchants", RefColumn: "id"}}}
	if len(names) > 1 {
		return []domain.Table{t}, fmt.Errorf("%w: tables not found or not allowed: public.payroll", domain.ErrNotFound)
	}
	return []domain.Table{t}, nil
}

func (fakeRetrieval) SearchDocs(context.Context, string, int) ([]domain.ScoredChunk, error) {
	return []domain.ScoredChunk{{Chunk: domain.DocChunk{Source: "dict.md", Heading: "Money", Content: "paise"}, Score: 0.5}}, nil
}

type fakeSQL struct{ lastMaxRows int }

func (fakeSQL) GenerateSQL(_ context.Context, q string, _ []string) (ports.GenerateResult, error) {
	if q == "delete please" {
		return ports.GenerateResult{
			Generated: domain.GeneratedSQL{SQL: "DELETE FROM x", Explanation: "asked to"},
			Rejection: domain.Reject(domain.RejectStatementType, "only SELECT is allowed"),
		}, nil
	}
	return ports.GenerateResult{
		Generated: domain.GeneratedSQL{SQL: "SELECT 1", Explanation: "one"},
		Validated: &domain.ValidatedQuery{SQL: "SELECT 1 LIMIT 200", Warnings: []string{"added LIMIT 200"}},
		Plan:      &domain.Plan{TotalCost: 12.5},
	}, nil
}

func (fakeSQL) ValidateSQL(_ context.Context, sql string) (domain.ValidatedQuery, error) {
	if strings.Contains(sql, "payroll") {
		return domain.ValidatedQuery{}, domain.Reject(domain.RejectTable, "table public.payroll is not in the allowlist")
	}
	return domain.ValidatedQuery{SQL: sql + " LIMIT 200", Tables: []string{"public.users"}}, nil
}

func (fakeSQL) ExplainQuery(_ context.Context, sql string) (ports.ExplainResult, error) {
	return ports.ExplainResult{Query: domain.ValidatedQuery{SQL: sql}, Plan: domain.Plan{TotalCost: 42.5, PlanRows: 7, Raw: "[]"}}, nil
}

func (f *fakeSQL) RunQuery(_ context.Context, sql string, maxRows int) (domain.QueryResult, error) {
	f.lastMaxRows = maxRows
	if strings.Contains(sql, "pg_sleep") {
		return domain.QueryResult{}, domain.Reject(domain.RejectFunction, "function pg_sleep is not allowed")
	}
	if strings.Contains(sql, "boom") {
		return domain.QueryResult{}, errors.New("statement timeout")
	}
	return domain.QueryResult{SQL: sql, Columns: []string{"n"}, Rows: [][]any{{1}}, RowCount: 1, Duration: 12 * time.Millisecond}, nil
}

func connect(t *testing.T) (*sdk.ClientSession, *fakeSQL) {
	t.Helper()
	ctx := context.Background()
	sqlSvc := &fakeSQL{}
	srv := NewServer(Services{Retrieval: fakeRetrieval{}, SQL: sqlSvc}, "test")
	st, ct := sdk.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, sqlSvc
}

func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (map[string]any, *sdk.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	var out map[string]any
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(b, &out)
	}
	return out, res
}

func text(res *sdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestListsAllSevenTools(t *testing.T) {
	cs, _ := connect(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || tool.InputSchema == nil {
			t.Errorf("tool %s lacks description or schema", tool.Name)
		}
	}
	if got := strings.Join(names, ","); len(names) != 7 {
		t.Fatalf("tools = %s", got)
	}
}

func TestSearchTables(t *testing.T) {
	cs, _ := connect(t)
	out, res := call(t, cs, "search_tables", map[string]any{"query": "failed payments"})
	if res.IsError {
		t.Fatal(text(res))
	}
	tables := out["tables"].([]any)
	first, second := tables[0].(map[string]any), tables[1].(map[string]any)
	if first["name"] != "public.transactions" || first["score"] != 0.812 || second["via_foreign_key"] != true {
		t.Fatalf("out = %v", out)
	}
}

func TestInvalidInputIsRejectedBySchema(t *testing.T) {
	cs, _ := connect(t)
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "search_tables", Arguments: map[string]any{"limit": "five"}})
	if err == nil && !res.IsError {
		t.Fatal("expected schema validation failure")
	}
}

func TestGetSchemaPartialResultCarriesWarning(t *testing.T) {
	cs, _ := connect(t)
	out, res := call(t, cs, "get_schema", map[string]any{"tables": []string{"transactions", "payroll"}})
	if res.IsError || !strings.Contains(out["warning"].(string), "public.payroll") || len(out["tables"].([]any)) != 1 {
		t.Fatalf("out = %v, text = %s", out, text(res))
	}
	fk := out["tables"].([]any)[0].(map[string]any)["foreign_keys"].([]any)[0].(map[string]any)
	if fk["references"] != "public.merchants.id" {
		t.Fatalf("fk = %v", fk)
	}
}

func TestGenerateSQL(t *testing.T) {
	cs, _ := connect(t)
	out, _ := call(t, cs, "generate_sql", map[string]any{"question": "how many"})
	if out["sql"] != "SELECT 1 LIMIT 200" || out["valid"] != true || out["estimated_cost"] != 12.5 {
		t.Fatalf("out = %v", out)
	}
	out, res := call(t, cs, "generate_sql", map[string]any{"question": "delete please"})
	if res.IsError || out["valid"] != false || out["rejection"].(map[string]any)["code"] != "statement_not_allowed" {
		t.Fatalf("out = %v", out)
	}
}

func TestValidateSQLReportsRejectionAsData(t *testing.T) {
	cs, _ := connect(t)
	out, res := call(t, cs, "validate_sql", map[string]any{"sql": "SELECT * FROM payroll"})
	if res.IsError || out["valid"] != false || out["rejection"].(map[string]any)["code"] != "table_not_allowed" {
		t.Fatalf("out = %v", out)
	}
}

func TestExplainQuery(t *testing.T) {
	cs, _ := connect(t)
	out, _ := call(t, cs, "explain_query", map[string]any{"sql": "SELECT 1"})
	if out["total_cost"] != 42.5 || out["estimated_rows"] != 7.0 {
		t.Fatalf("out = %v", out)
	}
}

func TestRunQuery(t *testing.T) {
	cs, svc := connect(t)
	out, res := call(t, cs, "run_query", map[string]any{"sql": "SELECT 1", "max_rows": 5})
	if res.IsError || out["row_count"] != 1.0 || out["duration_ms"] != 12.0 || svc.lastMaxRows != 5 {
		t.Fatalf("out = %v, maxRows = %d", out, svc.lastMaxRows)
	}
	_, res = call(t, cs, "run_query", map[string]any{"sql": "SELECT pg_sleep(1)"})
	if !res.IsError || !strings.Contains(text(res), "function_not_allowed: function pg_sleep is not allowed") {
		t.Fatalf("expected tool error with reason, got %q", text(res))
	}
	_, res = call(t, cs, "run_query", map[string]any{"sql": "boom"})
	if !res.IsError || !strings.Contains(text(res), "statement timeout") {
		t.Fatalf("got %q", text(res))
	}
}
