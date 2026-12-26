# AGENTS.md
See [START.md](START.md) for runtime agent responsibilities and [TODO.md](TODO.md) for release gates.

## Commands

The Makefile provides `run`, `compose`, `test`, `race`, `vet`, `build`, and
`check` targets. It scopes Go checks to `./cmd/...` and `./internal/...`
so a local Python `venv/` is not discovered as a Go package.

```bash
# Build
make build                       # writes .local/bin/api

# Vendor deps (NOT committed — gitignored; run after adding imports)
go mod tidy && go mod vendor

# Copy .env.example to .env once and fill in hosted credentials.
set -a
. ./.env
set +a

# Dev: start the host API and ingest any configured source directories
make run                         # invokes ./scripts/local.sh

# Run standalone (internal/bootstrap/configuration/config.yaml, .env sourced)
go run ./cmd/api

# Tests
go test -short -count=1 ./cmd/... ./internal/... # unit tests only
go test -count=1 ./cmd/... ./internal/...       # all Go tests
go test -run TestMatchPattern ./internal/core/documents/indexing/   # focused pkg test
make benchmark ARGS="--host http://127.0.0.1:8100 --query 'Explain the indexed document'" # Locust API load evidence

# Quick ops (server must be on :8100)
curl -X POST localhost:8100/api/v1/documents
curl -X POST localhost:8100/api/v1/turns -H 'content-type: application/json' -d '{"query":"What are the main ideas in the uploaded document?","generate":false}'
curl -X POST localhost:8100/api/v1/documents/reset                    # safely reset the Document collection

# Use isolated staging collections indexed with eval/samples.
make eval ARGS="--validate"                       # offline evidence checks
make eval ARGS="--host http://127.0.0.1:8200"    # retrieval only
make eval-ragas ARGS="--host http://127.0.0.1:8200"  # optional answer judge
```

## Architecture

`cmd/api` is the backend entrypoint. `internal/bootstrap` loads configuration
and wires the process. `internal/edge/http` maps the versioned JSON/SSE API with
`net/http`. Python `eval/` evaluates the public API with optional Ragas scoring; `benchmark/`
uses Locust for performance.

```
GET  /api/v1/documents → active file/version inventory and last import this process
POST /api/v1/documents → edge → Documents (intake → chunk → enrich → embed → versioned replace)
POST /api/v1/turns → edge → Conversation (session/edit → Retrieval → supervised generation)
GET  /api/v1/turns/{id}/events → SSE replay, including Last-Event-ID
POST /api/v1/turns/{id}/cancel → cancel generation and persist a partial answer
GET  /api/v1/health → liveness; GET /api/v1/ready → dependency readiness
```

- `internal/core/documents/` owns intake, chunking, optional enrichment,
  embeddings, versioned replacement, source mirroring, and reset.
- `internal/core/retrieval/` owns hybrid search, fusion, reranking, and cache.
- `internal/core/conversation/` owns sessions, edits, generation, event replay,
  cancellation, and history.
- `internal/core/observability/` owns provider-neutral operation correlation and
  bounded metrics. `internal/bootstrap/server` maps those metrics to HTTP.
- `internal/providers/` implements OpenAI-compatible chat, Workers AI, LlamaParse, and Qdrant.
- `internal/bootstrap/gates/` owns process-local operation gates for indexing
  and destructive operations plus bounded background jobs.
- Root `eval/` owns reviewed fixtures, retrieval and routing checks, capture, optional Ragas scoring and shared reports. It uses the public API.

The React dashboard lives in `web/dashboard`. Compose and local startup both
use `cmd/api` and the same hosted inference configuration.

## Key rules

- Core use cases must not import `internal/edge/http/`, `internal/providers/`,
  `internal/bootstrap/server/`, or frontend code.
- Retry logic lives in Documents indexing, never in an Embedder or Store.
- Chunk IDs = UUIDv5 over `filePath:sourceSHA:lineStart:chunkIndex` — versioned deterministic replacement; old versions are deactivated and cleaned after the new version is active
- Config lives in `internal/bootstrap/configuration/config.yaml`. Each hosted
  role declares `addr`, `api_key_env`, its own request timeout, and a model where
  applicable. [`.env.example`](.env.example) lists the required credentials.
  See the [setup guide](README.md#run-it-linux-or-macos) for the full startup flow.
- `documents.paths` sets source directories. `DOCUMENTS_PATHS` is a comma-separated
  override. Physical document and cache collection names are scoped to the
  embedding contract to prevent vector mixing. Chat history has its own collection.
- Hosted multi-user Go deployments set `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`,
  `GOOGLE_REDIRECT_URI` and `SESSION_SECRET`. The verified Google subject selects private
  document, cache, history, and live chat state. Private workspaces use uploads.
- Embedder task prefixes (`embedder.query_prefix`/`document_prefix`) apply at call sites, not in the embedder; changing either requires a reindex
- The enrichment flag (`enrichment.contextual.enabled`) affects ingest only; enabling after a prior ingest requires a reindex
- Retrieval fusion is opt-in under `search.fusion`; it uses weighted rank-RRF plus optional exact/header boosts and must be compared against the default Qdrant RRF path on current reference questions before enabling.

## Addresses: local vs Podman Compose

The local launcher runs the API on the host using exported settings and
prints the dashboard command. Compose runs only the API
container. Both use the hosted inference providers and connect to Qdrant
via `QDRANT_URL` and `QDRANT_API_KEY`. Run one API replica while active
streams and mutation gates are process-local.

The API exposes bounded process-local operation metrics at `/debug/metrics`.
Request/trace IDs and domain child operation IDs are included in structured
logs; this endpoint is diagnostic telemetry, not a distributed metrics store.

## Features gated by config

| Feature | Config key | Requires |
|---------|-----------|----------|
| Answer generation | `generator.enabled` (on by default) | Groq chat; dashboard or `POST /api/v1/turns` with `generate=true` |
| Semantic cache | `semantic_cache.enabled` (on by default) | None (reuses Qdrant) |
| Reranker | `reranker.enabled` or `RERANKER_ENABLED=true` (off by default) | Cloudflare Workers AI |
| Query rewriting | `rewriter.enabled` (on by default) | Groq chat; follow-up turns only (+1 LLM call); chat history enabled |
| Contextual retrieval | `enrichment.contextual.enabled` or `CONTEXTUAL_ENABLED=true` (off by default) | Groq chat; reindex after enabling |
| PDF document intake | `pdf.enabled` or `PDF_ENABLED=true` (off by default) | LlamaParse Agentic and `LLAMA_CLOUD_API_KEY`; files are converted before indexing |

The `gates` section sets process-local generation and destructive operation limits.
Go enforces one indexing writer across workspaces. Only `gates.indexing.queue_timeout`
is configurable for indexing. Production usage limits and storage live under `ai_budget`.
