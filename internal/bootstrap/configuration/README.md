# Configuration

Loads YAML, applies environment overrides, centralizes production defaults,
and validates explicit role-specific endpoints and models. Runtime packages
consume the validated configuration; they do not resolve cross-role fallbacks.

Hosted roles declare an HTTPS endpoint, credential variable name, and timeout.
Each model role also names its model. Startup resolves the Workers AI account
placeholder and checks the credential variables. The reranker has a bounded
client queue. Routine readiness uses provider metadata endpoints.

Set `QDRANT_URL` to the hosted HTTPS cluster URL and `QDRANT_API_KEY` to
the Database API key. Both startup modes use TLS gRPC on port 6334 by
default. Use `QDRANT_COLLECTION`, `SEMANTIC_CACHE_COLLECTION`, and
`HISTORY_COLLECTION` to isolate staging data.

The `gates` section adds process-wide operation budgets with finite queue
timeouts for single-writer indexing and destructive mutations. History session and turn page sizes are also
explicit configuration rather than transport or Qdrant Adapter constants.

Profiling is disabled by default. When enabled, validation requires a
loopback-only `profiling.addr`; remote diagnostics should use a protected
local path such as an SSH tunnel.

Change here for a config key, environment mapping, default, or validation
rule. Verify with `go test ./internal/bootstrap/configuration`.
