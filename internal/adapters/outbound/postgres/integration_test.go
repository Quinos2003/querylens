//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

// These tests need QUERYLENS_META_DSN pointing at a superuser connection (docker compose default).
// They create their own schema and read-only role, so they do not depend on seed data.

const (
	itSchema = "it_probe"
	itRole   = "querylens_it_ro"
	itPass   = "querylens_it_ro"
)

type env struct {
	meta *pgxpool.Pool
	data *pgxpool.Pool
}

func setup(t *testing.T) env {
	t.Helper()
	dsn := os.Getenv("QUERYLENS_META_DSN")
	if dsn == "" {
		t.Skip("QUERYLENS_META_DSN not set")
	}
	ctx := context.Background()
	dsn = ensureTestDatabase(t, dsn)
	meta, err := OpenMeta(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(meta.Close)

	stmts := []string{
		`DROP SCHEMA IF EXISTS ` + itSchema + ` CASCADE`,
		`DO $$ BEGIN
		   IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '` + itRole + `') THEN
		     CREATE ROLE ` + itRole + ` LOGIN PASSWORD '` + itPass + `';
		   END IF;
		 END $$`,
		`CREATE SCHEMA ` + itSchema,
		`CREATE TABLE ` + itSchema + `.merchants (id int PRIMARY KEY, name text NOT NULL)`,
		`COMMENT ON TABLE ` + itSchema + `.merchants IS 'Merchants accepting payments'`,
		`CREATE TABLE ` + itSchema + `.payments (
		   id int PRIMARY KEY,
		   merchant_id int NOT NULL REFERENCES ` + itSchema + `.merchants(id),
		   status text NOT NULL,
		   amount_paise bigint NOT NULL,
		   ref uuid NOT NULL DEFAULT gen_random_uuid(),
		   fee numeric(12,4) NOT NULL DEFAULT 1.2345)`,
		`COMMENT ON COLUMN ` + itSchema + `.payments.status IS 'Payment outcome'`,
		`CREATE TABLE ` + itSchema + `.secrets (id int, value text)`,
		`INSERT INTO ` + itSchema + `.merchants SELECT g, 'm' || g FROM generate_series(1, 5) g`,
		`INSERT INTO ` + itSchema + `.payments (id, merchant_id, status, amount_paise)
		   SELECT g, 1 + g % 5, (ARRAY['SUCCESS','FAILED','PENDING'])[1 + g % 3], g * 100 FROM generate_series(1, 1000) g`,
		`ANALYZE ` + itSchema + `.payments`,
		`GRANT USAGE ON SCHEMA ` + itSchema + ` TO ` + itRole,
		`GRANT SELECT ON ` + itSchema + `.merchants, ` + itSchema + `.payments TO ` + itRole,
	}
	for _, s := range stmts {
		if _, err := meta.Exec(ctx, s); err != nil {
			t.Fatalf("setup %q: %v", s, err)
		}
	}
	if err := Migrate(ctx, meta, 4, "it-fake"); err != nil && !strings.Contains(err.Error(), "was created with") {
		t.Fatal(err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	roDSN := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", itRole, itPass, cfg.ConnConfig.Host, cfg.ConnConfig.Port, cfg.ConnConfig.Database)
	data, err := OpenData(ctx, roDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	return env{meta: meta, data: data}
}

// ensureTestDatabase creates querylens_it next to the configured database so tests never touch real indexes.
func ensureTestDatabase(t *testing.T, dsn string) string {
	t.Helper()
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var exists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'querylens_it')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		if _, err := admin.Exec(ctx, `CREATE DATABASE querylens_it`); err != nil && !strings.Contains(err.Error(), "already exists") {
			t.Fatal(err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.ConnConfig
	return fmt.Sprintf("postgres://%s:%s@%s:%d/querylens_it?sslmode=disable", c.User, c.Password, c.Host, c.Port)
}

func limits() SessionLimits {
	return SessionLimits{StatementTimeout: 2 * time.Second, SearchPath: itSchema}
}

// Proves the second line of defence: writes fail on the data connection even if the guard were bypassed.
func TestReadOnlyRoleCannotWrite(t *testing.T) {
	e := setup(t)
	ex := NewExecutor(e.data, limits())
	ctx := context.Background()
	for _, sql := range []string{
		"DELETE FROM payments",
		"UPDATE payments SET status = 'x'",
		"INSERT INTO merchants VALUES (99, 'evil')",
		"WITH d AS (DELETE FROM payments RETURNING *) SELECT count(*) FROM d",
		"CREATE TABLE stolen AS SELECT * FROM payments",
		"DROP TABLE payments",
		"TRUNCATE payments",
		"SELECT * FROM secrets",
		"SELECT setval('pg_catalog.pg_class_oid_seq', 1)",
		"SELECT 1; DELETE FROM payments",
	} {
		if _, err := ex.Execute(ctx, sql, 10); err == nil {
			t.Errorf("expected failure for %q", sql)
		}
	}
	// Direct pool access, outside the executor's read-only transaction, must also fail.
	if _, err := e.data.Exec(ctx, "DELETE FROM it_probe.payments"); err == nil {
		t.Fatal("data role deleted rows outside the executor")
	}
	var n int
	if err := e.meta.QueryRow(ctx, "SELECT count(*) FROM it_probe.payments").Scan(&n); err != nil || n != 1000 {
		t.Fatalf("payments count = %d, err = %v", n, err)
	}
}

func TestExecutorCapsRowsAndNormalisesValues(t *testing.T) {
	e := setup(t)
	res, err := NewExecutor(e.data, limits()).Execute(context.Background(), "SELECT id, ref, fee, status FROM payments ORDER BY id", 7)
	if err != nil {
		t.Fatal(err)
	}
	if res.RowCount != 7 || !res.Truncated {
		t.Fatalf("rows=%d truncated=%v", res.RowCount, res.Truncated)
	}
	if strings.Join(res.Columns, ",") != "id,ref,fee,status" {
		t.Fatalf("columns = %v", res.Columns)
	}
	if s, ok := res.Rows[0][1].(string); !ok || len(s) != 36 {
		t.Fatalf("uuid not normalised: %#v", res.Rows[0][1])
	}
	if s, ok := res.Rows[0][2].(string); !ok || s != "1.2345" {
		t.Fatalf("numeric lost precision: %#v", res.Rows[0][2])
	}
}

func TestExecutorStatementTimeout(t *testing.T) {
	e := setup(t)
	ex := NewExecutor(e.data, SessionLimits{StatementTimeout: 200 * time.Millisecond, SearchPath: itSchema})
	start := time.Now()
	_, err := ex.Execute(context.Background(), "SELECT count(*) FROM generate_series(1, 200000000)", 10)
	if err == nil || !strings.Contains(err.Error(), "statement timeout") || !errors.Is(err, domain.ErrTimeout) {
		t.Fatalf("expected statement timeout, got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("timeout did not stop the query promptly")
	}
}

func TestPlannerEstimatesWithoutExecuting(t *testing.T) {
	e := setup(t)
	plan, err := NewPlanner(e.data, limits()).Explain(context.Background(), "SELECT * FROM payments p JOIN merchants m ON m.id = p.merchant_id")
	if err != nil {
		t.Fatal(err)
	}
	if plan.TotalCost <= 0 || plan.PlanRows <= 0 || !strings.Contains(plan.Raw, "Plan") {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPlannerRejectsQueriesPostgresCannotPlan(t *testing.T) {
	e := setup(t)
	p := NewPlanner(e.data, limits())
	for _, sql := range []string{
		"SELECT merchant_ref FROM payments",
		"SELECT * FROM no_such_table",
		"SELECT amount_paise + 'x'::date FROM payments",
	} {
		_, err := p.Explain(context.Background(), sql)
		rej, ok := domain.AsReject(err)
		if !ok || rej.Code != domain.RejectInvalidQuery || !strings.Contains(rej.Reason, "SQLSTATE") {
			t.Errorf("%q: err = %v, want invalid_query reject", sql, err)
		}
	}
}

func TestIntrospectorSeesOnlyGrantedTables(t *testing.T) {
	e := setup(t)
	tables, err := NewIntrospector(e.data).ListTables(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]domain.Table{}
	for _, tb := range tables {
		if tb.Schema == itSchema {
			byName[tb.Name] = tb
		}
	}
	if _, ok := byName["secrets"]; ok {
		t.Fatal("introspector exposed a table without SELECT grant")
	}
	p, ok := byName["payments"]
	if !ok {
		t.Fatalf("payments missing, got %v", byName)
	}
	if len(p.ForeignKeys) != 1 || p.ForeignKeys[0].RefTable != "merchants" {
		t.Fatalf("fks = %+v", p.ForeignKeys)
	}
	var status domain.Column
	for _, c := range p.Columns {
		if c.Name == "status" {
			status = c
		}
	}
	if status.Comment != "Payment outcome" || strings.Join(status.SampleValues, ",") != "FAILED,PENDING,SUCCESS" {
		t.Fatalf("status column = %+v", status)
	}
	if byName["merchants"].Comment != "Merchants accepting payments" {
		t.Fatalf("merchants comment = %q", byName["merchants"].Comment)
	}
}

func TestSchemaAndDocIndexRoundTrip(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.meta.Exec(ctx, "TRUNCATE querylens.schema_embeddings, querylens.doc_chunks"); err != nil {
		t.Fatal(err)
	}
	si := NewSchemaIndex(e.meta)
	entries := []domain.SchemaEntry{
		{Kind: "table", Schema: itSchema, Table: "payments", Description: "payments", ContentHash: "h1"},
		{Kind: "column", Schema: itSchema, Table: "payments", Column: "status", Description: "status", ContentHash: "h2"},
		{Kind: "table", Schema: itSchema, Table: "merchants", Description: "merchants", ContentHash: "h3"},
	}
	vecs := [][]float32{{1, 0, 0, 0}, {0.9, 0.1, 0, 0}, {0, 1, 0, 0}}
	if err := si.Upsert(ctx, entries, vecs); err != nil {
		t.Fatal(err)
	}
	hits, err := si.Search(ctx, []float32{1, 0, 0, 0}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Entry.Table != "payments" || hits[0].Score < 0.99 {
		t.Fatalf("hits = %+v", hits)
	}
	deleted, err := si.DeleteExcept(ctx, []domain.SchemaEntryKey{entries[0].Key()})
	if err != nil || deleted != 2 {
		t.Fatalf("deleted = %d, err = %v", deleted, err)
	}
	if tb, col, _ := si.Count(ctx); tb != 1 || col != 0 {
		t.Fatalf("counts = %d, %d", tb, col)
	}

	di := NewDocIndex(e.meta)
	chunks := []domain.DocChunk{
		{Source: "a.md", Index: 0, Content: "refunds", TokenCount: 1, Heading: "Refunds", ContentHash: "c0"},
		{Source: "a.md", Index: 1, Content: "mandates", TokenCount: 1, ContentHash: "c1"},
	}
	if err := di.Upsert(ctx, chunks, [][]float32{{0, 0, 1, 0}, {0, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	got, err := di.Search(ctx, []float32{0, 0, 1, 0}, 1)
	if err != nil || len(got) != 1 || got[0].Chunk.Heading != "Refunds" {
		t.Fatalf("doc search = %+v, err = %v", got, err)
	}
	if n, _ := di.DeleteFrom(ctx, "a.md", 1); n != 1 {
		t.Fatalf("deleted %d chunks", n)
	}
	if h, _ := di.Hashes(ctx, "a.md"); len(h) != 1 || h[0] != "c0" {
		t.Fatalf("hashes = %v", h)
	}
	if n, _ := di.DeleteSourcesExcept(ctx, []string{"b.md"}); n != 1 {
		t.Fatalf("pruned %d chunks", n)
	}
}

func TestAuditRecord(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	marker := fmt.Sprintf("SELECT %d", rand.Int())
	cost, rows := 12.5, 3
	if err := NewAuditLog(e.meta).Record(ctx, domain.AuditRecord{Tool: "run_query", SQL: marker, Status: domain.AuditOK, EstCost: &cost, RowCount: &rows, Duration: 15 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	var status string
	var dur int
	if err := e.meta.QueryRow(ctx, "SELECT status, duration_ms FROM querylens.query_audit WHERE sql = $1", marker).Scan(&status, &dur); err != nil || status != "ok" || dur != 15 {
		t.Fatalf("status=%s dur=%d err=%v", status, dur, err)
	}
}

// auditTestDB migrates a throwaway database, because pruning deletes across the whole audit table and
// must never touch the rows of the database QUERYLENS_META_DSN points at.
func auditTestDB(t *testing.T, name string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("QUERYLENS_META_DSN")
	if dsn == "" {
		t.Skip("QUERYLENS_META_DSN not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	drop := func() { _, _ = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+name+` WITH (FORCE)`) }
	drop()
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	c := admin.Config()
	meta, err := OpenMeta(ctx, fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", c.User, c.Password, c.Host, c.Port, name))
	if err != nil {
		drop()
		t.Fatal(err)
	}
	// Cleanups run last-in first-out: close the pool, then drop the database.
	t.Cleanup(drop)
	t.Cleanup(meta.Close)
	if err := Migrate(ctx, meta, 8, "fake-it"); err != nil {
		t.Fatal(err)
	}
	return meta
}

func TestAuditTruncatesAndPrunes(t *testing.T) {
	meta := auditTestDB(t, "querylens_audit_prune_it")
	ctx := context.Background()
	log := NewAuditLog(meta)
	marker := fmt.Sprintf("SELECT %d ", rand.Int())
	if err := log.Record(ctx, domain.AuditRecord{Tool: "run_query", SQL: marker + strings.Repeat("x", 5000), Status: domain.AuditOK}); err != nil {
		t.Fatal(err)
	}
	var id int64
	var n int
	if err := meta.QueryRow(ctx, "SELECT id, length(sql) FROM querylens.query_audit WHERE sql LIKE $1", marker+"%").Scan(&id, &n); err != nil || n != maxAuditText {
		t.Fatalf("stored sql length = %d err = %v", n, err)
	}
	if _, err := meta.Exec(ctx, "UPDATE querylens.query_audit SET created_at = now() - interval '8 days' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	pruned, err := log.Prune(ctx, 7*24*time.Hour, 0)
	if err != nil || pruned < 1 {
		t.Fatalf("pruned = %d err = %v", pruned, err)
	}
	if err := meta.QueryRow(ctx, "SELECT count(*) FROM querylens.query_audit WHERE id = $1", id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old row still there: %d %v", n, err)
	}
}

func TestAuditPruneKeepsNewestRows(t *testing.T) {
	meta := auditTestDB(t, "querylens_audit_it")
	ctx := context.Background()
	log := NewAuditLog(meta)
	for i := range 5 {
		if err := log.Record(ctx, domain.AuditRecord{Tool: "run_query", SQL: fmt.Sprintf("SELECT %d", i), Status: domain.AuditOK}); err != nil {
			t.Fatal(err)
		}
	}
	var newest int64
	if err := meta.QueryRow(ctx, "SELECT max(id) FROM querylens.query_audit").Scan(&newest); err != nil {
		t.Fatal(err)
	}
	if _, err := log.Prune(ctx, 0, 3); err != nil {
		t.Fatal(err)
	}
	var n int
	var top int64
	if err := meta.QueryRow(ctx, "SELECT count(*), max(id) FROM querylens.query_audit").Scan(&n, &top); err != nil || n != 3 || top != newest {
		t.Fatalf("rows = %d newest = %d (want 3, %d) err = %v", n, top, newest, err)
	}
	if _, err := log.Prune(ctx, 0, 3); err != nil {
		t.Fatal(err)
	}
	if err := meta.QueryRow(ctx, "SELECT count(*) FROM querylens.query_audit").Scan(&n); err != nil || n != 3 {
		t.Fatalf("second prune changed count to %d: %v", n, err)
	}
}

func TestMigrateRejectsDimensionChange(t *testing.T) {
	e := setup(t)
	var dim string
	if err := e.meta.QueryRow(context.Background(), "SELECT value FROM querylens.meta WHERE key = 'embed_dim'").Scan(&dim); err != nil {
		t.Fatal(err)
	}
	err := Migrate(context.Background(), e.meta, 7, "other")
	if err == nil || !strings.Contains(err.Error(), "was created with embed_dim="+dim) {
		t.Fatalf("expected dimension mismatch error, got %v", err)
	}
}
