# HTTP API

[router.go](router.go) registers the `/api/v1` routes. Handlers translate
requests and results between HTTP and the core packages.

| Route | Handler |
| --- | --- |
| `/documents`, `/documents/reset` | [Inventory](documents.go), [upload and directory import](ingest.go), [reset](reset.go) |
| `/turns`, `/turns/{id}/events`, `/turns/{id}/cancel` | [Start a turn](chat/turn.go), [stream events and cancel](chat/stream.go) |
| `/sessions`, `/sessions/{id}` | [List, read and delete sessions](history/sessions.go) |
| `/health`, `/ready` | [Liveness](router.go), [dependency checks](health.go) |

Live and saved turns share [one JSON format](contract/turn.go).
The dashboard defines the matching [TypeScript types](../../../web/dashboard/src/lib/api-contract.ts).

Run `go test ./internal/edge/http/...` from the repository root.
