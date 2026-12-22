//go:build integration

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quinos2003/querylens/internal/adapters/inbound/mcp"
	"github.com/Quinos2003/querylens/internal/config"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

// Runs the real wiring against the seeded compose database (QUERYLENS_DATA_DSN, read-only role) with an
// offline embedder. Metadata goes to a separate querylens_e2e database so the main index is untouched.
func TestEndToEndOverMCP(t *testing.T) {
	admin, data := os.Getenv("QUERYLENS_META_DSN"), os.Getenv("QUERYLENS_DATA_DSN")
	if admin == "" || data == "" {
		t.Skip("QUERYLENS_META_DSN and QUERYLENS_DATA_DSN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cfg := config.Config{
		MetaDSN: e2eDatabase(t, admin), DataDSN: data, AllowedTables: []string{"public.*"},
		MaxRows: 50, MaxCost: 100000, StatementTimeout: 5 * time.Second, MinScore: 0.05,
		EmbedProvider: "fake", EmbedModel: "fake-hash", EmbedDim: 512, LLMProvider: "none",
	}
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	rep, err := a.Indexer.IndexSchema(ctx)
	if err != nil || rep.Total == 0 {
		t.Fatalf("index schema: %+v, %v", rep, err)
	}
	doc, _ := os.ReadFile("../../docs/data-dictionary.md")
	if _, err := a.Indexer.IngestDocs(ctx, []ports.Document{{Source: "docs/data-dictionary.md", Content: string(doc)}}); err != nil {
		t.Fatal(err)
	}

	st, ct := sdk.NewInMemoryTransports()
	if _, err := mcp.NewServer(mcp.Services{Retrieval: a.Retrieval, SQL: a.SQL}, "e2e").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "e2e", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	call := func(name string, args map[string]any) (map[string]any, string, bool) {
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out map[string]any
		b, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(b, &out)
		var txt strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*sdk.TextContent); ok {
				txt.WriteString(tc.Text)
			}
		}
		return out, txt.String(), res.IsError
	}

	out, _, _ := call("search_tables", map[string]any{"query": "failed payment transactions failure code merchant"})
	found := map[string]bool{}
	for _, tb := range out["tables"].([]any) {
		found[tb.(map[string]any)["name"].(string)] = true
	}
	if !found["public.transactions"] || !found["public.failure_codes"] {
		t.Fatalf("search_tables = %v", found)
	}

	out, _, _ = call("get_schema", map[string]any{"tables": []string{"transactions"}})
	if len(out["tables"].([]any)[0].(map[string]any)["columns"].([]any)) != 11 {
		t.Fatalf("get_schema = %v", out)
	}

	out, _, _ = call("search_docs", map[string]any{"query": "GMV gross merchandise value refunds"})
	if len(out["chunks"].([]any)) == 0 {
		t.Fatal("search_docs returned nothing")
	}

	// The window ends at the newest transaction, not now(): seed timestamps are relative to seeding time.
	query := `SELECT m.name, count(*) FILTER (WHERE t.status = 'FAILED')::float / count(*) AS failure_rate
	          FROM transactions t JOIN merchants m ON m.id = t.merchant_id
	          WHERE t.created_at > (SELECT max(created_at) FROM transactions) - interval '7 days'
	          GROUP BY m.name ORDER BY failure_rate DESC`
	out, _, _ = call("explain_query", map[string]any{"sql": query})
	if out["total_cost"].(float64) <= 0 {
		t.Fatalf("explain = %v", out)
	}
	out, txt, isErr := call("run_query", map[string]any{"sql": query, "max_rows": 5})
	if isErr || out["row_count"].(float64) != 5 {
		t.Fatalf("run_query = %v %s", out, txt)
	}
	if rate := out["rows"].([]any)[0].([]any)[1].(float64); rate < 0.15 {
		t.Fatalf("seeded high-failure merchants should top the list, got rate %f", rate)
	}

	_, txt, isErr = call("run_query", map[string]any{"sql": "DELETE FROM transactions"})
	if !isErr || !strings.Contains(txt, "statement_not_allowed") {
		t.Fatalf("delete not rejected: %s", txt)
	}
	_, txt, isErr = call("run_query", map[string]any{"sql": "SELECT count(*) FROM transactions t1, transactions t2"})
	if !isErr || !strings.Contains(txt, "cost_too_high") {
		t.Fatalf("cross join not cost-gated: %s", txt)
	}
	out, _, _ = call("validate_sql", map[string]any{"sql": "SELECT * FROM pg_shadow"})
	if out["valid"] != false {
		t.Fatalf("catalog access validated: %v", out)
	}
	_, txt, isErr = call("generate_sql", map[string]any{"question": "anything"})
	if !isErr || !strings.Contains(txt, "QUERYLENS_LLM_PROVIDER") {
		t.Fatalf("generate_sql without a generator: %s", txt)
	}

	meta, _ := pgxpool.New(ctx, cfg.MetaDSN)
	defer meta.Close()
	var audited int
	meta.QueryRow(ctx, `SELECT count(*) FROM querylens.query_audit WHERE tool = 'run_query'`).Scan(&audited)
	if audited < 3 {
		t.Fatalf("expected run_query audit rows, got %d", audited)
	}
}

func e2eDatabase(t *testing.T, adminDSN string) string {
	t.Helper()
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	admin.Exec(ctx, `DROP DATABASE IF EXISTS querylens_e2e WITH (FORCE)`)
	if _, err := admin.Exec(ctx, `CREATE DATABASE querylens_e2e`); err != nil {
		t.Fatal(err)
	}
	c := admin.Config().ConnConfig
	return fmt.Sprintf("postgres://%s:%s@%s:%d/querylens_e2e?sslmode=disable", c.User, c.Password, c.Host, c.Port)
}
