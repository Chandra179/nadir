# Embedding contract

Defines the provider-neutral embedding capability used by indexing, Retrieval,
and semantic caching. The Workers AI adapter lives in `providers/cloudflare`.

Adapters may implement an additional `EmbedBatch` method internally to reduce
provider round trips. Batch support is detected by the consuming indexing or
retrieval Module and is not part of the public embedding contract.

The public contract is the single `Embedder` interface in `interface.go`.
