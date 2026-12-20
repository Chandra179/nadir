# 0022 — Backend ownership

Documents owns ingestion, Retrieval owns ranking and caching, and Conversation owns sessions and turns. Each owns its data types and defines the narrow interfaces it consumes. This keeps provider and HTTP changes out of core logic.

Bootstrap wires hosted providers into those interfaces. HTTP translates JSON and SSE. The React dashboard uses the same API as other clients, so it can run independently under Vite or as static files in production.

See the [backend map](../../internal/README.md).
