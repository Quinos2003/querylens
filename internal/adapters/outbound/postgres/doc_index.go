package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

type DocIndex struct {
	pool *pgxpool.Pool
}

func NewDocIndex(pool *pgxpool.Pool) *DocIndex {
	return &DocIndex{pool: pool}
}

func (d *DocIndex) Hashes(ctx context.Context, source string) (map[int]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT chunk_index, content_hash FROM querylens.doc_chunks WHERE source = $1`, source)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	for rows.Next() {
		var i int
		var h string
		if err := rows.Scan(&i, &h); err != nil {
			return nil, err
		}
		out[i] = h
	}
	return out, rows.Err()
}

func (d *DocIndex) Upsert(ctx context.Context, chunks []domain.DocChunk, vectors [][]float32) error {
	if len(chunks) != len(vectors) {
		return fmt.Errorf("upsert: %d chunks but %d vectors", len(chunks), len(vectors))
	}
	batch := &pgx.Batch{}
	for i, c := range chunks {
		meta, err := json.Marshal(map[string]string{"heading": c.Heading})
		if err != nil {
			return err
		}
		batch.Queue(`
INSERT INTO querylens.doc_chunks (source, chunk_index, content, token_count, embedding, metadata, content_hash)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (source, chunk_index)
DO UPDATE SET content = EXCLUDED.content, token_count = EXCLUDED.token_count, embedding = EXCLUDED.embedding,
              metadata = EXCLUDED.metadata, content_hash = EXCLUDED.content_hash, created_at = now()`,
			c.Source, c.Index, c.Content, c.TokenCount, pgvector.NewVector(vectors[i]), meta, c.ContentHash)
	}
	return d.pool.SendBatch(ctx, batch).Close()
}

func (d *DocIndex) DeleteFrom(ctx context.Context, source string, fromIndex int) (int, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM querylens.doc_chunks WHERE source = $1 AND chunk_index >= $2`, source, fromIndex)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (d *DocIndex) DeleteSourcesExcept(ctx context.Context, keep []string) (int, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM querylens.doc_chunks WHERE NOT (source = ANY ($1::text[]))`, keep)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (d *DocIndex) Search(ctx context.Context, vector []float32, limit int) ([]domain.ScoredChunk, error) {
	rows, err := d.pool.Query(ctx, `
SELECT source, chunk_index, content, token_count, coalesce(metadata->>'heading', ''), content_hash, 1 - (embedding <=> $1)
FROM querylens.doc_chunks
ORDER BY embedding <=> $1
LIMIT $2`, pgvector.NewVector(vector), limit)
	if err != nil {
		return nil, err
	}
	var out []domain.ScoredChunk
	for rows.Next() {
		var s domain.ScoredChunk
		c := &s.Chunk
		if err := rows.Scan(&c.Source, &c.Index, &c.Content, &c.TokenCount, &c.Heading, &c.ContentHash, &s.Score); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DocIndex) Count(ctx context.Context) (sources, chunks int, err error) {
	err = d.pool.QueryRow(ctx, `SELECT count(DISTINCT source), count(*) FROM querylens.doc_chunks`).Scan(&sources, &chunks)
	return sources, chunks, err
}
