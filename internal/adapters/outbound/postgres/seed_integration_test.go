//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Quinos2003/querylens/deploy/seed"
)

const (
	seedDB   = "querylens_seed_it"
	seedRole = "querylens_seed_it_ro"
	seedPass = "seed-it-password-0123"
)

// Uses its own database and role so the shared querylens_ro password is never touched.
func TestSeedLoadsDatasetAndReadOnlyRole(t *testing.T) {
	dsn := os.Getenv("QUERYLENS_META_DSN")
	if dsn == "" {
		t.Skip("QUERYLENS_META_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	drop := func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+seedDB+` WITH (FORCE)`)
		_, _ = admin.Exec(ctx, `DROP ROLE IF EXISTS `+seedRole)
	}
	drop()
	t.Cleanup(drop)
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+seedDB); err != nil {
		t.Fatal(err)
	}
	c := admin.Config()
	ownerDSN := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", c.User, c.Password, c.Host, c.Port, seedDB)
	opts := SeedOptions{ReadOnlyRole: seedRole, ReadOnlyPassword: seedPass}

	if err := Seed(ctx, ownerDSN, seed.Files, opts); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, ownerDSN, seed.Files, opts); !errors.Is(err, ErrAlreadySeeded) {
		t.Fatalf("second seed without force: err = %v", err)
	}
	opts.Force = true
	if err := Seed(ctx, ownerDSN, seed.Files, opts); err != nil {
		t.Fatalf("forced re-seed: %v", err)
	}

	ro, err := pgx.Connect(ctx, fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", seedRole, seedPass, c.Host, c.Port, seedDB))
	if err != nil {
		t.Fatalf("read-only role cannot log in: %v", err)
	}
	defer ro.Close(ctx)
	var n int
	if err := ro.QueryRow(ctx, `SELECT count(*) FROM transactions`).Scan(&n); err != nil || n < 100000 {
		t.Fatalf("transactions = %d, err = %v", n, err)
	}
	if _, err := ro.Exec(ctx, `DELETE FROM refunds`); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only role could write: %v", err)
	}
}

func TestSeedRejectsWeakSettings(t *testing.T) {
	ctx := context.Background()
	if err := Seed(ctx, "postgres://unused", seed.Files, SeedOptions{ReadOnlyRole: "ro", ReadOnlyPassword: "short"}); err == nil {
		t.Fatal("short password accepted")
	}
	if err := Seed(ctx, "postgres://unused", seed.Files, SeedOptions{ReadOnlyRole: `ro"; DROP`, ReadOnlyPassword: seedPass}); err == nil {
		t.Fatal("bad role name accepted")
	}
}

func TestSeedRefusesPrivilegedReadOnlyRole(t *testing.T) {
	dsn := os.Getenv("QUERYLENS_META_DSN")
	if dsn == "" {
		t.Skip("QUERYLENS_META_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	const db = seedDB + "_priv"
	drop := func() { _, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+db+` WITH (FORCE)`) }
	drop()
	t.Cleanup(drop)
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+db); err != nil {
		t.Fatal(err)
	}
	c := admin.Config()
	ownerDSN := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", c.User, c.Password, c.Host, c.Port, db)

	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	if _, err := owner.Exec(ctx, `CREATE TABLE public.users (id int); INSERT INTO public.users VALUES (1)`); err != nil {
		t.Fatal(err)
	}

	err = Seed(ctx, ownerDSN, seed.Files, SeedOptions{ReadOnlyRole: c.User, ReadOnlyPassword: seedPass, Force: true})
	if !errors.Is(err, ErrPrivilegedRole) {
		t.Fatalf("seeding with the connecting user as read-only role: err = %v", err)
	}
	var rows int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM public.users`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("refused seed touched existing data: rows = %d err = %v", rows, err)
	}
	var readOnly bool
	if err := admin.QueryRow(ctx, `SELECT coalesce(bool_or(cfg = 'default_transaction_read_only=on'), false)
		FROM pg_db_role_setting s JOIN pg_roles r ON r.oid = s.setrole, unnest(s.setconfig) cfg
		WHERE r.rolname = $1`, c.User).Scan(&readOnly); err != nil {
		t.Fatal(err)
	}
	if readOnly {
		t.Fatal("connecting user was switched to read-only sessions")
	}
}
