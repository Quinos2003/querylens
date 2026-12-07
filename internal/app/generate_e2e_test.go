//go:build integration

package app

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Quinos2003/querylens/internal/adapters/outbound/pgquery"
	"github.com/Quinos2003/querylens/internal/adapters/outbound/postgres"
	"github.com/Quinos2003/querylens/internal/config"
	"github.com/Quinos2003/querylens/internal/core/domain"
	"github.com/Quinos2003/querylens/internal/core/ports"
	"github.com/Quinos2003/querylens/internal/core/service"
)

type scriptedGenerator struct {
	sqls     []string
	requests []ports.GenerateRequest
}

func (g *scriptedGenerator) Generate(_ context.Context, req ports.GenerateRequest) (domain.GeneratedSQL, error) {
	g.requests = append(g.requests, req)
	return domain.GeneratedSQL{Question: req.Question, SQL: g.sqls[min(len(g.requests)-1, len(g.sqls)-1)]}, nil
}

// The live Ollama test produced refunds.merchant_id, which the guard accepts but Postgres cannot plan.
func TestGenerateSQLRecoversFromUnknownColumnAgainstSeededDB(t *testing.T) {
	admin, data := os.Getenv("QUERYLENS_META_DSN"), os.Getenv("QUERYLENS_DATA_DSN")
	if admin == "" || data == "" {
		t.Skip("QUERYLENS_META_DSN and QUERYLENS_DATA_DSN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	cfg := config.Config{
		MetaDSN: e2eDatabase(t, admin), DataDSN: data, AllowedTables: []string{"public.*"},
		MaxRows: 50, MaxCost: 100000, StatementTimeout: 5 * time.Second, MinScore: 0.05,
		EmbedProvider: "fake", EmbedModel: "fake-hash", EmbedDim: 512, LLMProvider: "none",
	}
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	gen := &scriptedGenerator{sqls: []string{
		`SELECT m.name, sum(r.amount_paise) / 100 AS rupees FROM merchants m JOIN refunds r ON m.id = r.merchant_id GROUP BY m.name`,
		`SELECT m.name, sum(r.amount_paise) / 100 AS rupees FROM refunds r JOIN transactions t ON t.id = r.transaction_id JOIN merchants m ON m.id = t.merchant_id WHERE r.status = 'SUCCESS' GROUP BY m.name ORDER BY rupees DESC LIMIT 5`,
	}}
	limits := postgres.SessionLimits{StatementTimeout: cfg.StatementTimeout, SearchPath: defaultSchema}
	svc := service.NewSQL(service.SQLConfig{MaxRows: cfg.MaxRows, MaxCost: cfg.MaxCost}, pgquery.NewGuard(cfg.AllowedTables, defaultSchema),
		postgres.NewPlanner(a.data, limits), postgres.NewExecutor(a.data, limits), gen, a.Retrieval, nil, nil)

	res, err := svc.GenerateSQL(ctx, "top merchants by refunded rupees", []string{"refunds", "transactions", "merchants"})
	if err != nil {
		t.Fatal(err)
	}
	if len(gen.requests) != 2 || !strings.Contains(gen.requests[1].Feedback, "merchant_id does not exist") {
		t.Fatalf("planner error not fed back: %d requests, feedback %q", len(gen.requests), gen.requests[len(gen.requests)-1].Feedback)
	}
	if res.Validated == nil || res.Plan == nil || res.Plan.TotalCost <= 0 || res.Rejection != nil {
		t.Fatalf("corrected SQL should validate and plan: %+v", res)
	}
}
