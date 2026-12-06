package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SessionLimits are applied with SET LOCAL inside every read-only transaction.
type SessionLimits struct {
	StatementTimeout time.Duration
	SearchPath       string
}

// withReadOnlyTx runs fn in BEGIN READ ONLY and always rolls back, even on success.
func withReadOnlyTx(ctx context.Context, pool *pgxpool.Pool, lim SessionLimits, fn func(pgx.Tx) error) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	ms := lim.StatementTimeout.Milliseconds()
	if ms <= 0 {
		return fmt.Errorf("statement timeout must be positive")
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", ms)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL idle_in_transaction_session_timeout = %d", ms*2)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('search_path', $1, true)`, lim.SearchPath); err != nil {
		return err
	}
	return fn(tx)
}
