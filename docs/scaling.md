# Scaling

**Run one API replica.** Live turns, SSE replay, cancellation and mutation gates
are process-local. A second replica could miss a cancellation or allow a reset
during indexing. Sharing Qdrant alone does not coordinate these operations.

## Tune hosted inference

1. Run [Locust](../benchmark/README.md) against staging with realistic documents
   and questions. Compare retrieval-only and generated turns at increasing load.
2. Check time to first token, p95 latency, throughput and failures alongside
   `/debug/metrics`, provider rate limits and [AI budgets](../deploy/compose/README.md#production-ai-budgets).
3. If generation queues grow and provider capacity remains available, raise
   `GATES_GENERATION_MAX_CONCURRENT` incrementally and repeat the same test.
   The [defaults](../internal/bootstrap/configuration/config.yaml) allow two
   concurrent generations and five seconds of queue wait.

Go enforces one indexing writer across workspaces. Before adding replicas, coordinate live turns,
history edits, document writes and usage reservations across processes.
