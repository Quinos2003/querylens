CREATE EXTENSION IF NOT EXISTS vector;
CREATE SCHEMA IF NOT EXISTS querylens;

CREATE TABLE IF NOT EXISTS querylens.meta (
    key   text PRIMARY KEY,
    value text NOT NULL
);

CREATE TABLE IF NOT EXISTS querylens.schema_embeddings (
    id            bigserial PRIMARY KEY,
    kind          text        NOT NULL CHECK (kind IN ('table', 'column')),
    schema_name   text        NOT NULL,
    table_name    text        NOT NULL,
    column_name   text        NOT NULL DEFAULT '',
    description   text        NOT NULL,
    embedding     vector({{EMBED_DIM}}) NOT NULL,
    content_hash  text        NOT NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (kind, schema_name, table_name, column_name)
);
CREATE INDEX IF NOT EXISTS schema_embeddings_hnsw ON querylens.schema_embeddings USING hnsw (embedding vector_cosine_ops);

CREATE TABLE IF NOT EXISTS querylens.doc_chunks (
    id            bigserial PRIMARY KEY,
    source        text        NOT NULL,
    chunk_index   int         NOT NULL,
    content       text        NOT NULL,
    token_count   int         NOT NULL,
    embedding     vector({{EMBED_DIM}}) NOT NULL,
    metadata      jsonb       NOT NULL DEFAULT '{}',
    content_hash  text        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source, chunk_index)
);
CREATE INDEX IF NOT EXISTS doc_chunks_hnsw ON querylens.doc_chunks USING hnsw (embedding vector_cosine_ops);
CREATE INDEX IF NOT EXISTS doc_chunks_metadata ON querylens.doc_chunks USING gin (metadata);

CREATE TABLE IF NOT EXISTS querylens.query_audit (
    id             bigserial PRIMARY KEY,
    tool           text        NOT NULL,
    question       text,
    sql            text        NOT NULL,
    status         text        NOT NULL,
    reject_reason  text,
    est_cost       double precision,
    row_count      int,
    duration_ms    int,
    created_at     timestamptz NOT NULL DEFAULT now()
);
