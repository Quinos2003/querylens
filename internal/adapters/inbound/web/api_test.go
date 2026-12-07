package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Quinos2003/querylens/internal/adapters/inbound/httpguard"
	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

type fakeRetrieval struct{ ports.RetrievalService }

func (fakeRetrieval) SearchTables(context.Context, string, int) ([]domain.ScoredTable, error) {
	return []domain.ScoredTable{{Schema: "public", Name: "transactions", Score: 0.6461}, {Schema: "public", Name: "merchants", Expanded: true}}, nil
}

type fakeSQL struct {
	ports.SQLService
	genErr error
	gen    ports.GenerateResult
	ranMax int
}

func (f *fakeSQL) GenerateSQL(context.Context, string, []string) (ports.GenerateResult, error) {
	return f.gen, f.genErr
}

func (f *fakeSQL) ExplainQuery(_ context.Context, sql string) (ports.ExplainResult, error) {
	if strings.HasPrefix(strings.ToUpper(sql), "DELETE") {
		return ports.ExplainResult{}, domain.Reject(domain.RejectStatementType, "only SELECT is allowed, got DeleteStmt")
	}
	return ports.ExplainResult{Query: domain.ValidatedQuery{SQL: sql + " LIMIT 200"}, Plan: domain.Plan{TotalCost: 12.3456}}, nil
}

func (f *fakeSQL) RunQuery(_ context.Context, sql string, max int) (domain.QueryResult, error) {
	f.ranMax = max
	if strings.Contains(sql, "boom") {
		return domain.QueryResult{}, errors.New("pq: connection to 10.0.0.5 refused")
	}
	return domain.QueryResult{Columns: []string{"name"}, Rows: [][]any{{"<script>alert(1)</script>"}}, RowCount: 1}, nil
}

func call(t *testing.T, svc *fakeSQL, path, body, contentType string) (int, map[string]any) {
	t.Helper()
	h := NewAPI(Services{Retrieval: fakeRetrieval{}, SQL: svc}, 50, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("non-JSON response %q", w.Body.String())
	}
	return w.Code, out
}

func TestAskRunsValidatedSQL(t *testing.T) {
	svc := &fakeSQL{gen: ports.GenerateResult{
		Generated: domain.GeneratedSQL{SQL: "SELECT name FROM merchants", Explanation: "lists merchants"},
		Validated: &domain.ValidatedQuery{SQL: "SELECT name FROM merchants LIMIT 200"},
		Plan:      &domain.Plan{TotalCost: 4.5},
	}}
	code, out := call(t, svc, "/api/ask", `{"question":"list merchants"}`, "application/json")
	if code != 200 {
		t.Fatalf("status %d: %v", code, out)
	}
	tables := out["tables"].([]any)
	if len(tables) != 2 || tables[0].(map[string]any)["score"].(float64) != 0.646 || tables[1].(map[string]any)["via_foreign_key"] != true {
		t.Fatalf("tables = %v", tables)
	}
	v := out["verdict"].(map[string]any)
	if v["valid"] != true || v["est_cost"].(float64) != 4.5 || out["result"] == nil || svc.ranMax != 50 {
		t.Fatalf("verdict = %v result = %v max = %d", v, out["result"], svc.ranMax)
	}
}

func TestAskReportsRejection(t *testing.T) {
	svc := &fakeSQL{gen: ports.GenerateResult{
		Generated: domain.GeneratedSQL{SQL: "SELECT merchant_id FROM refunds"},
		Rejection: domain.Reject(domain.RejectInvalidQuery, `column "merchant_id" does not exist`),
	}}
	code, out := call(t, svc, "/api/ask", `{"question":"refunds by merchant"}`, "application/json")
	v := out["verdict"].(map[string]any)
	if code != 200 || v["valid"] != false || v["rejection"].(map[string]any)["code"] != "invalid_query" || out["result"] != nil {
		t.Fatalf("status %d out %v", code, out)
	}
}

func TestRunShowsGuardRejection(t *testing.T) {
	code, out := call(t, &fakeSQL{}, "/api/run", `{"sql":"DELETE FROM users"}`, "application/json")
	v := out["verdict"].(map[string]any)
	if code != 200 || v["valid"] != false || v["rejection"].(map[string]any)["code"] != "statement_not_allowed" {
		t.Fatalf("status %d out %v", code, out)
	}
}

func TestRunReturnsRowsUnescapedForTheClientToEscape(t *testing.T) {
	code, out := call(t, &fakeSQL{}, "/api/run", `{"sql":"SELECT name FROM merchants"}`, "application/json")
	rows := out["result"].(map[string]any)["rows"].([]any)
	if code != 200 || rows[0].([]any)[0] != "<script>alert(1)</script>" {
		t.Fatalf("status %d out %v", code, out)
	}
}

func TestFriendlyErrors(t *testing.T) {
	cases := []struct {
		name, path, body, contentType string
		svc                           *fakeSQL
		status                        int
		mustContain                   string
	}{
		{"empty question", "/api/ask", `{"question":"   "}`, "application/json", &fakeSQL{}, 400, "Type a question"},
		{"long question", "/api/ask", `{"question":"` + strings.Repeat("a", 501) + `"}`, "application/json", &fakeSQL{}, 400, "500"},
		{"empty sql", "/api/run", `{"sql":""}`, "application/json", &fakeSQL{}, 400, "Type some SQL"},
		{"not json", "/api/ask", `question=x`, "application/x-www-form-urlencoded", &fakeSQL{}, 415, "JSON"},
		{"bad json", "/api/ask", `{`, "application/json", &fakeSQL{}, 400, "Could not read"},
		{"daily cap", "/api/ask", `{"question":"x"}`, "application/json", &fakeSQL{genErr: httpguard.ErrDailyCapReached}, 429, "budget"},
		{"no generator", "/api/ask", `{"question":"x"}`, "application/json", &fakeSQL{genErr: domain.ErrNotConfigured}, 503, "not configured"},
		{"internal error hidden", "/api/run", `{"sql":"SELECT boom"}`, "application/json", &fakeSQL{}, 500, "Something went wrong"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, out := call(t, c.svc, c.path, c.body, c.contentType)
			msg, _ := out["error"].(string)
			if code != c.status || !strings.Contains(msg, c.mustContain) || strings.Contains(msg, "10.0.0.5") {
				t.Fatalf("status %d error %q", code, msg)
			}
		})
	}
}

func TestOnlyPostAllowed(t *testing.T) {
	h := NewAPI(Services{Retrieval: fakeRetrieval{}, SQL: &fakeSQL{}}, 50, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/ask", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status %d", w.Code)
	}
}

func TestStaticPageAndHeaders(t *testing.T) {
	h := SecureHeaders(Static())
	for path, want := range map[string]string{"/": "<title>querylens playground</title>", "/app.js": "textContent", "/style.css": "--accent"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: status %d", path, w.Code)
		}
		if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") {
			t.Fatalf("%s: csp %q", path, csp)
		}
	}
	if strings.Contains(mustRead(t, "static/app.js"), "innerHTML") {
		t.Fatal("app.js must not use innerHTML")
	}
}

func mustRead(t *testing.T, name string) string {
	t.Helper()
	b, err := staticFiles.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
