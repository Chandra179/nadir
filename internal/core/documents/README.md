# Documents

Document intake accepts Markdown and optionally converts PDFs to Markdown.
[Chunking](chunking/README.md) splits the text, and optional [enrichment](enrichment/) adds context before embedding.

[Indexing](indexing/) skips unchanged files by SHA-256, retries transient failures and activates new versions before retiring old ones. Publication invalidates cached results.
Only a successful mirror sweep can remove missing files under configured roots. Uploads leave other files alone.

Run `go test -race ./internal/core/documents/...` from the repository root.
