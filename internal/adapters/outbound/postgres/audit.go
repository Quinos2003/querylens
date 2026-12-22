package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

// maxAuditText bounds stored SQL, questions and reasons so public traffic cannot grow the table quickly.
const maxAuditText = 2000

type AuditLog struct {
	pool *pgxpool.Pool
}

func NewAuditLog(pool *pgxpool.Pool) *AuditLog {
	return &AuditLog{pool: pool}
}

func (a *AuditLog) Record(ctx context.Context, r domain.AuditRecord) error {
	var question, reason *string
	if r.Question != "" {
		q := truncateRunes(r.Question, maxAuditText)
		question = &q
	}
	if r.RejectReason != "" {
		rr := truncateRunes(r.RejectReason, maxAuditText)
		reason = &rr
	}
	_, err := a.pool.Exec(ctx, `
INSERT INTO querylens.query_audit (tool, question, sql, status, reject_reason, est_cost, row_count, duration_ms)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		r.Tool, question, truncateRunes(r.SQL, maxAuditText), string(r.Status), reason, r.EstCost, r.RowCount, int(r.Duration.Milliseconds()))
	return err
}

// Prune deletes audit rows older than retention and reports how many went.
func (a *AuditLog) Prune(ctx context.Context, retention time.Duration) (int64, error) {
	tag, err := a.pool.Exec(ctx, `DELETE FROM querylens.query_audit WHERE created_at < now() - make_interval(secs => $1)`, retention.Seconds())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func truncateRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}
