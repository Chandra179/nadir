# nadir

Semantic document search engine. Ingests text files, chunks and embeds them through hosted inference, stores in Qdrant, serves hybrid semantic+keyword search over HTTP, with optional cross-encoder reranking and LLM answer generation.

## Run it (Linux or macOS)

Install the Go toolchain specified in [go.mod](go.mod), Bash, curl, and Python 3
for the API launcher. Install Node.js 24 for the dashboard. The API runs on
your machine and connects to hosted Qdrant and hosted inference services. For a
container deployment, see the [Compose guide](deploy/compose/README.md), including the [production dashboard and API](deploy/compose/README.md#debian-13-production-deployment).

Run `cp .env.example .env` once, then edit the ignored `.env` file. `make run`
and `./scripts/local.sh` load it automatically. Set
`QDRANT_URL` to the hosted HTTPS cluster URL
and `QDRANT_API_KEY` to its Database API key. Nadir uses TLS gRPC on port
6334 by default. The key needs permission to create and manage Nadir’s
collections and read and write their data. Set `GROQ_API_KEY`, `CLOUDFLARE_ACCOUNT_ID`, and
`CLOUDFLARE_API_TOKEN` for inference. Give the Cloudflare token account-scoped Workers AI
read and write access. For PDF intake, set `PDF_ENABLED=true` and
`LLAMA_CLOUD_API_KEY`. Keep the Groq and Cloudflare accounts on their free
plans. In LlamaParse select **Pause jobs** when credits run out and leave
auto-reload off.

```bash
# Terminal A, from the repository root.
./scripts/local.sh

# Terminal B
cd web/dashboard && npm ci && npm run dev
```

Open `http://localhost:3002`, import a Markdown file such as
`eval/samples/cache.md`, and ask a question about it.

`make run` uses the same launcher. For a standalone launch, source `.env` into
your shell before running `go run ./cmd/api`. The launcher waits for
`GET /api/v1/ready` and ingests any configured source directories. The dashboard
starts separately. If you change the API address or dashboard port, use the
dashboard command printed by the launcher. With Compose, set
`VITE_API_PROXY_TARGET` in the dashboard shell if you publish a different API
port.

The API keeps durable data in hosted Qdrant. Active streams, cancellation, and
mutation gates are process-local, so run a single API replica.

## Private workspaces for a hosted Go API

Create a Google OAuth **Web application** client and register the exact redirect URI
`https://nadir.chan179.com/api/v1/auth/google/callback` for production.
Set `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` and `GOOGLE_REDIRECT_URI` in
the server's private `~/.config/secrets/nadir.env`. Generate a separate `SESSION_SECRET` with
`openssl rand -hex 32`. Leave all four empty only for single-user development.
Keep the dashboard and API on the same HTTPS origin.

The dashboard checks `GET /api/v1/auth/session` and starts login at
`GET /api/v1/auth/google`. The API checks state, PKCE and Google's signed
ID token, including the nonce and verified email. Any verified account
permitted by the Google OAuth app can sign in. Set the app's audience and
test users accordingly. A signed, HTTP-only cookie lasts 30 days from sign-in. Existing cookies keep their original expiry.
Settings → Sign out posts to `/api/v1/auth/logout` and clears this browser's
cookie. Rotating the session secret invalidates all sessions.

Signed-out visitors can start chatting immediately. The first workspace request opens a temporary guest workspace with adaptive chat enabled, so uploads are optional. Google sign-in remains available in the header.
The page holds a random access key in memory and sends it in X-Nadir-Guest.
Refresh or exit discards the key and requests cleanup. Abandoned workspaces
expire after 15 minutes without API activity. Guest documents, embeddings and
chats stay in server RAM and skip Qdrant and semantic caching. Hosted AI
providers still process content as described below. Aggregate usage accounting
and operational logs remain enabled. Guest data does not transfer on sign-in.

Up to 16 guests can work concurrently. Each workspace allows 20 turn requests,
five uploads (4 MiB per request), 16 files and 256 chunks. Guests share one
daily AI allowance under the existing production budget.

Workspace keys use Google's issuer and stable subject. Collections from a
previous identity provider remain separate and are not automatically migrated.

Each person gets separate document, semantic-cache, and chat history
collections in the same Qdrant cluster. Chat replay and cancellation use that
person's workspace. **Delete all chats** and **Reset indexed documents**
affect only the signed-in user. Expect up to three collections per user at
steady state with both cache and history enabled. Existing single-user
collections stay in Qdrant and private workspaces start empty. Re-upload
original files into the account that should own them.

Private workspaces accept uploads through the dashboard or API.
`DOCUMENTS_PATHS` is for loopback development in single-user mode. The Go
launcher and Compose host port bind to loopback by default. This configuration
applies to the Go API.

## Production AI budgets

The [production deployment](deploy/compose/README.md#debian-13-production-deployment)
sets `NADIR_PRODUCTION=true`. The API then requires all four Google login settings and
the two price settings below. Keep local single-user mode off public routes.

In [config.yaml](internal/bootstrap/configuration/config.yaml), `ai_budget.daily_calls_per_user`
defaults to 100 and `ai_budget.usage_directory` defaults to `.local/usage`.
Environment variables override these settings.

| Setting | Meaning |
|---|---|
| `AI_DAILY_CALLS_PER_USER` | Maximum provider POSTs per verified account per UTC day, default 100 |
| `AI_DAILY_BUDGET_MICRO_USD` | Required site-wide daily reservation ceiling in millionths of a US dollar |
| `AI_MAX_REQUEST_MICRO_USD` | Required upper bound in the same units for the most expensive possible single provider POST |
| `GATES_GENERATION_MAX_CONCURRENT` | Simultaneous chat completions across all workspaces, including rewrites and contextual enrichment, default 2 |
| `AI_USAGE_DIR` | Persistent private directory, set by the overlay to `/var/lib/nadir/usage` |

For example, if a verified upper bound is 20,000 micro-USD per call and the
daily allowance is 5,000,000 micro-USD, the whole service admits at most 250
provider calls that UTC day. These numbers illustrate the calculation only.
Include the largest allowed inputs, batch size, output tokens, and any enabled
PDF processing costs when setting the bound. Recheck it when changing models,
limits or prices. Disable optional features whose cost you cannot bound.

Each POST reserves the full upper bound before transmission, including retries,
embedding batches, reranks, PDF uploads and parse submissions. A single turn or
upload can use multiple calls. Failed attempts keep their reservations. Metadata
lookups and job polling use GET and consume no allowance. When exhausted, new
turns and uploads return HTTP 429 until midnight UTC. In-progress work can end
early or report a partial result. Viewing existing data and deleting it remain
available. A generation permit stays occupied through the end of the response
stream.

The `gates` section limits work per API process. `generation` and
`destructive_operations` each accept `max_concurrent` and `queue_timeout`.
Go enforces one indexing job across all workspaces. Only
`gates.indexing.queue_timeout` is configurable (default 5s).

This ceiling limits the API's reserved usage. Actual charges stay below it only
if the configured price bounds every call. Keep provider-side spending controls
and dedicated credentials. Storage, network charges, evaluations, and calls made
outside this API are separate.

## Customer data sent to hosted services

| Service in the shipped configuration | Data and purpose |
|---|---|
| Google sign-in | Verifies account identity for workspace selection. The public HTTPS proxy handles requests and uploads. |
| Cloudflare Workers AI | Document chunks and search queries for embeddings. Optional reranking sends the query and candidate passages. |
| Groq | Questions and retrieved passages for answers, prior conversation excerpts for follow-up rewrites, and document context for optional enrichment. |
| LlamaParse | Original PDF bytes and file name when PDF intake is enabled. |
| Hosted Qdrant | Per-workspace document content, metadata and vectors, plus semantic cache and chat history when enabled. |

Review the actual endpoint settings and each provider's retention terms before
accepting customer data. Deleting a workspace's data in Nadir does not request
deletion of copies independently retained by third-party services.

## Hosted models

| Role | Default | Configuration |
|---|---|---|
| Embeddings | Cloudflare `@cf/google/embeddinggemma-2`, 768 dimensions | `embedder` |
| Answers | Groq `openai/gpt-oss-20b` with low reasoning effort | `generator` |
| Follow-up rewrites | Groq `qwen/qwen3.8-27b` with reasoning disabled | `rewriter` |
| Contextual enrichment (opt-in) | Groq `qwen/qwen3.8-27b` | `enrichment.contextual` |
| Reranking (opt-in) | Cloudflare `@cf/baai/bge-reranker-base` | `reranker` |
| PDF parsing (opt-in) | LlamaParse Agentic | `pdf` |

Every role has an explicit endpoint, request timeout, and credential variable
in [config.yaml](internal/bootstrap/configuration/config.yaml). The optional Ragas judge has
independent [configuration and model defaults](eval/README.md).

The shipped API limits retrieved evidence to an estimated 1,600 tokens
(`chat.max_context_tokens`). GPT-OSS shares its 512 completion tokens between
reasoning and the visible answer. Set `GENERATOR_MODEL=qwen/qwen3.8-27b` to
switch back to answers with reasoning disabled. Restart the API after changing
settings. Switching answer models alone requires no reindex.

Follow-up rewrites use up to two prior turns (`REWRITE_TURNS`). Set
`REWRITE_ENABLED=false` to skip that extra model call. Short rewrites and
optional enrichment use Qwen to reserve all 128 completion tokens for text.

## Reindex and cut over

1. Start the cloud build on a staging port against the hosted Qdrant cluster.
   Isolate staging with `QDRANT_COLLECTION`, `SEMANTIC_CACHE_COLLECTION`, and
   `HISTORY_COLLECTION`. The API logs the physical document and cache collection
   names. A suffix based on the embedding contract keeps the hosted vectors
   separate from vectors produced by the previous model.
2. Import the source directories and re-upload separately supplied originals
   from their original files. The index stores chunks. It cannot reconstruct
   uploaded originals or recover missing source files.
3. Compare `GET /api/v1/documents` with the old inventory and run representative
   retrieval questions. With the optional features enabled, check a scanned PDF,
   a reranked query, and a streamed answer with a follow-up. Run the
   [retrieval checks](eval/README.md) against a matching reviewed corpus.
4. Switch traffic after those checks pass. Point the cutover deployment at the
   verified document and cache collections and the production history collection.
   Keep the old collections during verification. If production history is in a
   different cluster, copy its collection to the hosted cluster before switching.

Changing the embedding model, dimensions, or prefixes requires reingestion.
To change contextual enrichment for an existing corpus, ingest into a new
configured document collection and compare retrieval before switching.

## Configure directory ingestion

Uploads are the default. To ingest source directories at startup, set
`DOCUMENTS_PATHS` in `.env` as a comma-separated list of absolute paths, or
add `documents.paths` to [config.yaml](internal/bootstrap/configuration/config.yaml).
Optional `documents.ignore_patterns` excludes matching files. Both lists default to empty.

```yaml
documents:
  mode: "upload-only"     # upload-only | mirror
  paths:
    - "/path/to/documents"
```

`upload-only` keeps existing Documents when a source file disappears. Set
`mode: mirror` when the configured directories are the complete corpus; a
successful source sweep then removes indexed files missing from those
directories. Multipart uploads never trigger mirror deletion.

## Test search

Upload a document first, then ask about its contents:

```bash
curl -X POST localhost:8100/api/v1/turns \
  -H 'content-type: application/json' \
  -d '{"query":"What are the main ideas in the uploaded document?","generate":false}'
```

The control API uses JSON requests and responses. Live generated answers are
delivered by an SSE endpoint in the turn response; the React dashboard handles
that stream.

### Include LLM answer generation

Set `generate` to `true` to run answer generation over the retrieved chunks:

```bash
curl -X POST localhost:8100/api/v1/turns \
  -H 'content-type: application/json' \
  -d '{"query":"What are the main ideas in the uploaded document?","generate":true}'
```
