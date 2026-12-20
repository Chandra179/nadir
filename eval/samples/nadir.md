# Nadir document search

Nadir indexes uploaded documents in Qdrant and uses hosted models for embeddings and answers. Private workspaces isolate documents, history and cache by account.

## Chunking and source versions

The default recursive chunker uses Goldmark's Markdown syntax tree to retain
headings, short bold labels and source locations. It splits on paragraph,
line, sentence and word boundaries, with a Unicode-safe fallback. Chunks
default to 512 runes with 64-rune overlap. Short split sections retain a bounded
full-section window for generation. A sentence-window chunker is experimental.

Each chunk gets a deterministic UUIDv5 from
`filePath:sourceSHA:lineStart:chunkIndex`. Replacements are staged before
activation; old versions are then deactivated and cleaned. Imports skip
unchanged source hashes. Changes to chunking, embedding inputs or enrichment
require a full reindex into a separate collection. Publication coordination
covers one API process.

## Dense and lexical retrieval

An embedding model maps questions and passages to 768-dimensional vectors for
semantic search. The lexical encoder lowercases and tokenizes text, hashes
terms with FNV-1a, and stores term-frequency sparse vectors. Qdrant applies
corpus IDF.

Natural-question encoding drops common English function words but keeps
negation and numbers. Indexed documents and keyword lookups keep all terms.
This is a **BM25-style TF/IDF signal**, without BM25 term saturation or
document-length normalization.

## Rank fusion and reranking

Reciprocal Rank Fusion (RRF) combines dense and lexical result ranks without
comparing raw scores. The default uses Qdrant's native fusion. An opt-in local variant sums `weight / (k + rank)` using
one-based ranks and `k=60`, with optional exact-match and heading boosts. Its
scoring differs from Qdrant's and should be measured before use.

An optional cross-encoder reranks leading passages against the question. If it
fails, retrieval keeps the existing order.

## Semantic cache

The cache reuses retrieved passages when a question exceeds a similarity
threshold. Cache compatibility includes the embedding configuration, TTL and
a local invalidation generation. Publishing documents suspends reuse and
invalidates outstanding writes, so delayed work cannot restore stale results.
Filtered searches and evaluations bypass the cache.
