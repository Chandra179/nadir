# 0030 — Hosted deployment

Run one Go API replica. Live turns, event replay and mutation gates are process-local. Multiple replicas would need shared coordination and replay.

Load configuration at startup. Use hosted inference and Qdrant. Private workspaces isolate documents, cache, history and live sessions by verified Google identity. Compose accepts uploads. Local single-user runs can also index directories.

Base Podman Compose runs the API. Production adds a static dashboard and persists daily AI usage under `ai_budget.usage_directory`. The production volume overrides this path via `AI_USAGE_DIR`.

See [deployment](../../deploy/compose/README.md) and [scaling](../scaling.md).
