package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type Planner struct {
	pool   *pgxpool.Pool
	limits SessionLimits
}

func NewPlanner(pool *pgxpool.Pool, limits SessionLimits) *Planner {
	return &Planner{pool: pool, limits: limits}
}

// Explain returns the planner's estimate without executing the query. Callers must pass validated SQL.
func (p *Planner) Explain(ctx context.Context, sql string) (domain.Plan, error) {
	var raw string
	err := withReadOnlyTx(ctx, p.pool, p.limits, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+sql, pgx.QueryExecModeExec).Scan(&raw)
	})
	if err != nil {
		if rej := planReject(err); rej != nil {
			return domain.Plan{}, rej
		}
		return domain.Plan{}, fmt.Errorf("explain: %w", err)
	}
	var parsed []struct {
		Plan struct {
			TotalCost float64 `json:"Total Cost"`
			PlanRows  float64 `json:"Plan Rows"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed) == 0 {
		return domain.Plan{}, fmt.Errorf("explain: unexpected output: %v", err)
	}
	return domain.Plan{TotalCost: parsed[0].Plan.TotalCost, PlanRows: parsed[0].Plan.PlanRows, Raw: raw}, nil
}

// planReject turns errors caused by the query itself into a correctable rejection.
// Class 42 is syntax/undefined object/privilege, 22 is data exception; anything else is infrastructure.
func planReject(err error) *domain.RejectError {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || len(pgErr.Code) < 2 {
		return nil
	}
	switch pgErr.Code[:2] {
	case "42", "22":
		return domain.Reject(domain.RejectInvalidQuery, "%s (SQLSTATE %s)", pgErr.Message, pgErr.Code)
	}
	return nil
}
