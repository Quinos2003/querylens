// Command querylens runs the MCP server over stdio or streamable HTTP.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quinos2003/querylens/internal/adapters/inbound/httpguard"
	"github.com/Quinos2003/querylens/internal/adapters/inbound/mcp"
	"github.com/Quinos2003/querylens/internal/adapters/inbound/web"
	"github.com/Quinos2003/querylens/internal/app"
	"github.com/Quinos2003/querylens/internal/config"
)

var version = "dev"

// playgroundRows keeps anonymous responses small; MCP clients still get QUERYLENS_MAX_ROWS.
const playgroundRows = 50

func main() {
	// stdout carries the MCP protocol on stdio, so logs go to stderr.
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("querylens stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.Close()
	if cfg.Transport == "stdio" {
		server := mcp.NewServer(mcp.Services{Retrieval: a.Retrieval, SQL: a.SQL}, version)
		log.Info("serving MCP over stdio")
		return server.Run(ctx, &sdk.StdioTransport{})
	}

	go a.PruneAudit(ctx, cfg.AuditRetention, cfg.AuditMaxRows, time.Hour, log)
	dailyCap := httpguard.NewDailyCap(cfg.GenerateDailyCap)
	server := mcp.NewServer(mcp.Services{Retrieval: a.Retrieval, SQL: httpguard.CapGenerate(a.SQL, dailyCap)}, version)
	var playground *web.API
	if cfg.Playground {
		// The playground spends the shared cap itself, before its first embedding call.
		playground = web.NewAPI(web.Services{Retrieval: a.Retrieval, SQL: a.SQL}, dailyCap, playgroundRows, log)
	}
	srv := newHTTPServer(cfg, server, playground)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Info("serving MCP over streamable HTTP", "addr", cfg.HTTPAddr, "path", "/mcp", "auth", len(cfg.APIKeys) > 0, "playground", cfg.Playground)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
