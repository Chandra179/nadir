# Server composition

The HTTP composition root constructs the Chat, history, readiness, middleware,
and transport graph around the shared Runtime. Shared provider clients and
the per-workspace indexing, cache, and retrieval graph are built in
`../runtime/`. This package starts the HTTP server and coordinates shutdown.

With Google login configured, the server verifies the ID token at callback,
issues a signed cookie and provisions one workspace per verified subject. Each
workspace has its own Qdrant document, cache, and history collections and its
own chat lifecycle. Liveness and readiness remain available to the local
process supervisor without creating a workspace.

Shutdown is bounded by `http.shutdown_timeout`: the listener stops accepting
new requests, active HTTP connections close gracefully, Chat generation is
cancelled, and detached history writes are drained before the shared runtime
is closed. The lifecycle contract has fast tests and a Qdrant-backed
`integration` test for persistence across an HTTP restart.

Change this package when dependency wiring, process lifecycle, or cross-module
startup policy changes. Verify with the API build and the affected package
tests.
