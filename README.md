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

Protect the dashboard and its same-origin API with a Cloudflare Access
application and allow only the intended users. Set
`CLOUDFLARE_ACCESS_ISSUER` to your team URL (for example,
`https://your-team.cloudflareaccess.com`) and `CLOUDFLARE_ACCESS_AUDIENCE` to
the application's AUD tag. The API verifies the signed Access assertion for
each data request. The two settings are separate from the Workers AI
credentials. Use both settings whenever exposing Nadir to multiple users.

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
applies to the Go API, including behind Cloudflare Access.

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
in [config.yaml](internal/bootstrap/configuration/config.yaml). Ragas has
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
   a reranked query, and a streamed answer with a follow-up. Run a small
   [Ragas evaluation](eval/README.md) with an independent reviewed dataset.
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
edit [config.yaml](internal/bootstrap/configuration/config.yaml) →
`documents.paths` to enable directory ingestion:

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
