package domain

import "time"

type GeneratedSQL struct {
	Question    string
	SQL         string
	Explanation string
	Tables      []string
}

// ValidatedQuery is SQL that passed the guard, possibly rewritten (e.g. LIMIT added or clamped).
type ValidatedQuery struct {
	Original string
	SQL      string
	Tables   []string
	Warnings []string
}

type Plan struct {
	TotalCost float64
	PlanRows  float64
	Raw       string
}

type QueryResult struct {
	SQL       string
	Columns   []string
	Rows      [][]any
	RowCount  int
	Truncated bool
	Duration  time.Duration
	// EstCost and Warnings come from the checks that ran before execution.
	EstCost  float64
	Warnings []string
}
