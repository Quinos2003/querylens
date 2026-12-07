package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
)

type SQLConfig struct {
	MaxRows int
	MaxCost float64
	// GenerateAttempts bounds how many generator calls one generate_sql may make, retries included.
	GenerateAttempts int
	ContextTables    int
	ContextDocs      int
}

type SQL struct {
	cfg       SQLConfig
	guard     ports.QueryGuard
	planner   ports.QueryPlanner
	executor  ports.QueryExecutor
	generator ports.SQLGenerator
	retrieval ports.RetrievalService
	audit     ports.AuditLog
	log       *slog.Logger
}

var _ ports.SQLService = (*SQL)(nil)

// NewSQL wires the SQL use cases. generator may be nil, in which case GenerateSQL returns ErrNotConfigured.
func NewSQL(cfg SQLConfig, g ports.QueryGuard, p ports.QueryPlanner, x ports.QueryExecutor, gen ports.SQLGenerator, r ports.RetrievalService, a ports.AuditLog, log *slog.Logger) *SQL {
	if cfg.GenerateAttempts <= 0 {
		cfg.GenerateAttempts = 2
	}
	if cfg.ContextTables <= 0 {
		cfg.ContextTables = 5
	}
	if cfg.ContextDocs <= 0 {
		cfg.ContextDocs = 3
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &SQL{cfg: cfg, guard: g, planner: p, executor: x, generator: gen, retrieval: r, audit: a, log: log}
}

// GenerateSQL grounds the question in retrieved schemas and docs, asks the generator for SQL,
// and checks it with the guard and the planner. A rejection, planner error, excessive cost or malformed output
// is fed back to the generator so it can correct itself.
func (s *SQL) GenerateSQL(ctx context.Context, question string, tables []string) (ports.GenerateResult, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return ports.GenerateResult{}, fmt.Errorf("%w: question is empty", domain.ErrInvalidInput)
	}
	if s.generator == nil {
		return ports.GenerateResult{}, fmt.Errorf("%w: no SQL generator configured; set QUERYLENS_LLM_PROVIDER and its settings to enable generate_sql", domain.ErrNotConfigured)
	}

	schemas, err := s.contextTables(ctx, question, tables)
	if err != nil {
		return ports.GenerateResult{}, err
	}
	docs, err := s.retrieval.SearchDocs(ctx, question, s.cfg.ContextDocs)
	if err != nil {
		s.log.WarnContext(ctx, "doc retrieval failed, generating without docs", "err", err)
		docs = nil
	}

	req := ports.GenerateRequest{Question: question, Tables: schemas, Docs: docs}
	var res ports.GenerateResult
	for attempt := 1; attempt <= s.cfg.GenerateAttempts; attempt++ {
		gen, err := s.generator.Generate(ctx, req)
		if m, ok := domain.AsMalformedOutput(err); ok && attempt < s.cfg.GenerateAttempts {
			s.log.WarnContext(ctx, "generator output malformed, retrying", "attempt", attempt, "reason", m.Reason)
			req.Feedback = fmt.Sprintf("Your previous response could not be parsed: %s\nReturn only the JSON object with sql, explanation and tables.", m.Reason)
			continue
		}
		if err != nil {
			return ports.GenerateResult{}, fmt.Errorf("generate sql: %w", err)
		}
		res = ports.GenerateResult{Generated: gen}
		v, plan, rej, err := s.checkGenerated(ctx, gen.SQL)
		if err != nil {
			return ports.GenerateResult{}, err
		}
		if rej == nil {
			res.Validated, res.Plan = &v, &plan
			res.Generated.Tables = v.Tables
			cost := plan.TotalCost
			s.record(ctx, domain.AuditRecord{Tool: "generate_sql", Question: question, SQL: v.SQL, Status: domain.AuditOK, EstCost: &cost})
			return res, nil
		}
		res.Rejection = rej
		s.record(ctx, domain.AuditRecord{Tool: "generate_sql", Question: question, SQL: gen.SQL, Status: domain.AuditRejected, RejectReason: rej.Error()})
		req.Feedback = generationFeedback(gen.SQL, rej)
	}
	return res, nil
}

// checkGenerated runs the same gates run_query would, without executing: guard, plan, cost.
// A non-nil reject is correctable by the generator; a non-nil error is infrastructure.
func (s *SQL) checkGenerated(ctx context.Context, sql string) (domain.ValidatedQuery, domain.Plan, *domain.RejectError, error) {
	v, err := s.guard.Validate(sql, s.cfg.MaxRows)
	if err != nil {
		if rej, ok := domain.AsReject(err); ok {
			return v, domain.Plan{}, rej, nil
		}
		return v, domain.Plan{}, nil, err
	}
	plan, err := s.planner.Explain(ctx, v.SQL)
	if err != nil {
		if rej, ok := domain.AsReject(err); ok {
			return v, plan, rej, nil
		}
		return v, plan, nil, fmt.Errorf("plan generated sql: %w", err)
	}
	if plan.TotalCost > s.cfg.MaxCost {
		return v, plan, domain.Reject(domain.RejectCost, "estimated cost %.0f exceeds the limit of %.0f; add filters or aggregate further", plan.TotalCost, s.cfg.MaxCost), nil
	}
	return v, plan, nil, nil
}

func generationFeedback(sql string, rej *domain.RejectError) string {
	why := "was rejected by the safety validator"
	switch rej.Code {
	case domain.RejectInvalidQuery:
		why = "failed when Postgres planned it; use only the tables and columns in the schema above"
	case domain.RejectCost:
		why = "is too expensive to run"
	}
	return fmt.Sprintf("Your previous SQL %s.\nSQL: %s\nReason: %s\nReturn a corrected query.", why, sql, rej.Error())
}

func (s *SQL) contextTables(ctx context.Context, question string, requested []string) ([]domain.Table, error) {
	if len(requested) > 0 {
		return s.retrieval.GetSchema(ctx, requested)
	}
	found, err := s.retrieval.SearchTables(ctx, question, s.cfg.ContextTables)
	if err != nil {
		return nil, fmt.Errorf("find relevant tables: %w", err)
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w: no indexed table matches the question; run the indexer or pass tables explicitly", domain.ErrNotFound)
	}
	names := make([]string, len(found))
	for i, t := range found {
		names[i] = t.QualifiedName()
	}
	return s.retrieval.GetSchema(ctx, names)
}

func (s *SQL) ValidateSQL(_ context.Context, sql string) (domain.ValidatedQuery, error) {
	return s.guard.Validate(sql, s.cfg.MaxRows)
}

// ExplainQuery validates and plans without executing. A query over the cost budget is reported, not rejected,
// so the caller can see why run_query would refuse it.
func (s *SQL) ExplainQuery(ctx context.Context, sql string) (ports.ExplainResult, error) {
	start := time.Now()
	v, err := s.guard.Validate(sql, s.cfg.MaxRows)
	if err != nil {
		s.recordReject(ctx, "explain_query", sql, err, start)
		return ports.ExplainResult{}, err
	}
	plan, err := s.planner.Explain(ctx, v.SQL)
	if err != nil {
		s.record(ctx, domain.AuditRecord{Tool: "explain_query", SQL: v.SQL, Status: domain.AuditError, RejectReason: err.Error(), Duration: time.Since(start)})
		return ports.ExplainResult{}, err
	}
	if plan.TotalCost > s.cfg.MaxCost {
		v.Warnings = append(v.Warnings, fmt.Sprintf("estimated cost %.0f exceeds the limit of %.0f; run_query will reject it", plan.TotalCost, s.cfg.MaxCost))
	}
	cost := plan.TotalCost
	s.record(ctx, domain.AuditRecord{Tool: "explain_query", SQL: v.SQL, Status: domain.AuditOK, EstCost: &cost, Duration: time.Since(start)})
	return ports.ExplainResult{Query: v, Plan: plan}, nil
}

// RunQuery treats sql as untrusted every time: validate, cost-gate, then execute with a hard row cap.
func (s *SQL) RunQuery(ctx context.Context, sql string, maxRows int) (domain.QueryResult, error) {
	start := time.Now()
	if maxRows <= 0 || maxRows > s.cfg.MaxRows {
		maxRows = s.cfg.MaxRows
	}
	v, err := s.guard.Validate(sql, maxRows)
	if err != nil {
		s.recordReject(ctx, "run_query", sql, err, start)
		return domain.QueryResult{}, err
	}
	plan, err := s.planner.Explain(ctx, v.SQL)
	if err != nil {
		s.record(ctx, domain.AuditRecord{Tool: "run_query", SQL: v.SQL, Status: domain.AuditError, RejectReason: err.Error(), Duration: time.Since(start)})
		return domain.QueryResult{}, err
	}
	cost := plan.TotalCost
	if cost > s.cfg.MaxCost {
		rej := domain.Reject(domain.RejectCost, "estimated cost %.0f exceeds the limit of %.0f; add filters or aggregate further", cost, s.cfg.MaxCost)
		s.record(ctx, domain.AuditRecord{Tool: "run_query", SQL: v.SQL, Status: domain.AuditRejected, RejectReason: rej.Error(), EstCost: &cost, Duration: time.Since(start)})
		return domain.QueryResult{}, rej
	}
	res, err := s.executor.Execute(ctx, v.SQL, maxRows)
	if err != nil {
		s.record(ctx, domain.AuditRecord{Tool: "run_query", SQL: v.SQL, Status: domain.AuditError, RejectReason: err.Error(), EstCost: &cost, Duration: time.Since(start)})
		return domain.QueryResult{}, err
	}
	rows := res.RowCount
	s.record(ctx, domain.AuditRecord{Tool: "run_query", SQL: v.SQL, Status: domain.AuditOK, EstCost: &cost, RowCount: &rows, Duration: time.Since(start)})
	return res, nil
}

func (s *SQL) recordReject(ctx context.Context, tool, sql string, err error, start time.Time) {
	status := domain.AuditError
	if _, ok := domain.AsReject(err); ok {
		status = domain.AuditRejected
	}
	s.record(ctx, domain.AuditRecord{Tool: tool, SQL: sql, Status: status, RejectReason: err.Error(), Duration: time.Since(start)})
}

// record never fails the request: losing an audit row is better than refusing a read-only query.
func (s *SQL) record(ctx context.Context, r domain.AuditRecord) {
	if s.audit == nil {
		return
	}
	if err := s.audit.Record(context.WithoutCancel(ctx), r); err != nil && !errors.Is(err, context.Canceled) {
		s.log.ErrorContext(ctx, "audit write failed", "tool", r.Tool, "err", err)
	}
}
