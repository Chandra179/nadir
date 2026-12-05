# Runtime

The Runtime Module is the composition seam shared by executable entry points.
It shares one Qdrant connection, hosted inference clients, and provider limits
across workspaces. Each workspace has its own document adapter, indexing
pipeline, optional semantic cache, and retrieval service. It exposes capabilities and lifecycle functions rather than storage
implementations.

It also creates process-local operation gates for indexing (single-writer)
and destructive mutations, and a bounded resource Gate in front of the
hosted reranker. Inference respects per-role timeouts and provider limits.

Use this Module when an executable needs the shared retrieval/indexing graph.
The API server adds HTTP, history, generation, and readiness wiring around it;
the evaluator uses the public API and its own hosted model endpoints.

The runtime is process-local. Qdrant provides shared persistence, but indexing
and reset coordination remain single-node until a distributed lease/fencing
mechanism is introduced.
