# Conversation

- [Chat](chat/README.md) starts turns, assembles prompts, streams answers and coordinates history changes.
- [History](history/) defines sessions, turns and read operations. Chat handles edits and deletion.
- [Rewriting](rewriting/) turns follow-ups into standalone search queries. Chat decides when to rewrite.
- [Generation](generation/) defines streaming events and the optional conversational model that can request a search.

Run `go test -race ./internal/core/conversation/...` from the repository root.
