package domain

import (
	"context"
	"time"
)

type skipRejectAuditKey struct{}

// WithoutRejectAudit marks a request whose rejected queries should not be audited, such as anonymous
// playground traffic, where every blocked attempt would otherwise add a row.
func WithoutRejectAudit(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipRejectAuditKey{}, true)
}

// RejectAuditSkipped reports whether WithoutRejectAudit marked ctx.
func RejectAuditSkipped(ctx context.Context) bool {
	skip, _ := ctx.Value(skipRejectAuditKey{}).(bool)
	return skip
}

type AuditStatus string

const (
	AuditOK       AuditStatus = "ok"
	AuditRejected AuditStatus = "rejected"
	AuditError    AuditStatus = "error"
)

type AuditRecord struct {
	Tool         string
	Question     string
	SQL          string
	Status       AuditStatus
	RejectReason string
	EstCost      *float64
	RowCount     *int
	Duration     time.Duration
}
