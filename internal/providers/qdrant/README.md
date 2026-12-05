# Qdrant Adapters

Qdrant persistence is split by owning data lifecycle. The children translate
Qdrant gRPC and payloads, while the calling bounded context decides what a
Document, Session, cache entry, or reset means.

Hosted Qdrant stores document vectors and application state. The runtime
connects using TLS gRPC and the Database API key. Nadir computes its
keyword representation separately from hosted dense embeddings. The runtime
scopes document and cache collection names to the embedding contract. History
keeps its own collection and adopts the existing placeholder vector size.

| Data or concern | Folder | Owner of policy |
|---|---|---|
| Indexed Document chunks and reset generations | `documents/` | `knowledge/` and `retrieval/` |
| Semantic query-cache records | `cache/` | `retrieval/cache/` |
| Sessions and persisted Chat turns | `history/` | `conversation/` |
| Shared clients, collections, and value codecs | `shared/` | Adapter infrastructure only |

Change here for Qdrant API calls, payload encoding, indexes, retry-safe
replacement, aliases, and persistence errors. Change the bounded context for
ordering, mutation ownership, cache invalidation, or domain invariants. Do not
put one global repository abstraction around all Qdrant data.

## Verification

Run unit tests for the affected child. Run Qdrant integration tests and reset
generation checks when schema, alias, payload, or collection lifecycle changes.
Set `QDRANT_TEST_ADDR` to the gRPC address of a disposable Qdrant test instance
and run `go test -tags integration ./cmd/... ./internal/...` for those checks.
