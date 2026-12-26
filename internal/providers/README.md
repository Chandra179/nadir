# Providers

[Bootstrap](../bootstrap/README.md) connects these clients to the interfaces in [core](../README.md).

| Package | Responsibility |
| --- | --- |
| `chatcompletion` | OpenAI-compatible chat requests and streaming |
| `cloudflare` | Workers AI embeddings and reranking |
| `llamaparse` | Convert PDFs to Markdown |
| `cloudhttp` | Shared HTTP requests, provider limits and response handling |
| `memory` | Temporary guest documents (16 files, 16 MiB per Markdown or converted file, 4,096 chunks total) and chat history |
| [Qdrant](qdrant/README.md) | Persistent documents, semantic cache and history |

Keep provider protocols here. Core packages decide how to rank results, retry indexing and manage conversations.
