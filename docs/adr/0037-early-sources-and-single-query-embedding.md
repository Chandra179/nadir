# 0037 — Retrieval and caching

Use recursive chunks with heading and label context so citations distinguish similar sections. Keep the original question for generation. Follow-up rewriting can clarify a search while preserving the selected subject.

Reuse the query embedding across cache lookup, search and cache write. Cache ranked passages by requested result count so a per-file cap can yield a valid short result. Scope document and cache collections to the embedding contract to prevent incompatible vector reuse.

Combine dense and lexical results with Qdrant reciprocal rank fusion. Compare weighted fusion and reranking against this baseline before enabling either. HNSW build settings apply at collection creation. Query-time `hnsw_ef` tunes search without rebuilding.

See [chunking](../../internal/core/documents/chunking/README.md) and [configuration](../../internal/bootstrap/configuration/config.yaml).
