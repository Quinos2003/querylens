package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type AuditLog struct {
	pool *pgxpool.Pool
}

func NewAuditLog(pool *pgxpool.Pool) *AuditLog {
	return &AuditLog{pool: pool}
}

func (a *AuditLog) Record(ctx context.Context, r domain.AuditRecord) error {
	var question, reason *string
	if r.Question != "" {
		question = &r.Question
	}
	if r.RejectReason != "" {
		reason = &r.RejectReason
	}
	_, err := a.pool.Exec(ctx, `
INSERT INTO querylens.query_audit (tool, question, sql, status, reject_reason, est_cost, row_count, duration_ms)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		r.Tool, question, r.SQL, string(r.Status), reason, r.EstCost, r.RowCount, int(r.Duration.Milliseconds()))
	return err
}
