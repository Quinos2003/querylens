package domain

import "time"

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
