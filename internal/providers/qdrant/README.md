# Qdrant

The API connects over TLS gRPC on port 6334 by default. Use a Database API key.
Document and cache collection names depend on the embedding model, dimensions and prefixes.

| Package | Responsibility |
| --- | --- |
| `documents` | Store versioned chunks, run dense and keyword searches, manage reset aliases |
| `cache` | Store query vectors and cached results, including the requested result count |
| `history` | Store sessions and turns as payloads with placeholder vectors |
| `shared` | Create clients and collections and encode payload values |

For staging, isolate data with `QDRANT_COLLECTION`, `SEMANTIC_CACHE_COLLECTION` and `HISTORY_COLLECTION`.

For integration tests, set `QDRANT_TEST_ADDR` to a disposable Qdrant gRPC endpoint and run
`go test -count=1 -tags integration ./internal/providers/qdrant/...`.
