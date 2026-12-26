# HTTP API

[router.go](router.go) registers the `/api/v1` routes. Handlers translate
requests and results between HTTP and the core packages.

| Route | Handler |
| --- | --- |
| `/documents`, `/documents/reset` | [Inventory](documents.go), [upload and directory import](ingest.go), [reset](reset.go) |
| `/documents/preview` | [Read indexed Markdown](documents.go) for a current file version |
| `/turns/verify` | [Check a saved answer against its citations](verify.go) |
| `/turns`, `/turns/{id}/events`, `/turns/{id}/cancel` | [Start a turn](chat/turn.go), [stream events and cancel](chat/stream.go) |
| `/sessions`, `/sessions/{id}` | [List, read and delete sessions](history/sessions.go) |
| `/health`, `/ready` | [Liveness](router.go), [dependency checks](health.go) |

`GET /api/v1/documents/preview` requires both `file_path` and `source_sha`
from a citation. Its `text` field holds the Markdown used during indexing.
For converted PDFs, page markers count toward the one-based source lines.
A missing, replaced or pre-preview document returns 404. Clients can show
the saved citation text instead. Previously indexed files need reindexing
to enable full preview.

Live and saved turns share [one JSON format](contract/turn.go).
The dashboard defines the matching [TypeScript types](../../../web/dashboard/src/lib/api-contract.ts).

Run `go test ./internal/edge/http/...` from the repository root.

## Checking claims

Send `POST /api/v1/turns/verify` with `session_id`, `query` and `answer` from
a completed turn. The workspace history supplies the evidence. A missing
turn returns 404. Identical exchanges with different citation snapshots
return 409. The endpoint accepts no client-supplied passages.

The response contains a `claims` array. Each entry has `text`, `citations`,
`status` and `reason`. Sentences without a marker are `uncited`. Checks use
only the referenced passages with matching active document hashes.
The model can report `supported`, `unsupported`, `conflict` or `uncertain`.
Support and conflict require a matching quotation from a cited passage.
Missing versions, invalid output and exhausted check budgets yield
`uncertain`. The assessment is advisory. A sentence may combine multiple
facts, and a citation can omit contradictory evidence elsewhere.

A check counts against chat limits and uses up to one generation call,
32 cited sentences, 96 KiB of JSON input and a 45-second handler deadline.
Search metadata reports `search_attempts` and, on the single optional retry,
`retry_query` and `retry_reason` (`weak_evidence` or `verify_previous_answer`).
