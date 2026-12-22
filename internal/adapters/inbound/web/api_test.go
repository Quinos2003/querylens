package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type fakeRetrieval struct {
	ports.RetrievalService
	searches int
	none     bool
}

func (f *fakeRetrieval) SearchTables(context.Context, string, int) ([]domain.ScoredTable, error) {
	f.searches++
	if f.none {
		return nil, nil
	}
	return []domain.ScoredTable{{Schema: "public", Name: "transactions", Score: 0.6461}, {Schema: "public", Name: "merchants", Expanded: true}}, nil
}

type fakeSQL struct {
	ports.SQLService
	genErr    error
	gen       ports.GenerateResult
	genTables []string
	ranMax    int
	runs      int
	generated bool

	skipRejectAudit bool
}

func (f *fakeSQL) GenerateSQL(_ context.Context, _ string, tables []string) (ports.GenerateResult, error) {
	f.genTables = tables
	f.generated = true
	return f.gen, f.genErr
}

func (f *fakeSQL) RunQuery(ctx context.Context, sql string, max int) (domain.QueryResult, error) {
	f.ranMax = max
	f.runs++
	f.skipRejectAudit = domain.RejectAuditSkipped(ctx)
	switch {
	case strings.HasPrefix(strings.ToUpper(sql), "DELETE"):
		return domain.QueryResult{}, domain.Reject(domain.RejectStatementType, "only SELECT is allowed, got DeleteStmt")
	case strings.Contains(sql, "boom"):
		return domain.QueryResult{}, errors.New("pq: connection to 10.0.0.5 refused")
	case strings.Contains(sql, "slow"):
		return domain.QueryResult{}, fmt.Errorf("execute: %w: canceling statement due to statement timeout", domain.ErrTimeout)
	}
	return domain.QueryResult{SQL: sql + " LIMIT 50", Columns: []string{"name"}, Rows: [][]any{{"<script>alert(1)</script>"}}, RowCount: 1, EstCost: 12.3456}, nil
}

func newTestAPI(svc *fakeSQL, ret *fakeRetrieval, cap *httpguard.DailyCap) *API {
	return NewAPI(Services{Retrieval: ret, SQL: svc}, cap, 50, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func call(t *testing.T, svc *fakeSQL, path, body, contentType string) (int, map[string]any) {
	t.Helper()
	return callAPI(t, newTestAPI(svc, &fakeRetrieval{}, nil), path, body, contentType)
}

func callAPI(t *testing.T, api *API, path, body, contentType string) (int, map[string]any) {
	t.Helper()
	h := api.Handler()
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
	if strings.Join(svc.genTables, ",") != "public.transactions,public.merchants" {
		t.Fatalf("generation must reuse the tables already found, got %v", svc.genTables)
	}
}

func TestAskSpendsDailyCapBeforeRetrieval(t *testing.T) {
	cap := httpguard.NewDailyCap(1)
	ret := &fakeRetrieval{}
	api := newTestAPI(&fakeSQL{}, ret, cap)
	if code, _ := callAPI(t, api, "/api/ask", `{"question":"x"}`, "application/json"); code != 200 {
		t.Fatalf("first ask status %d", code)
	}
	code, out := callAPI(t, api, "/api/ask", `{"question":"x"}`, "application/json")
	if code != 429 || !strings.Contains(out["error"].(string), "budget") {
		t.Fatalf("second ask status %d %v", code, out)
	}
	if ret.searches != 1 {
		t.Fatalf("capped ask still searched: %d searches", ret.searches)
	}
}

func TestRunPlansOnceAndReportsCost(t *testing.T) {
	svc := &fakeSQL{}
	code, out := call(t, svc, "/api/run", `{"sql":"SELECT name FROM merchants"}`, "application/json")
	v := out["verdict"].(map[string]any)
	if code != 200 || v["valid"] != true || v["est_cost"].(float64) != 12.346 || v["sql"] != "SELECT name FROM merchants LIMIT 50" || svc.runs != 1 {
		t.Fatalf("status %d verdict %v runs %d", code, v, svc.runs)
	}
}

func TestRunRefusesWhenAllSlotsBusy(t *testing.T) {
	svc := &fakeSQL{}
	api := newTestAPI(svc, &fakeRetrieval{}, nil)
	for range queriesInFlight {
		if _, ok := api.acquire(); !ok {
			t.Fatal("slot unavailable")
		}
	}
	code, out := callAPI(t, api, "/api/run", `{"sql":"SELECT 1"}`, "application/json")
	if code != 503 || !strings.Contains(out["error"].(string), "busy") || svc.runs != 0 {
		t.Fatalf("status %d %v runs %d", code, out, svc.runs)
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
		{"statement timeout", "/api/run", `{"sql":"SELECT slow"}`, "application/json", &fakeSQL{}, 504, "too long"},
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
	h := newTestAPI(&fakeSQL{}, &fakeRetrieval{}, nil).Handler()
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

func TestAskWithNoMatchingTableStopsBeforeGeneration(t *testing.T) {
	svc := &fakeSQL{}
	code, out := callAPI(t, newTestAPI(svc, &fakeRetrieval{none: true}, nil), "/api/ask", `{"question":"weather"}`, "application/json")
	if code != 404 || !strings.Contains(out["error"].(string), "No table") || svc.generated {
		t.Fatalf("status %d %v generated=%v", code, out, svc.generated)
	}
}

func TestPlaygroundRequestsSkipRejectionAudit(t *testing.T) {
	svc := &fakeSQL{}
	if code, _ := call(t, svc, "/api/run", `{"sql":"DELETE FROM users"}`, "application/json"); code != 200 || !svc.skipRejectAudit {
		t.Fatalf("status %d skip=%v", code, svc.skipRejectAudit)
	}
}
