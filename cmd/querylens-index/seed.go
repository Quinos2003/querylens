package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Quinos2003/querylens/deploy/seed"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/postgres"
)

// runSeed runs before config loading because the read-only role in QUERYLENS_DATA_DSN does not exist yet.
func runSeed(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(out)
	dsn := fs.String("dsn", os.Getenv("QUERYLENS_META_DSN"), "owner connection string (default $QUERYLENS_META_DSN)")
	role := fs.String("role", "querylens_ro", "read-only role to create or update")
	force := fs.Bool("force", false, "drop and reload the sample tables if they exist")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" {
		return errors.New("seed: pass --dsn or set QUERYLENS_META_DSN")
	}
	pw := os.Getenv("QUERYLENS_RO_PASSWORD")
	if pw == "" {
		return errors.New("seed: set QUERYLENS_RO_PASSWORD (at least 16 characters) for the read-only role")
	}
	if err := postgres.Seed(ctx, *dsn, seed.Files, postgres.SeedOptions{ReadOnlyRole: *role, ReadOnlyPassword: pw, Force: *force}); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	fmt.Fprintf(out, "seeded sample dataset; read-only role %q is ready. Point QUERYLENS_DATA_DSN at it, then run: querylens-index all\n", *role)
	return nil
}
