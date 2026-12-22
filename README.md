# querylens

Ask your database questions in plain English, safely.

querylens is an [MCP](https://modelcontextprotocol.io) server, written in Go, that gives an LLM (Claude Desktop, Claude Code, any MCP client) structured, read-only access to a PostgreSQL database. It combines three things:

- **Semantic schema search**: table and column descriptions are embedded into pgvector, so the model finds the right tables by meaning instead of by guessing names.
- **RAG over documents**: runbooks, data dictionaries and notes are chunked, embedded and retrievable as context.
- **Text-to-SQL with a safety layer**: natural language becomes SQL, but nothing executes until it passes a real Postgres parser, a table allowlist, a cost check and a read-only role.

The interesting engineering is in the last part. Generating SQL is easy. Running model-written SQL against real data without regretting it is not.

The HTTP transport also serves a small web playground: ask a question and see the tables retrieval picked, the SQL, the safety verdict and the rows. A row of attack examples shows the guard blocking them.

![querylens playground](docs/playground.png)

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
- [Deploy your own](#deploy-your-own)
- [Sample dataset](#sample-dataset)
- [Testing](#testing)
- [Troubleshooting](#troubleshooting)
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

- MCP server over **stdio** (local clients) and **streamable HTTP** (remote clients), with bearer keys, rate limits and a daily LLM budget for public hosting
- Web playground showing retrieval, generated SQL, the safety verdict and rows, with attack examples
- Schema introspection from `information_schema` and `pg_catalog`, including comments, foreign keys and sample values
- Embeddings via **OpenAI** (`text-embedding-3-small`) or **Ollama** (fully local, e.g. `nomic-embed-text`)
- Vector storage and HNSW search via **pgvector**
- Document ingestion with token-aware chunking and overlap (Markdown, plain text)
- SQL generation with schema-grounded prompts via any **OpenAI-compatible** API (local Ollama by default, free; or Gemini, Groq, OpenRouter) or **Claude**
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
        LLM[LLM: Ollama / OpenAI-compatible<br/>or Claude]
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
│    ├────► generator ──► LLM (Ollama / OpenAI-compat / Claude)        │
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
    participant L as LLM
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
    Q->>D: EXPLAIN (plan + cost, nothing executes)
    Note over Q,L: guard, planner or cost failure is fed back to the LLM for a retry
    Q-->>U: SQL, tables used, estimated cost, warnings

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
| `generate_sql` | `question`, optional `tables[]` | SQL, tables referenced, explanation, `valid`, estimated cost, warnings or rejection | One or two LLM calls, `EXPLAIN` only |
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
    column_name   text        NOT NULL DEFAULT '',  -- '' for kind = 'table', so the unique key works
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

-- Pins the embedding model and dimension the index was built with.
CREATE TABLE querylens.meta (key text PRIMARY KEY, value text NOT NULL);
```

Migrations are embedded in the binary and applied on every start (idempotent, under an advisory lock). If `QUERYLENS_EMBED_MODEL` or `QUERYLENS_EMBED_DIM` differ from what `querylens.meta` recorded, startup fails rather than mixing vectors from different models.

What gets embedded for a table is not just its name. The indexer builds a description like:

```
Table public.transactions: UPI payment transactions, one row per payment attempt. P2P pays another user, P2M pays a merchant.
Columns: id (uuid, PK), payer_id (bigint, FK users.id), merchant_id (bigint, FK merchants.id),
amount_paise (bigint), status (text: FAILED | PENDING | SUCCESS), failure_code (text, FK failure_codes.code), ...
Related: users, merchants, failure_codes.
```

Table and column comments (`COMMENT ON ...`) are included when present. Better comments give better retrieval, which is the cheapest quality lever you have.

Each column is also embedded on its own, with its comment and its table's comment. Sample values come from `pg_stats` for low-cardinality columns, so introspection never scans data.

`content_hash` (which includes the embedding model) makes re-indexing incremental: unchanged descriptions are not re-embedded, and entries for dropped or newly disallowed tables are deleted.

---

## The SQL safety model

Every SQL string from `generate_sql`, `validate_sql`, `explain_query` and `run_query` passes through the guard (`adapters/outbound/pgquery`) in this order. Any failure rejects the query with a structured reason.

| # | Check | How |
|---|---|---|
| 1 | Parses as Postgres | `pg_query_go` (libpg_query, the real Postgres parser) |
| 2 | Exactly one statement | Reject `SELECT 1; DROP TABLE x` |
| 3 | Statement is `SELECT` | Walk the AST; reject DML, DDL, `COPY`, `SET`, `CALL`, `DO`, transaction control |
| 4 | No data-modifying CTEs | Reject `WITH x AS (DELETE ... RETURNING *) SELECT ...` |
| 5 | No locking clauses | Reject `FOR UPDATE` / `FOR SHARE` |
| 6 | Tables in allowlist | Every `RangeVar` must match `QUERYLENS_ALLOWED_TABLES` (supports `schema.*`). CTE names are scoped like Postgres scopes them, so a CTE cannot be used to smuggle in a real table of the same name. Unqualified `pg_*` names resolve to `pg_catalog`, because Postgres searches it first. Cross-database names are rejected. |
| 7 | No blocked functions | Deny `pg_sleep`, `pg_read_file`, `dblink*`, `lo_*`, `pg_terminate_backend`, `set_config`, `*_to_xml` (runs arbitrary SQL), sequence functions, etc. |
| 8 | Bounded result | Add `LIMIT max_rows` if absent; replace a larger, non-constant, `ALL` or `WITH TIES` limit |
| 9 | Cost gate | `EXPLAIN (FORMAT JSON)` on the rewritten SQL; reject if `Total Cost > QUERYLENS_MAX_COST` |

Errors Postgres raises while planning (unknown column or table, type mismatch: SQLSTATE classes 42 and 22) are returned as an `invalid_query` rejection rather than an internal error, so the caller can correct the SQL.

`generate_sql` runs the guard, the plan and the cost gate on every attempt, without executing. If any of them fails, the exact reason (for example `column r.merchant_id does not exist`) goes back to the model for one retry. `valid: true` therefore means the SQL is safe, refers only to real columns, and is within the cost budget. `run_query` still repeats every check, since its input is untrusted.

The cost gate sees the query after the LIMIT rewrite, so a large join Postgres can stop after `max_rows` rows passes, while an aggregate that must read everything does not. That is the intended behaviour: it estimates the work that will actually run.

Then execution:

- Runs on `QUERYLENS_DATA_DSN`, a role with only `SELECT` grants
- Inside `BEGIN READ ONLY` with `SET LOCAL statement_timeout`, `idle_in_transaction_session_timeout` and an explicit `search_path`
- Sent over the extended protocol, which refuses multi-statement strings: a third check against stacking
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
5. **Upsert** into `schema_embeddings` and `doc_chunks`, and delete entries for tables and documents that no longer exist.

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
│   │   │   ├── web/               # playground page (go:embed) and its JSON API
│   │   │   ├── httpguard/         # bearer keys, rate limits, daily generate cap, body limits
│   │   │   └── cli/               # indexer commands, docs directory reader
│   │   └── outbound/
│   │       ├── postgres/          # pools, migrations, introspector, pgvector indexes, executor, planner, audit
│   │       ├── pgquery/           # QueryGuard on pg_query_go (the real Postgres parser)
│   │       ├── openaicompat/      # SQLGenerator on any OpenAI-compatible chat API (Ollama, Gemini, Groq, ...)
│   │       ├── anthropic/         # SQLGenerator on Claude structured outputs
│   │       ├── sqlprompt/         # prompt and tolerant output decoder shared by both generators
│   │       ├── openai/            # Embedder
│   │       ├── ollama/            # Embedder, fully local
│   │       ├── fakeembed/         # deterministic offline Embedder for tests and keyless runs
│   │       └── chunker/           # Markdown-aware token chunker
│   ├── app/                       # composition root shared by both commands
│   └── config/                    # env config + validation
├── deploy/
│   ├── docker-compose.yml         # postgres + pgvector, optional ollama profile
│   └── seed/                      # synthetic UPI payments dataset + read-only role (embedded for `querylens-index seed`)
├── Dockerfile                     # cgo build, distroless runtime, non-root
├── render.yaml                    # Render blueprint for the hosted demo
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
| OpenAI / Ollama embeddings, OpenAI-compatible chat | `net/http`, no SDK |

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
| `QUERYLENS_AUDIT_RETENTION` | `168h` | How long the HTTP server keeps `query_audit` rows; it prunes hourly. Stored SQL and questions are cut to 2000 characters. `0` keeps rows forever |
| `QUERYLENS_AUDIT_MAX_ROWS` | `20000` | The prune also keeps only this many of the newest audit rows. `0` means no cap. Playground rejections are not audited at all; MCP ones are |
| `QUERYLENS_MIN_SCORE` | `0.25` | Minimum similarity for retrieval results |
| `QUERYLENS_EMBED_PROVIDER` | `openai` | `openai`, `ollama`, or `fake` (deterministic, offline; for tests and trying things out) |
| `QUERYLENS_EMBED_MODEL` | `text-embedding-3-small` | Embedding model name |
| `QUERYLENS_EMBED_DIM` | `1536` | Must match the model (768 for `nomic-embed-text`) |
| `QUERYLENS_EMBED_BASE_URL` | `https://api.openai.com/v1` | Any OpenAI-compatible embeddings API when provider is `openai` (Gemini: `https://generativelanguage.googleapis.com/v1beta/openai`) |
| `QUERYLENS_EMBED_API_KEY` | `$OPENAI_API_KEY` | Key for that API; falls back to `OPENAI_API_KEY` |
| `OPENAI_API_KEY` | | Needed when provider is `openai` and `QUERYLENS_EMBED_API_KEY` is empty |
| `OLLAMA_HOST` | `http://localhost:11434` | Needed when provider is `ollama` |
| `QUERYLENS_RO_PASSWORD` | | `querylens-index seed` only: password for the read-only role it creates (16+ characters) |
| `QUERYLENS_LLM_PROVIDER` | `openai-compat` | SQL generator for `generate_sql`: `openai-compat`, `anthropic`, or `none` |
| `QUERYLENS_LLM_BASE_URL` | `http://localhost:11434/v1` | Base URL of the OpenAI-compatible API (Ollama by default; see below for others) |
| `QUERYLENS_LLM_API_KEY` | | Key for the OpenAI-compatible API; leave empty for local Ollama |
| `QUERYLENS_LLM_MODEL` | `qwen2.5-coder:7b` (`claude-sonnet-5` for `anthropic`) | Model used for SQL generation |
| `ANTHROPIC_API_KEY` | | Needed when `QUERYLENS_LLM_PROVIDER=anthropic` |
| `QUERYLENS_DOCS_DIR` | `./docs` | Documents to ingest |
| `QUERYLENS_TRANSPORT` | `stdio` | `stdio` or `http` |
| `QUERYLENS_HTTP_ADDR` | `127.0.0.1:8080` | Listen address for `http` transport. The MCP endpoint is `/mcp`, with an open `/healthz`. A non-loopback address is refused unless `QUERYLENS_API_KEYS` is set |
| `QUERYLENS_API_KEYS` | | Comma-separated bearer keys (20+ characters each) for the HTTP transport. Clients send `Authorization: Bearer <key>` |
| `QUERYLENS_TRUST_PROXY` | `false` | Believe forwarding headers when working out the client IP for rate limiting. Enable only behind a proxy you control (e.g. Render) |
| `QUERYLENS_CLIENT_IP_HEADER` | | With `QUERYLENS_TRUST_PROXY`, read the client IP from this header, which the edge must set and overwrite (`CF-Connecting-IP` on Render). If it is missing or not an IP, the socket address is used |
| `QUERYLENS_TRUSTED_HOPS` | `1` | With `QUERYLENS_TRUST_PROXY` and no client IP header: how many proxies append to `X-Forwarded-For`; the client is that many entries from the right |
| `QUERYLENS_RATE_LIMIT_PER_MIN` | `30` | Requests per minute per API key and per client IP, when keys are set |
| `QUERYLENS_RATE_LIMIT_BURST` | `10` | Burst allowance for the same limits |
| `QUERYLENS_PLAYGROUND` | `false` | Serve the public web playground at `/` on the HTTP transport. Off by default because its API at `/api/` is anonymous (always rate limited per client IP); turn it on only for a public demo |
| `QUERYLENS_GENERATE_DAILY_CAP` | `200` | `generate_sql` calls per UTC day on the HTTP transport, to protect a free LLM quota. Best effort: it is kept in process memory, so it resets on restart or a free-tier wake, and one call can make several LLM requests when generation retries. `0` means unlimited |

`QUERYLENS_EMBED_DIM` is fixed at migration time because a `vector(n)` column has a fixed size. Changing the embedding model means `DROP SCHEMA querylens CASCADE` and re-indexing; querylens refuses to start with a mismatched model or dimension.

`openai-compat` talks to any OpenAI-style `/chat/completions` endpoint, so free options work without code changes:

| Provider | `QUERYLENS_LLM_BASE_URL` | Key | Example model |
|---|---|---|---|
| Ollama (local, default) | `http://localhost:11434/v1` | none | `qwen2.5-coder:7b` |
| Google Gemini | `https://generativelanguage.googleapis.com/v1beta/openai` | AI Studio key | `gemini-2.0-flash` |
| Groq | `https://api.groq.com/openai/v1` | Groq key | `llama-3.3-70b-versatile` |
| OpenRouter | `https://openrouter.ai/api/v1` | OpenRouter key | any `:free` model |

The generator asks for strict JSON (`response_format: json_schema`), falls back to `json_object` if the server rejects that, and tolerates answers wrapped in code fences or prose. Output it still cannot parse is fed back to the model for another attempt, the same way a guard rejection is. Free-tier limits and model names change; check the provider before relying on one.

With `QUERYLENS_LLM_PROVIDER=none`, or `anthropic` without `ANTHROPIC_API_KEY`, the server still starts; `generate_sql` returns a "not configured" error and the other six tools work. An MCP client such as Claude Code can then write SQL itself from `search_tables` and `get_schema`, and `run_query` still applies every check.

---

## Quickstart

Requirements: Go 1.25+, Docker and a C toolchain (for `pg_query_go`). No API key is needed: embeddings and SQL generation can both run on Ollama in Docker. OpenAI, Claude, Gemini and others are optional. The compose Postgres listens on port 5433 so it does not clash with a local Postgres on 5432 (`QUERYLENS_PG_PORT` to change it).

```bash
git clone https://github.com/<you>/querylens.git
cd querylens
cp .env.example .env            # fill in API keys

make up                         # postgres + pgvector, seeded sample data, read-only role
make migrate                    # create the querylens schema (the server also does this on start)
make index                      # embed schema + sync ./docs
make run                        # MCP server on stdio
QUERYLENS_PLAYGROUND=true make run-http   # streamable HTTP at /mcp, playground at http://127.0.0.1:8080
```

Fully free and local, no API keys (Ollama for both embeddings and SQL generation):

```bash
make up-ollama                  # postgres + ollama, pulls nomic-embed-text
make pull-llm                   # pulls qwen2.5-coder:7b (~4.7 GB) for generate_sql
# in .env:
#   QUERYLENS_EMBED_PROVIDER=ollama  QUERYLENS_EMBED_MODEL=nomic-embed-text  QUERYLENS_EMBED_DIM=768
#   QUERYLENS_LLM_PROVIDER=openai-compat  QUERYLENS_LLM_BASE_URL=http://localhost:11434/v1  QUERYLENS_LLM_MODEL=qwen2.5-coder:7b
make migrate index run
```

A 7B model on CPU takes tens of seconds per question and gets hard joins or date logic wrong more often than a hosted model; the guard still blocks anything unsafe. For better SQL at no cost, point `QUERYLENS_LLM_BASE_URL` at a free hosted tier (see [Configuration](#configuration)).

No keys at all, to try the tools:

```bash
QUERYLENS_EMBED_PROVIDER=fake QUERYLENS_EMBED_MODEL=fake-hash QUERYLENS_EMBED_DIM=512 make index run
```

Indexer commands:

```bash
querylens-index schema          # (re)embed tables and columns
querylens-index docs ./docs     # sync documents; files removed from the directory are removed from the index
querylens-index all             # both
querylens-index stats           # counts and the embedding model in use
querylens-index seed            # load the sample dataset and read-only role into an empty database
```

`seed` refuses to run when the sample tables already exist. `--force` drops `users`, `merchants`, `transactions`, `refunds`, `failure_codes`, `mandates` and `mandate_executions` in `public` with `CASCADE` before reloading, so never point it at a database that holds real tables with those names. The drop is not part of the load: if the load then fails, the database is left empty or partial and the next run needs `--force` again. `--role` must be a dedicated role; the connecting user and roles with superuser, CREATEROLE, CREATEDB or BYPASSRLS are refused.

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
        "QUERYLENS_META_DSN": "postgres://querylens:querylens@localhost:5433/querylens?sslmode=disable",
        "QUERYLENS_DATA_DSN": "postgres://querylens_ro:querylens_ro@localhost:5433/querylens?sslmode=disable",
        "QUERYLENS_EMBED_PROVIDER": "ollama",
        "QUERYLENS_EMBED_MODEL": "nomic-embed-text",
        "QUERYLENS_EMBED_DIM": "768",
        "QUERYLENS_LLM_PROVIDER": "openai-compat",
        "QUERYLENS_LLM_BASE_URL": "http://localhost:11434/v1",
        "QUERYLENS_LLM_MODEL": "qwen2.5-coder:7b"
      }
    }
  }
}
```

This is the free local setup. For Claude instead, set `QUERYLENS_LLM_PROVIDER=anthropic` and `ANTHROPIC_API_KEY`; for a hosted OpenAI-compatible provider, set its base URL, `QUERYLENS_LLM_API_KEY` and model.

Then ask: *"Which merchants had the highest payment failure rate last week, and what were the top failure codes?"*

---

## Deploy your own

A public demo fits on free tiers: **Neon** for Postgres with pgvector, **Render** for the Go service from this repo's Dockerfile, and **Gemini** for both embeddings and SQL generation through its OpenAI-compatible endpoint. Free-tier limits change often, so check the current limits for each before relying on them. Expect cold starts: Render's free web services sleep when idle, and Neon's free compute suspends.

### 1. Gemini key

Create an API key in Google AI Studio with a personal account. One key covers both settings below. On the free tier Google may use prompts to improve its models; querylens sends the question and the schema of the synthetic dataset, so do not point a free-tier deployment at real data.

Pick the models from those your key can list:

```bash
curl -s -H "Authorization: Bearer $GEMINI_KEY" https://generativelanguage.googleapis.com/v1beta/openai/models
```

Use an embedding model that supports reduced output dimensions (querylens sends `dimensions: 768`, and pgvector's HNSW index takes at most 2,000) and the current Flash chat model for SQL. If the embedding endpoint ignores the requested size, startup fails with a clear dimension mismatch instead of storing bad vectors.

### 2. Neon database

1. Create a Neon project. Use the **direct** connection string (host without `-pooler`) everywhere below.
2. Load the sample dataset and create the read-only role. `seed` refuses to touch a database that already has the sample tables unless you pass `--force`. The password goes into a connection URL, so it must be URL-safe: hex is, base64 is not (`/` and `+` break the DSN):

```bash
export QUERYLENS_RO_PASSWORD="$(openssl rand -hex 24)"   # keep it, you need it for the data DSN
go run ./cmd/querylens-index seed --dsn "postgresql://<owner>:<password>@<host>/<db>?sslmode=require"
```

The same works from the Docker image (`docker build -t querylens .`; behind a TLS-intercepting proxy add `--secret id=extra_ca,src=<ca-bundle.pem>`):

```bash
docker run --rm -e QUERYLENS_RO_PASSWORD --entrypoint /app/querylens-index querylens seed --dsn "postgresql://..."
```

3. Build the indexes once, from your machine, with the hosted settings:

```bash
export QUERYLENS_META_DSN="postgresql://<owner>:<password>@<host>/<db>?sslmode=require"
export QUERYLENS_DATA_DSN="postgresql://querylens_ro:${QUERYLENS_RO_PASSWORD}@<host>/<db>?sslmode=require"   # trufflehog:ignore (placeholder)
export QUERYLENS_EMBED_PROVIDER=openai
export QUERYLENS_EMBED_BASE_URL=https://generativelanguage.googleapis.com/v1beta/openai
export QUERYLENS_EMBED_MODEL=<embedding model>  QUERYLENS_EMBED_DIM=768  QUERYLENS_EMBED_API_KEY=$GEMINI_KEY
export QUERYLENS_LLM_PROVIDER=none
go run ./cmd/querylens-index all
```

### 3. Render service

1. In Render, create a **Blueprint** from your fork; it reads `render.yaml`.
2. Fill in the prompted values:

| Variable | Value |
|---|---|
| `QUERYLENS_META_DSN` | owner DSN from step 2 |
| `QUERYLENS_DATA_DSN` | `querylens_ro` DSN from step 2 |
| `QUERYLENS_API_KEYS` | one or more keys for MCP clients, e.g. `openssl rand -hex 24` each |
| `QUERYLENS_EMBED_MODEL` / `QUERYLENS_LLM_MODEL` | the models picked in step 1 |
| `QUERYLENS_EMBED_API_KEY` / `QUERYLENS_LLM_API_KEY` | your Gemini key |

3. Deploy. `GET /healthz` returns `ok` when the service is up; the playground is at the service URL.

The blueprint already sets HTTP transport on `0.0.0.0:8080`, turns the playground on, takes the client IP for rate limits from `CF-Connecting-IP` (Render sits behind Cloudflare, so the right-most `X-Forwarded-For` entry is a shared proxy address, not the visitor), and caps `generate_sql` at 200 calls a day. That cap is a guard, not a guarantee of staying within a free quota: it lives in process memory, so it resets whenever the service restarts or wakes from sleep, and one call can make more than one LLM request when generation retries. Check your provider's current limits. The service refuses to start on a public address without `QUERYLENS_API_KEYS`.

### 4. Connect Claude Code to the hosted server

```bash
claude mcp add --transport http querylens https://<your-service>.onrender.com/mcp \
  --header "Authorization: Bearer <one of QUERYLENS_API_KEYS>"
```

Anyone can use the playground without a key; MCP access needs one. Rotate a key by changing `QUERYLENS_API_KEYS` and redeploying.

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
| `mandate_executions` | 36,000 | Debit attempts with retry chains (up to 4 per cycle): ~78% succeed first try, ~94% eventually, ~1.5% UM2 late-notification breaches |
| `refunds` | 6,000 | Linked to transactions |

All tables carry `COMMENT ON` descriptions, which feed straight into retrieval. Amounts are stored in paise (`bigint`) to avoid floating-point money. Generation is deterministic (`setseed`, md5-derived ids) with timestamps relative to seeding time, and merchants whose id is divisible by 17 fail about a quarter of their payments, so failure-rate questions have a clear answer. `docs/` contains a data dictionary and two runbooks for RAG.

---

## Testing

```bash
make test                # unit tests, no database or network needed
make up && make test-integration   # integration tests against the compose database
```

Integration tests need `QUERYLENS_META_DSN` (superuser, compose default) and `QUERYLENS_DATA_DSN` (`querylens_ro`) from `.env`. They create their own databases (`querylens_it`, `querylens_e2e`) and never touch the main `querylens` schema.

Coverage that matters most:

- **guard** (`pgquery`): 139 table-driven cases: stacking, data-modifying CTEs, every statement type, locking, CTE scoping bypasses, catalog access, quoting and casing tricks, subqueries in every clause, blocked functions anywhere in the tree, LIMIT rewrites that must re-validate and be idempotent
- **services**: handwritten fakes for every port; incremental indexing and pruning, FK expansion and column roll-up, rejected SQL never reaching the planner or executor, cost gate, row clamping, audit statuses, generation feedback loop
- **architecture**: `internal/core` may import only the stdlib and core packages
- **postgres** (integration): the read-only role cannot write even when the guard is bypassed, row cap, statement timeout, introspection hides ungranted tables, index round trips, migration refuses a dimension change
- **end to end** (integration): real wiring over an in-memory MCP session against the seeded data with the offline embedder
- **generator**: prompt rendering and an httptest fake of the Messages API; there is no live-API eval yet (see roadmap)

---

## Troubleshooting

**`ollama pull` fails with `x509: certificate signed by unknown authority`.** A TLS-intercepting proxy (Zscaler, Netskope and similar corporate setups) re-signs HTTPS with its own CA. Your Mac trusts that CA; the Ollama container does not. Copy the host's trusted CAs into the container and restart it (macOS):

```bash
security find-certificate -a -p /System/Library/Keychains/SystemRootCertificates.keychain >  /tmp/ca.pem
security find-certificate -a -p /Library/Keychains/System.keychain                     >> /tmp/ca.pem
C=$(docker compose -f deploy/docker-compose.yml ps -q ollama)
docker cp /tmp/ca.pem "$C":/etc/ssl/certs/ca-certificates.crt
docker restart "$C"
```

Then re-run `make up-ollama` / `make pull-llm`. The fix lives in the container's filesystem, so it survives restarts but not `docker compose down`; repeat it after recreating the container.

**`generate_sql` is slow or times out with Ollama.** The first call loads the model into memory; a 7B model on CPU can take a minute or more. The generator waits up to 3 minutes per call. A smaller model (`qwen2.5-coder:3b`) is faster and less accurate.

---

## Roadmap

- [ ] Reranking step (cross-encoder or LLM rerank) on top-k retrieval
- [ ] Hybrid search: pgvector + Postgres full-text (`tsvector`) with reciprocal rank fusion
- [ ] Query cache keyed on normalised SQL
- [ ] Learned examples: store accepted question→SQL pairs and use them as few-shot context
- [ ] Row-level redaction for columns tagged as PII
- [ ] ClickHouse and Trino as additional data sources
- [ ] Eval harness with an accuracy score over a labelled question set, run against the live API
- [x] Authentication and rate limits for the streamable HTTP transport
- [ ] OpenTelemetry traces and Prometheus metrics

---

## License

MIT
