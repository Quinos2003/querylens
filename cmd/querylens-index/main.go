// Command querylens-index builds the schema and document indexes.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Quinos2003/querylens/internal/adapters/inbound/cli"
	"github.com/Quinos2003/querylens/internal/app"
	"github.com/Quinos2003/querylens/internal/config"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		fmt.Fprintln(os.Stderr, cli.Usage)
		os.Exit(2)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if args[0] == "seed" {
		return runSeed(ctx, args[1:], os.Stdout)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.Close()
	return cli.Runner{Index: a.Indexer, DocsDir: cfg.DocsDir, Out: os.Stdout}.Run(ctx, args)
}
