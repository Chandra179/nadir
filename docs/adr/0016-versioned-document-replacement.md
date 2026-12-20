# 0016 — Document replacement and reset

Index a new file version before retiring the previous one. Deterministic chunk IDs make retries safe. Indexing owns retries so providers cannot multiply attempts. Skip unchanged files, but reindex when chunking, enrichment or embedding inputs change.

For a full reset, create an empty Qdrant collection and atomically switch the active alias before deleting the old collection. A failed switch leaves the old index available. A cleanup failure leaves the new index active.

All workspaces share one indexing slot per API process. Go fixes the writer count at one. Only the wait timeout is configurable. Documents coordinates reset with indexing. Suspend cache reuse during publication to avoid serving stale results.
