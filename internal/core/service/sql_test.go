package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type sqlFixture struct {
	svc   *SQL
	plan  *fakePlanner
	exec  *fakeExecutor
	audit *fakeAudit
}

func newSQLFixture(t *testing.T, gen *fakeGenerator) sqlFixture {
	t.Helper()
	f := newRetrievalFixture(t)
	plan := &fakePlanner{cost: 10}
	exec := &fakeExecutor{}
	audit := &fakeAudit{}
	svc := NewSQL(SQLConfig{MaxRows: 100, MaxCost: 1000}, &fakeGuard{}, plan, exec, nil, f.r, audit, nil)
	if gen != nil {
		svc.generator = gen
	}
	return sqlFixture{svc: svc, plan: plan, exec: exec, audit: audit}
}

func lastAudit(t *testing.T, a *fakeAudit) domain.AuditRecord {
	t.Helper()
	if len(a.records) == 0 {
		t.Fatal("no audit record written")
	}
	return a.records[len(a.records)-1]
}

func TestRunQueryHappyPath(t *testing.T) {
	f := newSQLFixture(t, nil)
	res, err := f.svc.RunQuery(context.Background(), "SELECT 1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.RowCount != 1 || res.EstCost != 10 || f.exec.seen[0] != "SELECT 1 LIMIT 100" || f.exec.maxRows[0] != 100 {
		t.Fatalf("executed %v with %v", f.exec.seen, f.exec.maxRows)
	}
	if f.plan.seen[0] != "SELECT 1 LIMIT 100" {
		t.Fatalf("planner must see the validated SQL, saw %v", f.plan.seen)
	}
	a := lastAudit(t, f.audit)
	if a.Tool != "run_query" || a.Status != domain.AuditOK || *a.RowCount != 1 || *a.EstCost != 10 {
		t.Fatalf("audit = %+v", a)
	}
}

func TestRunQueryClampsRequestedRows(t *testing.T) {
	f := newSQLFixture(t, nil)
	f.svc.RunQuery(context.Background(), "SELECT 1", 5000)
	f.svc.RunQuery(context.Background(), "SELECT 1", 7)
	if f.exec.maxRows[0] != 100 || f.exec.maxRows[1] != 7 {
		t.Fatalf("maxRows = %v", f.exec.maxRows)
	}
}

func TestRunQueryRejectsBeforeTouchingDatabase(t *testing.T) {
	f := newSQLFixture(t, nil)
	_, err := f.svc.RunQuery(context.Background(), "DELETE FROM users", 10)
	if r, ok := domain.AsReject(err); !ok || r.Code != domain.RejectStatementType {
		t.Fatalf("err = %v", err)
	}
	if len(f.plan.seen) != 0 || len(f.exec.seen) != 0 {
		t.Fatal("rejected SQL reached the database")
	}
	if a := lastAudit(t, f.audit); a.Status != domain.AuditRejected || a.SQL != "DELETE FROM users" {
		t.Fatalf("audit = %+v", a)
	}
}

func TestRunQueryCostGate(t *testing.T) {
	f := newSQLFixture(t, nil)
	f.plan.cost = 5000
	_, err := f.svc.RunQuery(context.Background(), "SELECT 1", 10)
	if rej, ok := domain.AsReject(err); !ok || rej.Code != domain.RejectCost {
		t.Fatalf("err = %v", err)
	}
	if len(f.exec.seen) != 0 {
		t.Fatal("over-budget query was executed")
	}
	if a := lastAudit(t, f.audit); a.Status != domain.AuditRejected || *a.EstCost != 5000 {
		t.Fatalf("audit = %+v", a)
	}
}

func TestRunQueryExecutionError(t *testing.T) {
	f := newSQLFixture(t, nil)
	f.exec.err = errors.New("canceling statement due to statement timeout")
	if _, err := f.svc.RunQuery(context.Background(), "SELECT 1", 10); err == nil {
		t.Fatal("expected error")
	}
	if a := lastAudit(t, f.audit); a.Status != domain.AuditError || !strings.Contains(a.RejectReason, "timeout") {
		t.Fatalf("audit = %+v", a)
	}
}

func TestExplainWarnsInsteadOfRejecting(t *testing.T) {
	f := newSQLFixture(t, nil)
	f.plan.cost = 5000
	res, err := f.svc.ExplainQuery(context.Background(), "SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Plan.TotalCost != 5000 || len(res.Query.Warnings) != 1 || !strings.Contains(res.Query.Warnings[0], "run_query will reject") {
		t.Fatalf("res = %+v", res)
	}
	if len(f.exec.seen) != 0 {
		t.Fatal("explain executed the query")
	}
}

func TestGenerateSQLWithoutGeneratorIsNotConfigured(t *testing.T) {
	f := newSQLFixture(t, nil)
	if _, err := f.svc.GenerateSQL(context.Background(), "failed payments", nil); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateSQLGroundsPromptInRetrievedSchema(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT count(*) FROM transactions"}}
	f := newSQLFixture(t, gen)
	res, err := f.svc.GenerateSQL(context.Background(), "payment failure by merchant", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Validated == nil || res.Rejection != nil || res.Validated.SQL != "SELECT count(*) FROM transactions LIMIT 100" {
		t.Fatalf("res = %+v", res)
	}
	got := map[string]bool{}
	for _, tb := range gen.requests[0].Tables {
		got[tb.Name] = true
	}
	if !got["transactions"] || !got["merchants"] || got["payroll"] {
		t.Fatalf("prompt tables = %v", got)
	}
	if len(f.exec.seen) != 0 {
		t.Fatal("generate_sql must not execute")
	}
}

func TestGenerateSQLFeedsRejectionBack(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT * FROM payroll", "SELECT 1"}}
	f := newSQLFixture(t, gen)
	res, err := f.svc.GenerateSQL(context.Background(), "payment", []string{"transactions"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gen.requests) != 2 || !strings.Contains(gen.requests[1].Feedback, "public.payroll is not in the allowlist") {
		t.Fatalf("feedback not passed: %+v", gen.requests)
	}
	if res.Validated == nil || res.Rejection != nil {
		t.Fatalf("second attempt should pass: %+v", res)
	}
}

func TestGenerateSQLReturnsFinalRejection(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"DELETE FROM x"}}
	f := newSQLFixture(t, gen)
	res, err := f.svc.GenerateSQL(context.Background(), "payment", []string{"transactions"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Validated != nil || res.Rejection == nil || res.Rejection.Code != domain.RejectStatementType || len(gen.requests) != 2 {
		t.Fatalf("res = %+v, attempts = %d", res, len(gen.requests))
	}
}

func TestRunQueryPlannerRejectIsAuditedAsRejected(t *testing.T) {
	f := newSQLFixture(t, nil)
	f.plan.fail = unknownColumn
	_, err := f.svc.RunQuery(context.Background(), "SELECT merchant_id FROM refunds", 10)
	if rej, ok := domain.AsReject(err); !ok || rej.Code != domain.RejectInvalidQuery {
		t.Fatalf("err = %v", err)
	}
	if a := lastAudit(t, f.audit); a.Status != domain.AuditRejected || len(f.exec.seen) != 0 {
		t.Fatalf("audit = %+v, executed = %v", a, f.exec.seen)
	}
}

func unknownColumn(sql string) error {
	if strings.Contains(sql, "merchant_id") {
		return domain.Reject(domain.RejectInvalidQuery, `column r.merchant_id does not exist (SQLSTATE 42703)`)
	}
	return nil
}

func TestGenerateSQLFeedsPlannerErrorBack(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT r.merchant_id FROM refunds r", "SELECT r.transaction_id FROM refunds r"}}
	f := newSQLFixture(t, gen)
	f.plan.fail = unknownColumn
	res, err := f.svc.GenerateSQL(context.Background(), "refunds by merchant", []string{"transactions"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gen.requests) != 2 || !strings.Contains(gen.requests[1].Feedback, "column r.merchant_id does not exist") {
		t.Fatalf("planner error not fed back: %+v", gen.requests)
	}
	if res.Validated == nil || res.Rejection != nil || res.Plan == nil || res.Plan.TotalCost != 10 {
		t.Fatalf("second attempt should pass with a plan: %+v", res)
	}
	if a := lastAudit(t, f.audit); a.Status != domain.AuditOK || a.EstCost == nil {
		t.Fatalf("audit = %+v", a)
	}
}

func TestGenerateSQLPlannerErrorEveryAttempt(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT r.merchant_id FROM refunds r"}}
	f := newSQLFixture(t, gen)
	f.plan.fail = unknownColumn
	res, err := f.svc.GenerateSQL(context.Background(), "refunds by merchant", []string{"transactions"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Validated != nil || res.Plan != nil || res.Rejection == nil || res.Rejection.Code != domain.RejectInvalidQuery {
		t.Fatalf("res = %+v", res)
	}
	if res.Generated.SQL == "" || len(gen.requests) != 2 {
		t.Fatalf("want the last SQL returned after 2 attempts, got %q after %d", res.Generated.SQL, len(gen.requests))
	}
}

func TestGenerateSQLCostTooHighIsFedBack(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT * FROM transactions a, transactions b"}}
	f := newSQLFixture(t, gen)
	f.plan.cost = 5000
	res, err := f.svc.GenerateSQL(context.Background(), "everything", []string{"transactions"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Validated != nil || res.Rejection == nil || res.Rejection.Code != domain.RejectCost {
		t.Fatalf("res = %+v", res)
	}
	if !strings.Contains(gen.requests[1].Feedback, "too expensive") {
		t.Fatalf("feedback = %q", gen.requests[1].Feedback)
	}
}

func TestGenerateSQLPlannerInfraErrorFails(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT 1"}}
	f := newSQLFixture(t, gen)
	f.plan.fail = func(string) error { return errors.New("connection refused") }
	if _, err := f.svc.GenerateSQL(context.Background(), "q", []string{"transactions"}); err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("err = %v", err)
	}
	if len(gen.requests) != 1 {
		t.Fatalf("infra error must not be retried, attempts = %d", len(gen.requests))
	}
}

func TestGenerateSQLRetriesMalformedOutput(t *testing.T) {
	gen := &fakeGenerator{
		errs:      []error{&domain.MalformedOutputError{Reason: "no JSON object found"}},
		responses: []string{"", "SELECT 1"},
	}
	f := newSQLFixture(t, gen)
	res, err := f.svc.GenerateSQL(context.Background(), "payment", []string{"transactions"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gen.requests) != 2 || !strings.Contains(gen.requests[1].Feedback, "no JSON object found") {
		t.Fatalf("malformed output not fed back: %+v", gen.requests)
	}
	if res.Validated == nil {
		t.Fatalf("second attempt should pass: %+v", res)
	}
}

func TestGenerateSQLMalformedOnLastAttemptFails(t *testing.T) {
	bad := &domain.MalformedOutputError{Reason: "bad"}
	gen := &fakeGenerator{errs: []error{bad, bad}, responses: []string{""}}
	f := newSQLFixture(t, gen)
	_, err := f.svc.GenerateSQL(context.Background(), "payment", []string{"transactions"})
	if _, ok := domain.AsMalformedOutput(err); !ok || len(gen.requests) != 2 {
		t.Fatalf("err = %v, attempts = %d", err, len(gen.requests))
	}
}

func TestGenerateSQLUnknownTables(t *testing.T) {
	gen := &fakeGenerator{responses: []string{"SELECT 1"}}
	f := newSQLFixture(t, gen)
	if _, err := f.svc.GenerateSQL(context.Background(), "x", []string{"payroll"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.svc.GenerateSQL(context.Background(), "zzz unrelated", nil); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if len(gen.requests) != 0 {
		t.Fatal("generator called without schema context")
	}
}

func TestRejectAuditCanBeSkippedPerRequest(t *testing.T) {
	f := newSQLFixture(t, nil)
	ctx := domain.WithoutRejectAudit(context.Background())
	if _, err := f.svc.RunQuery(ctx, "DELETE FROM users", 0); err == nil {
		t.Fatal("DELETE accepted")
	}
	if len(f.audit.records) != 0 {
		t.Fatalf("rejection audited: %+v", f.audit.records)
	}
	if _, err := f.svc.RunQuery(ctx, "SELECT 1", 0); err != nil {
		t.Fatal(err)
	}
	if len(f.audit.records) != 1 || f.audit.records[0].Status != domain.AuditOK {
		t.Fatalf("successful query must still be audited: %+v", f.audit.records)
	}
	if _, err := f.svc.RunQuery(context.Background(), "DELETE FROM users", 0); err == nil || lastAudit(t, f.audit).Status != domain.AuditRejected {
		t.Fatal("unmarked rejection must be audited")
	}
}
