package postgres

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/adapters/outbound/postgres/migrations"
)

// Up applies all embedded migrations. The embedding dimension is fixed at first migration;
// a later run with a different dimension fails instead of silently mixing vector sizes.
func Migrate(ctx context.Context, pool *pgxpool.Pool, embedDim int, embedModel string) error {
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('querylens.migrate'))`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS querylens;
		CREATE TABLE IF NOT EXISTS querylens.schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}

	for _, name := range files {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM querylens.schema_migrations WHERE name = $1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		sql := strings.ReplaceAll(string(raw), "{{EMBED_DIM}}", strconv.Itoa(embedDim))
		if _, err := tx.Exec(ctx, sql); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO querylens.schema_migrations (name) VALUES ($1)`, name); err != nil {
			return err
		}
	}

	if err := checkMeta(ctx, tx, "embed_dim", strconv.Itoa(embedDim)); err != nil {
		return err
	}
	if err := checkMeta(ctx, tx, "embed_model", embedModel); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// Drop connections opened before the vector type existed so new ones register it.
	pool.Reset()
	return nil
}

func checkMeta(ctx context.Context, tx pgx.Tx, key, want string) error {
	var got string
	err := tx.QueryRow(ctx, `SELECT value FROM querylens.meta WHERE key = $1`, key).Scan(&got)
	if err == pgx.ErrNoRows {
		_, err = tx.Exec(ctx, `INSERT INTO querylens.meta (key, value) VALUES ($1, $2)`, key, want)
		return err
	}
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("querylens schema was created with %s=%s, config has %s; drop schema querylens and re-index to change it", key, got, want)
	}
	return nil
}
