# Chunking

The recursive chunker embeds bounded text. Split sections up to twice `chunk_size` retain the complete section in `WindowText` for context.

`Header` holds the leaf heading used for filtering. `SectionPath` preserves parent headings and short bold labels for citations. Indexing includes parent headings when the same leaf appears under different parents.

After changing boundaries or metadata, reindex originals into fresh document and cache collections. Existing SHA-256 matches skip unchanged files. Compare [retrieval results](../../../../eval/README.md) before switching.
