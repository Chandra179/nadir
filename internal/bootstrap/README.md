# API startup

[cmd/api](../../cmd/api) loads [config.yaml](configuration/config.yaml), applies environment overrides and starts the server.

| Package | Responsibility |
| --- | --- |
| `configuration` | Load and validate settings and credentials |
| `server` | Handle login, workspace selection, HTTP startup and graceful shutdown |
| `middleware` | Assign request IDs, log requests, apply deadlines and recover from panics |
| `gates` | Limit concurrent work and bound how long callers wait |
| `budget` | Track daily AI calls and spending reservations |
| `logging` | Configure the process logger |

[Provider setup](server/providers.go) shares clients across workspaces.
[Workspace storage](server/workspace_storage.go) builds indexing and search for each workspace.
Signed-in users have separate Qdrant collections. Guests use temporary in-memory storage.
Run one API replica because active streams and concurrency limits belong to one process.

## Limits and diagnostics

- One indexing job runs at a time across all workspaces. Generation and destructive operations have separate limits. The reranker has its own queue.
- Document imports and turn subroutes use their own deadlines. The ordinary middleware timeout skips them.
- `/api/v1/health` checks liveness. [Readiness](server/readiness.go) also checks Qdrant and enabled providers.
- [Profiling](server/profiling.go) is off by default. For local diagnostics, run `PROFILING_ENABLED=true PROFILING_ADDR=127.0.0.1:6063 make run` and open `/debug/pprof/` on that listener.
