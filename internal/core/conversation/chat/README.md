# Chat

Start with [Chat](interface.go) for the API and [StartTurn](service.go) for the workflow.

- **Document questions** retrieve passages before returning the turn. The model starts asynchronously. Startup errors arrive in the event stream.
- **Adaptive chat** can answer directly, ask for clarification, request an upload or search once. A pending turn receives its mode and sources in a metadata event. See [routing](../../../../docs/adr/0039-adaptive-chat.md).
- **Grounded answers** use passages that fit the prompt budget. A selected section helps resolve follow-ups. Some explicit comparisons can be answered directly from the text. Citation corrections improve attribution without verifying every claim.

[Streams](turn_streams.go) retain a bounded event log. Disconnecting leaves generation running. Explicit cancellation saves the partial answer.
[History mutations](mutations.go) prevent late writes from restoring edited or deleted turns. An edit replaces the chosen turn and removes later turns.

Run `go test -race ./internal/core/conversation/chat` from the repository root.
