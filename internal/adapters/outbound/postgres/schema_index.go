package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type SchemaIndex struct {
	pool *pgxpool.Pool
}

func NewSchemaIndex(pool *pgxpool.Pool) *SchemaIndex {
	return &SchemaIndex{pool: pool}
}

func (s *SchemaIndex) Hashes(ctx context.Context) (map[domain.SchemaEntryKey]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT kind, schema_name, table_name, column_name, content_hash FROM querylens.schema_embeddings`)
	if err != nil {
		return nil, err
	}
	out := map[domain.SchemaEntryKey]string{}
	for rows.Next() {
		var k domain.SchemaEntryKey
		var h string
		if err := rows.Scan(&k.Kind, &k.Schema, &k.Table, &k.Column, &h); err != nil {
			return nil, err
		}
		out[k] = h
	}
	return out, rows.Err()
}

func (s *SchemaIndex) Upsert(ctx context.Context, entries []domain.SchemaEntry, vectors [][]float32) error {
	if len(entries) != len(vectors) {
		return fmt.Errorf("upsert: %d entries but %d vectors", len(entries), len(vectors))
	}
	batch := &pgx.Batch{}
	for i, e := range entries {
		batch.Queue(`
INSERT INTO querylens.schema_embeddings (kind, schema_name, table_name, column_name, description, embedding, content_hash, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, now())
ON CONFLICT (kind, schema_name, table_name, column_name)
DO UPDATE SET description = EXCLUDED.description, embedding = EXCLUDED.embedding,
              content_hash = EXCLUDED.content_hash, updated_at = now()`,
			e.Kind, e.Schema, e.Table, e.Column, e.Description, pgvector.NewVector(vectors[i]), e.ContentHash)
	}
	return s.pool.SendBatch(ctx, batch).Close()
}

func (s *SchemaIndex) DeleteExcept(ctx context.Context, keep []domain.SchemaEntryKey) (int, error) {
	kinds := make([]string, len(keep))
	schemas := make([]string, len(keep))
	tables := make([]string, len(keep))
	cols := make([]string, len(keep))
	for i, k := range keep {
		kinds[i], schemas[i], tables[i], cols[i] = k.Kind, k.Schema, k.Table, k.Column
	}
	tag, err := s.pool.Exec(ctx, `
DELETE FROM querylens.schema_embeddings e
WHERE NOT EXISTS (
  SELECT 1 FROM unnest($1::text[], $2::text[], $3::text[], $4::text[]) AS k(kind, schema_name, table_name, column_name)
  WHERE k.kind = e.kind AND k.schema_name = e.schema_name AND k.table_name = e.table_name AND k.column_name = e.column_name)`,
		kinds, schemas, tables, cols)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *SchemaIndex) Search(ctx context.Context, vector []float32, limit int) ([]domain.SchemaHit, error) {
	rows, err := s.pool.Query(ctx, `
SELECT kind, schema_name, table_name, column_name, description, content_hash, 1 - (embedding <=> $1) AS score
FROM querylens.schema_embeddings
ORDER BY embedding <=> $1
LIMIT $2`, pgvector.NewVector(vector), limit)
	if err != nil {
		return nil, err
	}
	var out []domain.SchemaHit
	for rows.Next() {
		var h domain.SchemaHit
		e := &h.Entry
		if err := rows.Scan(&e.Kind, &e.Schema, &e.Table, &e.Column, &e.Description, &e.ContentHash, &h.Score); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *SchemaIndex) Count(ctx context.Context) (tables, columns int, err error) {
	err = s.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE kind = 'table'), count(*) FILTER (WHERE kind = 'column')
FROM querylens.schema_embeddings`).Scan(&tables, &columns)
	return tables, columns, err
}
