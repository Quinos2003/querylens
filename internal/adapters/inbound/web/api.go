// Package web serves the public playground: a static page and a small JSON API over the core services.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quinos2003/querylens/internal/adapters/inbound/httpguard"
	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

const (
	maxQuestionRunes = 500
	maxSQLRunes      = 5000
	tablesShown      = 5
	// queriesInFlight bounds concurrent playground queries so anonymous traffic cannot saturate the database.
	queriesInFlight = 4
)

type Services struct {
	Retrieval ports.RetrievalService
	SQL       ports.SQLService
}

type API struct {
	svc     Services
	cap     *httpguard.DailyCap
	maxRows int
	log     *slog.Logger
	slots   chan struct{}
}

// NewAPI serves /api/ask and /api/run. svc.SQL must not be capped itself: ask spends one unit of cap
// before any embedding or LLM call. maxRows caps rows returned to the page.
func NewAPI(svc Services, cap *httpguard.DailyCap, maxRows int, log *slog.Logger) *API {
	return &API{svc: svc, cap: cap, maxRows: maxRows, log: log, slots: make(chan struct{}, queriesInFlight)}
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/ask", a.ask)
	mux.HandleFunc("POST /api/run", a.run)
	// Anonymous visitors try blocked queries on purpose; auditing each would let them grow the table.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(domain.WithoutRejectAudit(r.Context())))
	})
}

type tableOut struct {
	Name          string  `json:"name"`
	Score         float64 `json:"score"`
	ViaForeignKey bool    `json:"via_foreign_key,omitempty"`
}

type rejectionOut struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

type verdictOut struct {
	Valid     bool          `json:"valid"`
	SQL       string        `json:"sql,omitempty"`
	EstCost   *float64      `json:"est_cost,omitempty"`
	Warnings  []string      `json:"warnings,omitempty"`
	Rejection *rejectionOut `json:"rejection,omitempty"`
}

type resultOut struct {
	Columns    []string `json:"columns"`
	Rows       [][]any  `json:"rows"`
	RowCount   int      `json:"row_count"`
	Truncated  bool     `json:"truncated"`
	DurationMS int64    `json:"duration_ms"`
}

type askOut struct {
	Tables      []tableOut `json:"tables"`
	SQL         string     `json:"sql"`
	Explanation string     `json:"explanation,omitempty"`
	Verdict     verdictOut `json:"verdict"`
	Result      *resultOut `json:"result,omitempty"`
}

type runOut struct {
	Verdict verdictOut `json:"verdict"`
	Result  *resultOut `json:"result,omitempty"`
}

func (a *API) ask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Question string `json:"question"`
	}
	if !decode(w, r, &in) {
		return
	}
	q := strings.TrimSpace(in.Question)
	if q == "" {
		writeError(w, http.StatusBadRequest, "Type a question about the payments data first.")
		return
	}
	if utf8.RuneCountInString(q) > maxQuestionRunes {
		writeError(w, http.StatusBadRequest, "Please keep the question under 500 characters.")
		return
	}
	if a.cap != nil && !a.cap.Take() {
		a.fail(w, httpguard.ErrDailyCapReached)
		return
	}
	ctx := r.Context()
	found, err := a.svc.Retrieval.SearchTables(ctx, q, tablesShown)
	if err != nil {
		a.fail(w, err)
		return
	}
	if len(found) == 0 {
		writeError(w, http.StatusNotFound, "No table in the sample data matches that question. Try asking about payments, merchants, refunds or mandates.")
		return
	}
	out := askOut{Tables: make([]tableOut, 0, len(found))}
	names := make([]string, 0, len(found))
	for _, t := range found {
		out.Tables = append(out.Tables, tableOut{Name: t.QualifiedName(), Score: round3(t.Score), ViaForeignKey: t.Expanded})
		names = append(names, t.QualifiedName())
	}
	gen, err := a.svc.SQL.GenerateSQL(ctx, q, names)
	if err != nil {
		a.fail(w, err)
		return
	}
	out.SQL, out.Explanation = gen.Generated.SQL, gen.Generated.Explanation
	switch {
	case gen.Validated != nil:
		out.Verdict = verdictOut{Valid: true, SQL: gen.Validated.SQL, Warnings: gen.Validated.Warnings}
		if gen.Plan != nil {
			c := round3(gen.Plan.TotalCost)
			out.Verdict.EstCost = &c
		}
		release, ok := a.acquire()
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "The demo is busy right now. Try again in a few seconds.")
			return
		}
		res, err := a.svc.SQL.RunQuery(ctx, gen.Validated.SQL, a.maxRows)
		release()
		if rej, ok := domain.AsReject(err); ok {
			out.Verdict.Valid, out.Verdict.Rejection = false, &rejectionOut{Code: string(rej.Code), Reason: rej.Reason}
		} else if err != nil {
			a.fail(w, err)
			return
		} else {
			out.Result = toResult(res)
		}
	case gen.Rejection != nil:
		out.Verdict.Rejection = &rejectionOut{Code: string(gen.Rejection.Code), Reason: gen.Rejection.Reason}
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) run(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SQL string `json:"sql"`
	}
	if !decode(w, r, &in) {
		return
	}
	sql := strings.TrimSpace(in.SQL)
	if sql == "" {
		writeError(w, http.StatusBadRequest, "Type some SQL to run first.")
		return
	}
	if utf8.RuneCountInString(sql) > maxSQLRunes {
		writeError(w, http.StatusBadRequest, "Please keep the SQL under 5000 characters.")
		return
	}
	release, ok := a.acquire()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "The demo is busy right now. Try again in a few seconds.")
		return
	}
	defer release()
	// RunQuery alone runs the guard, plan, cost gate and read-only execution, and reports the cost.
	var out runOut
	res, err := a.svc.SQL.RunQuery(r.Context(), sql, a.maxRows)
	if rej, ok := domain.AsReject(err); ok {
		out.Verdict.Rejection = &rejectionOut{Code: string(rej.Code), Reason: rej.Reason}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	c := round3(res.EstCost)
	out.Verdict = verdictOut{Valid: true, SQL: res.SQL, EstCost: &c, Warnings: res.Warnings}
	out.Result = toResult(res)
	writeJSON(w, http.StatusOK, out)
}

// fail maps service errors to messages safe to show anonymous visitors; details stay in the log.
func (a *API) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, httpguard.ErrDailyCapReached):
		writeError(w, http.StatusTooManyRequests, "The demo has used today's free SQL generation budget. Try again tomorrow, or write SQL yourself below.")
	case errors.Is(err, domain.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "SQL generation is not configured on this server. You can still run SQL yourself below.")
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "That request was not valid: "+err.Error())
	case errors.Is(err, domain.ErrTimeout), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		writeError(w, http.StatusGatewayTimeout, "That took too long. Try a simpler question.")
	default:
		a.log.Error("playground request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong on the server. Please try again.")
	}
}

// acquire takes a query slot without waiting, so a burst gets a clear busy message instead of piling up.
func (a *API) acquire() (release func(), ok bool) {
	select {
	case a.slots <- struct{}{}:
		return func() { <-a.slots }, true
	default:
		return nil, false
	}
}

func toResult(res domain.QueryResult) *resultOut {
	rows := res.Rows
	if rows == nil {
		rows = [][]any{}
	}
	return &resultOut{Columns: res.Columns, Rows: rows, RowCount: res.RowCount, Truncated: res.Truncated, DurationMS: res.Duration.Round(time.Millisecond).Milliseconds()}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "Send JSON.")
		return false
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "That request is too large.")
			return false
		}
		writeError(w, http.StatusBadRequest, "Could not read the request.")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func round3(f float64) float64 { return float64(int64(f*1000+0.5)) / 1000 }
