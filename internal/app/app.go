// Package app is the composition root shared by the server and indexer binaries.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/adapters/outbound/anthropic"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/chunker"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/fakeembed"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/ollama"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/openai"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/openaicompat"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/pgquery"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/postgres"
	"github.com/Quinos2003/querylens/internal/config"
	"github.com/Quinos2003/querylens/internal/core/ports"
	"github.com/Quinos2003/querylens/internal/core/service"
)

// defaultSchema is where unqualified table names resolve, in both the guard and the executor's search_path.
const defaultSchema = "public"

type App struct {
	Retrieval *service.Retrieval
	SQL       *service.SQL
	Indexer   *service.Indexer

	meta  *pgxpool.Pool
	data  *pgxpool.Pool
	audit *postgres.AuditLog
}

func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*App, error) {
	meta, err := postgres.OpenMeta(ctx, cfg.MetaDSN)
	if err != nil {
		return nil, fmt.Errorf("meta database: %w", err)
	}
	data, err := postgres.OpenData(ctx, cfg.DataDSN)
	if err != nil {
		meta.Close()
		return nil, fmt.Errorf("data database: %w", err)
	}
	a := &App{meta: meta, data: data, audit: postgres.NewAuditLog(meta)}

	embedder, err := newEmbedder(cfg)
	if err != nil {
		a.Close()
		return nil, err
	}
	// Migrating on start is idempotent and fails fast if the index was built with another model or dimension.
	if err := postgres.Migrate(ctx, meta, embedder.Dim(), embedder.Model()); err != nil {
		a.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	chk, err := chunker.New(400, 60)
	if err != nil {
		a.Close()
		return nil, err
	}

	generator, err := newGenerator(cfg, log)
	if err != nil {
		a.Close()
		return nil, err
	}

	limits := postgres.SessionLimits{StatementTimeout: cfg.StatementTimeout, SearchPath: defaultSchema}
	guard := pgquery.NewGuard(cfg.AllowedTables, defaultSchema)
	introspector := postgres.NewIntrospector(data)
	schemaIdx := postgres.NewSchemaIndex(meta)
	docIdx := postgres.NewDocIndex(meta)

	a.Retrieval = service.NewRetrieval(service.RetrievalConfig{MinScore: cfg.MinScore, DefaultSchema: defaultSchema}, embedder, schemaIdx, docIdx, introspector, guard)
	a.SQL = service.NewSQL(service.SQLConfig{MaxRows: cfg.MaxRows, MaxCost: cfg.MaxCost}, guard,
		postgres.NewPlanner(data, limits), postgres.NewExecutor(data, limits), generator, a.Retrieval, a.audit, log)
	a.Indexer = service.NewIndexer(embedder, schemaIdx, docIdx, introspector, chk, guard)
	return a, nil
}

// PruneAudit keeps query_audit within retention and maxRows, now and then every interval until ctx ends.
// Zero for both keeps rows forever.
func (a *App) PruneAudit(ctx context.Context, retention time.Duration, maxRows int, interval time.Duration, log *slog.Logger) {
	if retention <= 0 && maxRows <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if n, err := a.audit.Prune(ctx, retention, maxRows); err != nil && ctx.Err() == nil {
			log.Warn("audit prune failed", "err", err)
		} else if n > 0 {
			log.Info("pruned audit rows", "rows", n, "older_than", retention, "max_rows", maxRows)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *App) Close() {
	if a.meta != nil {
		a.meta.Close()
	}
	if a.data != nil {
		a.data.Close()
	}
}

func newEmbedder(cfg config.Config) (ports.Embedder, error) {
	switch cfg.EmbedProvider {
	case "openai":
		return openai.New(cfg.EmbedAPIKey, cfg.EmbedModel, cfg.EmbedDim, openai.WithBaseURL(cfg.EmbedBaseURL))
	case "ollama":
		return ollama.New(cfg.OllamaHost, cfg.EmbedModel, cfg.EmbedDim), nil
	case "fake":
		return fakeembed.New(cfg.EmbedDim), nil
	}
	return nil, errors.New("unknown embed provider " + cfg.EmbedProvider)
}

// newGenerator returns nil when generation is disabled; the other tools keep working.
func newGenerator(cfg config.Config, log *slog.Logger) (ports.SQLGenerator, error) {
	switch cfg.LLMProvider {
	case "openai-compat":
		return openaicompat.New(cfg.LLMBaseURL, cfg.LLMModel, cfg.LLMAPIKey)
	case "anthropic":
		if cfg.AnthropicKey == "" {
			log.Warn("ANTHROPIC_API_KEY not set; generate_sql is disabled, the other tools work")
			return nil, nil
		}
		return anthropic.New(cfg.AnthropicKey, cfg.LLMModel)
	default:
		log.Warn("QUERYLENS_LLM_PROVIDER=none; generate_sql is disabled, the other tools work")
		return nil, nil
	}
}
