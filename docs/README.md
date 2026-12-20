# Documentation

Start with [setup and commands](../README.md) or the [product overview](overview.md).

- **Architecture** — [Decisions](adr/index.md), [backend packages](../internal/README.md), [providers](../internal/providers/README.md)
- **Operations** — [Configuration](../internal/bootstrap/configuration/config.yaml), [Podman deployment](../deploy/compose/README.md), [scaling](scaling.md)
- **Testing** — [Quality evaluation](../eval/README.md), [load tests](../benchmark/README.md), [adaptive chat evaluation](../eval/routing.md), [release checklist](../TODO.md)
- **Development** — [Repository rules](../AGENTS.md), [Go style](style.md), [errors](errors.md), [logging](logging.md)

## Domain terms

- **Source version** — The SHA-256 hash identifies the indexed contents of a source path. PDF intake converts the file to Markdown and preserves the original path.
- **Chat turn** — A question, its retrieval results and an optional answer. Editing a turn removes later turns in that session.
- **Citation** — A numbered passage sent to the answer model. Check the passage to verify the claim.
- **Selected subject** — A source and section used to interpret follow-up questions. It provides no evidence on its own and does not restrict retrieval.
