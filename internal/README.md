# Go backend

[cmd/api](../cmd/api) starts the API. Follow a request from [HTTP handlers](edge/http/README.md) into the relevant package.

| Package | Responsibility |
| --- | --- |
| [Documents](core/documents/README.md) | Import, chunk, embed and replace files |
| [Retrieval](core/retrieval/README.md) | Search, ranking and semantic caching |
| [Conversation](core/conversation/README.md) | Chat turns, streaming and history |
| `core/embedding` | Shared embedding interface |
| `core/observability` | Request and operation IDs, counters and timings |
| [Providers](providers/README.md) | Hosted services and in-memory guest storage |
| [Bootstrap](bootstrap/README.md) | Configuration, shared clients, workspaces and server lifecycle |

Core packages must stay independent of HTTP handlers, provider implementations and server startup.

Run `make generate-mocks` after changing an interface listed in [the Mockery configuration](../.mockery.yaml). Tests import the generated Go files in `testmocks/`.
