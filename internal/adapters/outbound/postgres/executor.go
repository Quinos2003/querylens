package postgres

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

// queryCanceled is SQLSTATE 57014, raised at statement_timeout or on cancellation.
const queryCanceled = "57014"

type Executor struct {
	pool   *pgxpool.Pool
	limits SessionLimits
}

func NewExecutor(pool *pgxpool.Pool, limits SessionLimits) *Executor {
	return &Executor{pool: pool, limits: limits}
}

// Execute runs already-validated SQL and stops reading after maxRows, independent of any LIMIT in the SQL.
func (e *Executor) Execute(ctx context.Context, sql string, maxRows int) (domain.QueryResult, error) {
	res := domain.QueryResult{SQL: sql}
	start := time.Now()
	err := withReadOnlyTx(ctx, e.pool, e.limits, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, pgx.QueryExecModeExec)
		if err != nil {
			return err
		}
		defer rows.Close()
		fields := rows.FieldDescriptions()
		for _, f := range fields {
			res.Columns = append(res.Columns, f.Name)
		}
		for rows.Next() {
			if len(res.Rows) >= maxRows {
				res.Truncated = true
				break
			}
			vals, err := rows.Values()
			if err != nil {
				return err
			}
			for i, v := range vals {
				vals[i] = normalise(v, fields[i].DataTypeOID)
			}
			res.Rows = append(res.Rows, vals)
		}
		rows.Close()
		return rows.Err()
	})
	res.Duration = time.Since(start)
	res.RowCount = len(res.Rows)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == queryCanceled {
			return res, fmt.Errorf("execute: %w: %w", domain.ErrTimeout, err)
		}
		return res, fmt.Errorf("execute: %w", err)
	}
	return res, nil
}

// normalise turns driver-specific values into JSON-friendly ones without losing numeric precision.
func normalise(v any, oid uint32) any {
	switch t := v.(type) {
	case nil:
		return nil
	case [16]byte:
		if oid == pgtype.UUIDOID {
			return uuid.UUID(t).String()
		}
		return t[:]
	case pgtype.Numeric:
		if !t.Valid {
			return nil
		}
		if dv, err := t.Value(); err == nil {
			return dv
		}
		return nil
	case driver.Valuer:
		if dv, err := t.Value(); err == nil {
			return dv
		}
		return fmt.Sprint(t)
	}
	return v
}
