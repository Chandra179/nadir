# Retrieval

[Search](search/) splits a query into fragments and reuses the full question’s embedding for [cache](cache/) lookup and storage. Embedding prefixes apply only to dense inputs. Keyword search uses the original fragments.

- Qdrant combines dense and keyword rankings with reciprocal rank fusion by default. Optional `search.fusion` applies weighted ranks and boosts in Go.
- Optional adaptive reranking calls the reranker when rankings disagree or the top results are close. The per-file cap applies after ranking.
- A cache entry must cover the requested `top_k`, even when fewer results were available. Publication blocks hits and invalidates stale writes.

Run `go test -race ./internal/core/retrieval/...` from the repository root. Compare [retrieval quality](../../../eval/README.md) before changing ranking defaults.
