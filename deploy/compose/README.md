# Compose

Compose runs one Go API container. Durable data lives in hosted Qdrant, and
inference runs through the configured cloud endpoints. The dashboard runs
separately.

From the repository root, copy `.env.example` to `.env` and fill in the hosted
credentials. Set `QDRANT_URL=https://<cluster-endpoint>` and
`QDRANT_API_KEY` using the cluster’s Database API key. Nadir uses TLS gRPC
on port 6334 unless you specify a gRPC port in the URL. Fill in the Groq and
Cloudflare credentials in the same file. Compose reads `.env` for
interpolation when run from the repository root. Then run:

```sh
podman compose -f deploy/compose/compose.yaml up -d --build
curl -fsS http://127.0.0.1:8100/api/v1/ready
```

The host port is published on loopback. For a hosted Go deployment behind
Cloudflare Access, see [Private workspaces](../../README.md#private-workspaces-for-a-hosted-go-api).
The source mount overlay applies to single-user operation.

The API checks Qdrant and model catalogs without running inference. Send an
actual query to verify inference capacity. Enable optional hosted reranking,
enrichment, or PDF intake with `RERANKER_ENABLED=true`,
`CONTEXTUAL_ENABLED=true`, or `PDF_ENABLED=true`, respectively. PDF intake
also requires `LLAMA_CLOUD_API_KEY`. If you change a role’s `*_API_KEY_ENV`
name, pass the corresponding secret into the `app` container in a Compose
override.

To mount an existing source directory, set an absolute `DOCUMENTS_DIR` and
add the sources overlay. The overlay passes the mounted directory to Nadir as
`/app/source`. Trigger ingestion after the API becomes ready:

```sh
podman compose -f deploy/compose/compose.yaml -f deploy/compose/compose.sources.yaml up -d --build
curl -fsS -X POST http://127.0.0.1:8100/api/v1/documents
```

Keep a remotely deployed API on a private network or behind access controls.
Run one replica while stream replay, cancellation, and write coordination
use in-process state.

Use distinct `QDRANT_COLLECTION`, `SEMANTIC_CACHE_COLLECTION`, and
`HISTORY_COLLECTION` names for a staging stack. Consult the
[cutover steps](../../README.md#reindex-and-cut-over) before moving an
existing index to the hosted embedding model.
