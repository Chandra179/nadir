# Chat

Start with [Chat](interface.go) for the API and [StartTurn](service.go) for the workflow.

- **Document questions** retrieve passages before returning the turn. The model starts asynchronously. Startup errors arrive in the event stream.
- **Adaptive chat** can answer directly, ask for clarification, request an upload or issue one model-directed search. A pending turn receives its mode and sources in a metadata event. See [routing](../../../../docs/adr/0039-adaptive-chat.md).
- **Grounded answers** use passages that fit the prompt budget. A selected section helps resolve follow-ups. Some explicit comparisons can be answered directly from the text. Citation corrections improve attribution without verifying every claim.

[Streams](turn_streams.go) retain a bounded event log. Disconnecting leaves generation running. Explicit cancellation saves the partial answer.
[History mutations](mutations.go) prevent late writes from restoring edited or deleted turns. An edit replaces the chosen turn and removes later turns.

## Document follow-ups

Both chat paths narrow recognized follow-ups to earlier attachments or cited files unless the user supplies new constraints. Short challenges such as “you sure?” after a sourced answer re-run the previous question without cache, then check the earlier claim independently. A previous citation is eligible for reuse only when fresh results confirm its file and source hash. The answer prompt asks for a correction, confirmation or an explanation of missing evidence.

A bibliography-only result or empty scoped or overview search can also trigger one refinement. Each chat turn issues at most two retrieval requests. Retrieved passages share the requested top-k limit and generation budget. Retrieval-only requests skip refinement.

Run `go test -race ./internal/core/conversation/chat` from the repository root.
