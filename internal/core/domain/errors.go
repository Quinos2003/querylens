package domain

import (
	"errors"
	"fmt"
)

type RejectCode string

const (
	RejectParse          RejectCode = "parse_error"
	RejectMultiStatement RejectCode = "multiple_statements"
	RejectStatementType  RejectCode = "statement_not_allowed"
	RejectModifyingCTE   RejectCode = "data_modifying_cte"
	RejectLocking        RejectCode = "locking_clause"
	RejectTable          RejectCode = "table_not_allowed"
	RejectFunction       RejectCode = "function_not_allowed"
	RejectCost           RejectCode = "cost_too_high"
	RejectEmpty          RejectCode = "empty_query"
)

// RejectError is a policy rejection the caller (often an LLM) can read and correct.
type RejectError struct {
	Code   RejectCode
	Reason string
}

func (e *RejectError) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Reason) }

func Reject(code RejectCode, format string, args ...any) *RejectError {
	return &RejectError{Code: code, Reason: fmt.Sprintf(format, args...)}
}

func AsReject(err error) (*RejectError, bool) {
	var r *RejectError
	ok := errors.As(err, &r)
	return r, ok
}

var (
	ErrNotFound      = errors.New("not found")
	ErrInvalidInput  = errors.New("invalid input")
	ErrNotConfigured = errors.New("not configured")
)
