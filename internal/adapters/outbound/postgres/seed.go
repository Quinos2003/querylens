package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

// SampleTables are the tables the sample dataset creates, dropped by a forced re-seed.
var SampleTables = []string{"mandate_executions", "mandates", "refunds", "transactions", "failure_codes", "merchants", "users"}

var roleName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

type SeedOptions struct {
	// ReadOnlyRole is created or updated with LOGIN and SELECT-only grants on public.
	ReadOnlyRole     string
	ReadOnlyPassword string
	// Force drops existing sample tables first; without it, seeding a database that has them is refused.
	Force bool
}

// ErrPrivilegedRole means --role names a role that must not be turned into the read-only role.
var ErrPrivilegedRole = errors.New("the read-only role must be a dedicated role")

// ErrAlreadySeeded means the sample tables exist and Force was not set.
var ErrAlreadySeeded = errors.New("sample tables already exist; pass --force to drop and reload them")

// Seed loads the sample dataset and the read-only role into the database at dsn, which needs a role
// allowed to create tables, extensions and roles (the database owner on Neon, a superuser locally).
func Seed(ctx context.Context, dsn string, files fs.FS, opts SeedOptions) error {
	if !roleName.MatchString(opts.ReadOnlyRole) {
		return fmt.Errorf("read-only role %q must be a lowercase identifier", opts.ReadOnlyRole)
	}
	if len(opts.ReadOnlyPassword) < 16 {
		return errors.New("read-only role password must be at least 16 characters")
	}
	scripts, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	if len(scripts) == 0 {
		return errors.New("no seed scripts found")
	}
	sort.Strings(scripts)

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(ctx)

	// Checked before anything is dropped, so a bad --role never costs data. 03_roles.sql repeats the check.
	var privileged bool
	if err := conn.QueryRow(ctx, `SELECT $1 = current_user OR EXISTS (
		SELECT 1 FROM pg_roles WHERE rolname = $1 AND (rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls))`,
		opts.ReadOnlyRole).Scan(&privileged); err != nil {
		return fmt.Errorf("check read-only role: %w", err)
	}
	if privileged {
		return fmt.Errorf("%w: %q is the connecting user or has superuser, CREATEROLE, CREATEDB or BYPASSRLS", ErrPrivilegedRole, opts.ReadOnlyRole)
	}

	var existing []string
	if err := conn.QueryRow(ctx, `SELECT coalesce(array_agg(t), '{}') FROM unnest($1::text[]) t WHERE to_regclass('public.' || t) IS NOT NULL`, SampleTables).Scan(&existing); err != nil {
		return fmt.Errorf("check existing tables: %w", err)
	}
	if len(existing) > 0 {
		if !opts.Force {
			return fmt.Errorf("%w (found %s)", ErrAlreadySeeded, strings.Join(existing, ", "))
		}
		if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS `+strings.Join(qualified(SampleTables), ", ")+` CASCADE`); err != nil {
			return fmt.Errorf("drop sample tables: %w", err)
		}
	}

	// Session settings, so the password never appears in the script text.
	if _, err := conn.Exec(ctx, `SELECT set_config('querylens.ro_role', $1, false), set_config('querylens.ro_password', $2, false)`,
		opts.ReadOnlyRole, opts.ReadOnlyPassword); err != nil {
		return fmt.Errorf("set role settings: %w", err)
	}
	for _, name := range scripts {
		sql, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		// No arguments, so pgx uses the simple protocol and the multi-statement script runs as one implicit transaction.
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	_, err = conn.Exec(ctx, `ANALYZE`)
	return err
}

func qualified(tables []string) []string {
	out := make([]string, len(tables))
	for i, t := range tables {
		out[i] = "public." + pgx.Identifier{t}.Sanitize()
	}
	return out
}
