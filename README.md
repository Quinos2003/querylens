# querylens

Ask your database questions in plain English, safely.

querylens is an [MCP](https://modelcontextprotocol.io) server, written in Go, that gives an LLM (Claude Desktop, Claude Code, any MCP client) structured, read-only access to a PostgreSQL database. It combines three things:

- **Semantic schema search**: table and column descriptions are embedded into pgvector, so the model finds the right tables by meaning instead of by guessing names.
- **RAG over documents**: runbooks, data dictionaries and notes are chunked, embedded and retrievable as context.
- **Text-to-SQL with a safety layer**: natural language becomes SQL, but nothing executes until it passes a real Postgres parser, a table allowlist, a cost check and a read-only role.

The interesting engineering is in the last part. Generating SQL is easy. Running model-written SQL against real data without regretting it is not.

---

## Contents

- [Why](#why)
- [Features](#features)
- [Architecture](#architecture)
- [How a question flows through the system](#how-a-question-flows-through-the-system)
- [MCP tools](#mcp-tools)
- [Data model](#data-model)
- [The SQL safety model](#the-sql-safety-model)
- [RAG: how retrieval works](#rag-how-retrieval-works)
- [Project layout](#project-layout)
- [Configuration](#configuration)
- [Quickstart](#quickstart)
- [Connecting an MCP client](#connecting-an-mcp-client)
- [Sample dataset](#sample-dataset)
- [Testing](#testing)
- [Roadmap](#roadmap)

---

## Why

Pointing an LLM at a database usually fails in one of three ways:

1. **Wrong tables.** The whole schema doesn't fit in the prompt, so the model guesses names and hallucinates columns.
2. **Unsafe execution.** Model output is passed straight to `db.Query`. One `DELETE` or one unbounded cross join and you have an incident.
3. **No verifiability.** The user gets an answer but never sees the SQL that produced it.

querylens addresses each:

| Problem | Fix |
|---|---|
| Wrong tables | Retrieve only the 3-5 relevant tables via vector search, inject just those schemas |
| Unsafe execution | Parse, allowlist, cost-check, then run under a read-only role with a timeout and row cap |
| No verifiability | `generate_sql` and `run_query` are separate tools; the SQL is always returned with the rows |

---

## Features

- MCP server over **stdio** (local clients) and **streamable HTTP** (remote clients)
- Schema introspection from `information_schema` and `pg_catalog`, including comments, foreign keys and sample values
- Embeddings via **OpenAI** (`text-embedding-3-small`) or **Ollama** (fully local, e.g. `nomic-embed-text`)
- Vector storage and HNSW search via **pgvector**
- Document ingestion with token-aware chunking and overlap (Markdown, plain text)
- SQL generation via **Claude** with schema-grounded prompts and few-shot examples
- SQL validation using `pg_query_go`, the actual Postgres parser, not regexes
- `EXPLAIN`-based cost gate before execution
- Execution under a dedicated read-only role with `statement_timeout` and a hard row cap
- Audit log of every generated and executed query
- Indexer CLI to (re)build schema embeddings and ingest documents
- Docker Compose setup with Postgres + pgvector and a synthetic UPI payments dataset

---

## Architecture

```mermaid
flowchart LR
    subgraph Client
        C[MCP client<br/>Claude Desktop / Claude Code]
    end

    subgraph querylens["querylens (Go)"]
        T[MCP tool handlers]
        R[Retriever]
        G[SQL generator]
        V[SQL guard]
        X[Executor]
        E[Embedder]
        A[Audit log]
    end

    subgraph External
        LLM[Claude API]
        EMB[OpenAI / Ollama<br/>embeddings]
    end

    subgraph Postgres
        META[(querylens schema<br/>schema_embeddings<br/>doc_chunks<br/>query_audit)]
        DATA[(Target data<br/>read-only role)]
    end

    C <-->|stdio / HTTP| T
    T --> R
    T --> G
    T --> V
    T --> X
    R --> E
    E --> EMB
    R --> META
    G --> LLM
    G --> R
    V -->|EXPLAIN| DATA
    X --> DATA
    T --> A
    A --> META
```

```
                    ┌──────────────────────────────┐
                    │          MCP client          │
                    └──────────────┬───────────────┘
                                   │ stdio / streamable HTTP
┌──────────────────────────────────▼───────────────────────────────────┐
│ querylens                                                            │
│                                                                      │
│  tools ──► retriever ──► embedder ──► OpenAI / Ollama                │
│    │           │                                                     │
│    │           └──────► pgvector (schema_embeddings, doc_chunks)     │
│    │                                                                 │
│    ├────► generator ──► Claude API  (uses retriever for context)     │
│    │                                                                 │
│    ├────► sqlguard ──► parse ─► allowlist ─► limit ─► EXPLAIN cost   │
│    │                                                                 │
│    └────► executor ──► read-only role, statement_timeout, row cap    │
│                                                                      │
│  audit log ──► query_audit                                           │
└──────────────────────────────────────────────────────────────────────┘
```

Two separate database connections are used on purpose:

| Connection | Role | Used for |
|---|---|---|
| `QUERYLENS_META_DSN` | read/write on the `querylens` schema only | embeddings, chunks, audit log |
| `QUERYLENS_DATA_DSN` | read-only (`SELECT` grants only) | `EXPLAIN` and query execution |

Even if every application-level check failed, the data connection cannot write. Defence in depth, not trust in the validator.

Metadata and target data can live in the same Postgres instance (default for local dev) or in different ones.

---

## How a question flows through the system

Question: *"Which merchants had the most failed payments last week?"*

```mermaid
sequenceDiagram
    participant U as MCP client
    participant Q as querylens
    participant P as pgvector
    participant L as Claude
    participant D as Postgres (read-only)

    U->>Q: search_tables("failed payments by merchant")
    Q->>P: embed query, HNSW cosine search
    P-->>Q: transactions, merchants, failure_codes
    Q-->>U: ranked tables + descriptions

    U->>Q: generate_sql(question)
    Q->>P: retrieve relevant schemas + doc chunks
    Q->>L: prompt(question, schemas, examples)
    L-->>Q: SQL + reasoning
    Q->>Q: sqlguard.Validate (parse, allowlist, limit)
    Q-->>U: SQL, tables used, warnings

    U->>Q: run_query(sql)
    Q->>Q: sqlguard.Validate again (never trust input)
    Q->>D: EXPLAIN (FORMAT JSON)
    D-->>Q: estimated cost / rows
    Q->>D: SET statement_timeout; SELECT ... LIMIT n
    D-->>Q: rows
    Q->>P: write audit record
    Q-->>U: rows + executed SQL + timing
```

`run_query` re-validates its input even though `generate_sql` already did. The client can send any SQL to `run_query`, so it is treated as untrusted every time.

---

## MCP tools

| Tool | Input | Output | Side effects |
|---|---|---|---|
| `search_tables` | `query`, `limit` (default 5) | Ranked tables with description and similarity score | None |
| `get_schema` | `tables[]` | Columns, types, nullability, comments, PK/FK, sample values | None |
| `search_docs` | `query`, `limit` | Ranked document chunks with source and score | None |
| `generate_sql` | `question`, optional `tables[]` | SQL, tables referenced, explanation, validation warnings | One LLM call |
| `validate_sql` | `sql` | Pass/fail, normalised SQL, reasons | None |
| `explain_query` | `sql` | Validated SQL + Postgres plan with estimated cost and rows | `EXPLAIN` only, no execution |
| `run_query` | `sql`, optional `max_rows` | Columns, rows, row count, truncated flag, duration | Read-only execution, audit row |

Design choices:

- **Generate and run are separate.** The caller sees the SQL before anything touches data. Collapsing them into a single `ask` tool is the most common mistake in text-to-SQL demos.
- **Small, composable tools.** An agent can call `search_tables` then `get_schema` and write SQL itself without ever using `generate_sql`. The guard still applies at `run_query`.
- **Errors are data.** A rejected query returns a structured reason (`"statement type DELETE not allowed"`, `"table payroll not in allowlist"`) so the model can self-correct.

---

## Data model

All querylens state lives in a dedicated `querylens` schema.

```sql
CREATE EXTENSION IF NOT EXISTS vector;
CREATE SCHEMA IF NOT EXISTS querylens;

-- One row per table and one row per column.
CREATE TABLE querylens.schema_embeddings (
    id            bigserial PRIMARY KEY,
    kind          text        NOT NULL CHECK (kind IN ('table', 'column')),
    schema_name   text        NOT NULL,
    table_name    text        NOT NULL,
    column_name   text,                       -- NULL for kind = 'table'
    description   text        NOT NULL,       -- text that was embedded
    embedding     vector(1536) NOT NULL,      -- dimension set by EMBED_DIM at migration time
    content_hash  text        NOT NULL,       -- skip re-embedding unchanged entries
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (kind, schema_name, table_name, column_name)
);
CREATE INDEX ON querylens.schema_embeddings USING hnsw (embedding vector_cosine_ops);

-- Chunks of ingested documents (RAG).
CREATE TABLE querylens.doc_chunks (
    id            bigserial PRIMARY KEY,
    source        text        NOT NULL,       -- file path or URI
    chunk_index   int         NOT NULL,
    content       text        NOT NULL,
    token_count   int         NOT NULL,
    embedding     vector(1536) NOT NULL,
    metadata      jsonb       NOT NULL DEFAULT '{}',
    content_hash  text        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source, chunk_index)
);
CREATE INDEX ON querylens.doc_chunks USING hnsw (embedding vector_cosine_ops);
CREATE INDEX ON querylens.doc_chunks USING gin (metadata);

-- Every generated or executed query.
CREATE TABLE querylens.query_audit (
    id             bigserial PRIMARY KEY,
    tool           text        NOT NULL,      -- generate_sql | run_query | explain_query
    question       text,
    sql            text        NOT NULL,
    status         text        NOT NULL,      -- ok | rejected | error
    reject_reason  text,
    est_cost       double precision,
    row_count      int,
    duration_ms    int,
    created_at     timestamptz NOT NULL DEFAULT now()
);
```

What gets embedded for a table is not just its name. The indexer builds a description like:

```
Table public.transactions: UPI payment transactions, one row per payment attempt.
Columns: id (uuid, PK), payer_vpa (text), payee_vpa (text), merchant_id (uuid, FK merchants.id),
amount_paise (bigint), status (text: SUCCESS | FAILED | PENDING), failure_code (text, FK failure_codes.code),
created_at (timestamptz).
Related: merchants, failure_codes.
```

Table and column comments (`COMMENT ON ...`) are included when present. Better comments give better retrieval, which is the cheapest quality lever you have.

`content_hash` makes re-indexing incremental: unchanged descriptions are not re-embedded.

---

## The SQL safety model

Every SQL string from `generate_sql`, `validate_sql`, `explain_query` and `run_query` passes through `sqlguard` in this order. Any failure rejects the query with a structured reason.

| # | Check | How |
|---|---|---|
| 1 | Parses as Postgres | `pg_query_go` (libpg_query, the real Postgres parser) |
| 2 | Exactly one statement | Reject `SELECT 1; DROP TABLE x` |
| 3 | Statement is `SELECT` | Walk the AST; reject DML, DDL, `COPY`, `SET`, `CALL`, `DO`, transaction control |
| 4 | No data-modifying CTEs | Reject `WITH x AS (DELETE ... RETURNING *) SELECT ...` |
| 5 | No locking clauses | Reject `FOR UPDATE` / `FOR SHARE` |
| 6 | Tables in allowlist | Every `RangeVar` must match `QUERYLENS_ALLOWED_TABLES` (supports `schema.*`) |
| 7 | No blocked functions | Deny `pg_sleep`, `pg_read_file`, `dblink*`, `lo_*`, `pg_terminate_backend`, `set_config`, etc. |
| 8 | Bounded result | Add `LIMIT max_rows` if absent; clamp an existing larger `LIMIT` |
| 9 | Cost gate | `EXPLAIN (FORMAT JSON)`; reject if `Total Cost > QUERYLENS_MAX_COST` |

Then execution:

- Runs on `QUERYLENS_DATA_DSN`, a role with only `SELECT` grants
- Inside `BEGIN READ ONLY` with `SET LOCAL statement_timeout` and `SET LOCAL idle_in_transaction_session_timeout`
- Rows streamed and hard-capped at `max_rows` server-side, even if the LIMIT rewrite was somehow bypassed
- Always rolled back, never committed

The validator is the first line, the role and read-only transaction are the second. Either alone should be sufficient. Both are there because the first one is code we wrote.

---

## RAG: how retrieval works

### Indexing (offline, via `querylens-index`)

1. **Introspect** the target database: tables, columns, types, comments, foreign keys, a few distinct sample values for low-cardinality columns.
2. **Describe** each table and column as natural-language text (format above).
3. **Chunk** documents from `QUERYLENS_DOCS_DIR`: split on Markdown headings first, then by token count (~400 tokens, ~60 overlap) so a chunk never cuts a section mid-thought without overlap.
4. **Embed** descriptions and chunks in batches. Skip anything whose `content_hash` is unchanged.
5. **Upsert** into `schema_embeddings` and `doc_chunks`.

### Retrieval (per request)

1. Embed the question with the same model used at index time. Mixing models produces meaningless distances.
2. Cosine-distance search over the HNSW index:
   ```sql
   SELECT table_name, description, 1 - (embedding <=> $1) AS score
   FROM querylens.schema_embeddings
   WHERE kind = 'table'
   ORDER BY embedding <=> $1
   LIMIT $2;
   ```
3. Column-level hits are rolled up to their parent table, so a question about "failure reason" pulls in `transactions` via its `failure_code` column even if the table description scored lower.
4. Foreign-key neighbours of the top tables are added so joins are possible.
5. Results above `QUERYLENS_MIN_SCORE` are returned; the generator injects only those schemas into the prompt.

Why this matters: a schema with 300 tables does not fit in a prompt usefully. Retrieval cuts the context to the handful of tables that matter, which is the single biggest accuracy gain in text-to-SQL.

---

## Project layout

Hexagonal (ports and adapters). The core holds the domain and every policy decision; adapters translate between the core and Postgres, the LLM, embedding APIs and MCP. Dependencies point inwards only, and `internal/core/architecture_test.go` fails the build if anything under `internal/core` imports a non-stdlib, non-core package.

```
querylens/
├── cmd/
│   ├── querylens/                 # MCP server: stdio | streamable HTTP
│   └── querylens-index/           # indexer CLI: migrate | schema | docs | all | stats
├── internal/
│   ├── core/
│   │   ├── domain/                # pure types: Table, Column, DocChunk, ValidatedQuery, QueryResult, RejectError ...
│   │   ├── ports/                 # interfaces: driven (Embedder, SchemaIndex, QueryGuard, QueryExecutor ...)
│   │   │                          #             driving (RetrievalService, SQLService, IndexService)
│   │   └── service/               # use cases; cost gate, row cap, retries and allowlist use live here
│   ├── adapters/
│   │   ├── inbound/
│   │   │   ├── mcp/               # MCP tool handlers: decode, call a service, encode
│   │   │   └── cli/               # indexer commands, docs directory reader
│   │   └── outbound/
│   │       ├── postgres/          # pools, migrations, introspector, pgvector indexes, executor, planner, audit
│   │       ├── pgquery/           # QueryGuard on pg_query_go (the real Postgres parser)
│   │       ├── anthropic/         # SQLGenerator on Claude structured outputs
│   │       ├── openai/            # Embedder
│   │       ├── ollama/            # Embedder, fully local
│   │       ├── fakeembed/         # deterministic offline Embedder for tests and keyless runs
│   │       └── chunker/           # Markdown-aware token chunker
│   ├── app/                       # composition root shared by both commands
│   └── config/                    # env config + validation
├── deploy/
│   ├── docker-compose.yml         # postgres + pgvector, optional ollama profile
│   └── seed/                      # synthetic UPI payments dataset + read-only role
├── docs/                          # sample documents ingested for RAG
├── Makefile
└── README.md
```

Dependencies are kept deliberately small:

| Purpose | Library |
|---|---|
| MCP | `github.com/modelcontextprotocol/go-sdk` |
| Postgres | `github.com/jackc/pgx/v5` |
| pgvector types | `github.com/pgvector/pgvector-go` |
| SQL parsing | `github.com/pganalyze/pg_query_go/v6` (cgo) |
| Claude | `github.com/anthropics/anthropic-sdk-go` |
| Tokens for chunking | `github.com/pkoukk/tiktoken-go` + `tiktoken-go-loader` (offline BPE) |
| OpenAI / Ollama embeddings | `net/http`, no SDK |

---

## Configuration

All config is environment variables. `.env.example` lists them.

| Variable | Default | Purpose |
|---|---|---|
| `QUERYLENS_META_DSN` | required | Postgres DSN for the `querylens` schema (read/write) |
| `QUERYLENS_DATA_DSN` | required | Postgres DSN for the target data (read-only role) |
| `QUERYLENS_ALLOWED_TABLES` | `public.*` | Comma-separated allowlist, `schema.table` or `schema.*` |
| `QUERYLENS_MAX_ROWS` | `200` | Hard cap on rows returned |
| `QUERYLENS_MAX_COST` | `100000` | Reject queries whose `EXPLAIN` total cost exceeds this |
| `QUERYLENS_STATEMENT_TIMEOUT` | `5s` | Per-query timeout |
| `QUERYLENS_MIN_SCORE` | `0.25` | Minimum similarity for retrieval results |
| `QUERYLENS_EMBED_PROVIDER` | `openai` | `openai` or `ollama` |
| `QUERYLENS_EMBED_MODEL` | `text-embedding-3-small` | Embedding model name |
| `QUERYLENS_EMBED_DIM` | `1536` | Must match the model (768 for `nomic-embed-text`) |
| `OPENAI_API_KEY` | | Needed when provider is `openai` |
| `OLLAMA_HOST` | `http://localhost:11434` | Needed when provider is `ollama` |
| `ANTHROPIC_API_KEY` | | Needed for `generate_sql` |
| `QUERYLENS_LLM_MODEL` | `claude-sonnet-5` | Model used for SQL generation |
| `QUERYLENS_DOCS_DIR` | `./docs` | Documents to ingest |
| `QUERYLENS_TRANSPORT` | `stdio` | `stdio` or `http` |
| `QUERYLENS_HTTP_ADDR` | `:8080` | Listen address for `http` transport |

`QUERYLENS_EMBED_DIM` is fixed at migration time because a `vector(n)` column has a fixed size. Changing the embedding model means re-running migrations and re-indexing.

---

## Quickstart

Requirements: Go 1.24+, Docker, a C toolchain (for `pg_query_go`), an Anthropic API key, and either an OpenAI key or Ollama.

```bash
git clone https://github.com/<you>/querylens.git
cd querylens
cp .env.example .env            # fill in API keys

make up                         # postgres + pgvector, seeded sample data, read-only role
make migrate                    # create the querylens schema
make index                      # embed schema + ingest ./docs
make run                        # MCP server on stdio
```

Fully local, no OpenAI:

```bash
make up-ollama                  # also starts ollama and pulls nomic-embed-text
QUERYLENS_EMBED_PROVIDER=ollama QUERYLENS_EMBED_MODEL=nomic-embed-text QUERYLENS_EMBED_DIM=768 make migrate index run
```

Indexer commands:

```bash
querylens-index schema          # (re)embed tables and columns
querylens-index docs ./docs     # ingest documents
querylens-index all             # both
querylens-index stats           # counts, stale entries, embedding model in use
```

---

## Connecting an MCP client

Claude Code:

```bash
claude mcp add querylens -- /path/to/bin/querylens
```

Claude Desktop (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "querylens": {
      "command": "/path/to/bin/querylens",
      "env": {
        "QUERYLENS_META_DSN": "postgres://querylens:querylens@localhost:5432/querylens",
        "QUERYLENS_DATA_DSN": "postgres://querylens_ro:querylens_ro@localhost:5432/querylens",
        "ANTHROPIC_API_KEY": "sk-ant-...",
        "OPENAI_API_KEY": "sk-..."
      }
    }
  }
}
```

Then ask: *"Which merchants had the highest payment failure rate last week, and what were the top failure codes?"*

---

## Sample dataset

`deploy/seed` creates a synthetic UPI payments dataset so the project is useful out of the box:

| Table | Rows (approx) | Notes |
|---|---|---|
| `users` | 5,000 | VPA, KYC tier, signup date |
| `merchants` | 300 | Category (MCC), city |
| `transactions` | 200,000 | P2P and P2M, amount in paise, status, failure code, timestamps |
| `failure_codes` | 40 | NPCI-style response codes with descriptions |
| `mandates` | 8,000 | UPI AutoPay mandates: frequency, max amount, status |
| `mandate_executions` | 40,000 | Execution attempts, retries, outcome |
| `refunds` | 6,000 | Linked to transactions |

All tables carry `COMMENT ON` descriptions, which feed straight into retrieval. Amounts are stored in paise (`bigint`) to avoid floating-point money. `docs/` contains a data dictionary and a few runbook-style notes for RAG.

---

## Testing

```bash
make test                # unit tests
make test-integration    # spins up pgvector via testcontainers
```

Coverage that matters most:

- **sqlguard**: a table-driven suite of hostile inputs: multi-statement, data-modifying CTEs, `pg_sleep`, `COPY`, comment tricks, casing and quoting tricks, schema-qualified bypasses, functions in `FROM`, `LIMIT` clamping
- **chunk**: boundary behaviour, overlap, heading splits, empty and huge inputs
- **retrieve**: deterministic fake embedder, FK expansion, column-to-table roll-up
- **execute**: integration test proving the read-only role cannot write even if `sqlguard` is bypassed
- **generate**: golden tests over a fixed question set with a stubbed LLM, plus an opt-in eval against the real API

---

## Roadmap

- [ ] Reranking step (cross-encoder or LLM rerank) on top-k retrieval
- [ ] Hybrid search: pgvector + Postgres full-text (`tsvector`) with reciprocal rank fusion
- [ ] Query cache keyed on normalised SQL
- [ ] Learned examples: store accepted question→SQL pairs and use them as few-shot context
- [ ] Row-level redaction for columns tagged as PII
- [ ] ClickHouse and Trino as additional data sources
- [ ] Eval harness with an accuracy score over a labelled question set
- [ ] OpenTelemetry traces and Prometheus metrics

---

## License

MIT
