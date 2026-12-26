# Nadir architecture and algorithms

[Editable Excalidraw scene](nadir-architecture.excalidraw) · [Two-page PDF](nadir-architecture.pdf) · [Evaluation report](../adaptive-chat.md)

This guide covers the default retrieval pipeline and optional adaptive chat. The [shipped configuration](../../internal/bootstrap/configuration/config.yaml) sets `chat.adaptive` to false. The [environment override](../../internal/bootstrap/configuration/config.go) is `CHAT_ADAPTIVE`. A deployed instance can differ.

## 1. How a message travels through Nadir

![Chat routing, retrieval and response delivery](chat-routing.png)

| Step | Decision or algorithm | Implementation |
|---|---|---|
| 01 | React submits the query, session, optional edit position and attached filenames. The API defaults to twelve results and clamps requests to 50. | [WorkspacePage](../../web/dashboard/src/features/workspace/WorkspacePage.tsx) · [StartTurn HTTP handler](../../internal/edge/http/chat/search.go) |
| 02 | In hosted mode, the verified Google identity selects a workspace. The server derives a collection suffix from the first 16 bytes of SHA-256 over the issuer, a zero byte and the subject. Documents, cache and history each get separate namespaces. Edits prune the old tail. Mutation checks prevent a late answer from restoring deleted history. | [Workspace scoping](../../internal/bootstrap/server/workspaces.go) · [History mutations](../../internal/core/conversation/chat/mutations.go) |
| 03 | Reject an empty question. For generated turns, a rule checks requests for live system observations. Nadir cannot observe those systems. Retrieval-only calls bypass the adaptive decision and still search. | [StartTurn](../../internal/core/conversation/chat/service.go) · [Live-state guard](../../internal/core/conversation/chat/capabilities.go) |
| 04A | With the switch off, search follows every eligible question. Follow-ups can reuse an explicitly identified subject or invoke Qwen with the last six turns. A failed rewrite falls back to the original query. | [rewriteQuery](../../internal/core/conversation/chat/service.go) · [Subject resolution](../../internal/core/conversation/chat/reference.go) · [Qwen adapter](../../internal/providers/chatcompletion/rewriter.go) |
| 04B | With the switch on, a Qdrant scroll requests at most one active point without fetching vectors or payloads. An inventory error ends the turn. With documents available, an explicit filter or attachment forces scoped retrieval. Otherwise the answer model may request one search. | [HasDocuments](../../internal/providers/qdrant/documents/store_qdrant.go) · [route, decide and retrieveGrounded](../../internal/core/conversation/chat/adaptive.go) |
| 05 | Direct answers use the same model stream that made the decision. The model can prefix its reply with `<clarify>` or `<upload>`. The application strips the prefix and keeps the resulting mode. A forced document request in an empty index gets an immediate upload message. | [Conversation instructions and prefix parser](../../internal/core/conversation/chat/adaptive.go) · [TurnCard](../../web/dashboard/src/features/chat/TurnCard.tsx) |
| 06 | Retrieval embeds the question, tests cache eligibility and searches when needed. The cache holds ranked passages. Generation still runs on a cache hit when the answer requires it. | [Query and multiSearch](../../internal/core/retrieval/search/search.go) |
| 07 | Ranked evidence feeds the prompt. Deterministic comparison, address and condition checks can return an answer or decline before generation. Otherwise GPT-OSS receives the grounded prompt without tools. No separate judge runs during chat. | [prepareGrounded](../../internal/core/conversation/chat/service.go) · [Prompt](../../internal/core/conversation/chat/prompt.go) · [Comparison](../../internal/core/conversation/chat/comparison.go) · [Condition checks](../../internal/core/conversation/chat/condition.go) |
| 08 | Adaptive streams announce metadata before text. Sequence numbers support replay after the last received event. A disconnected browser detaches while generation continues. Explicit cancellation stops the generation. History stores evidence snapshots, answer text and mode. | [Broker](../../internal/core/conversation/chat/broker.go) · [SSE adapter](../../internal/edge/http/chat/stream.go) · [Browser subscriber](../../web/dashboard/src/hooks/useTurnStream.ts) · [History](../../internal/providers/qdrant/history/service.go) |

### What makes the routing decision?

Let **A** mean that at least one indexed passage is available, **F** that the turn supplies a filter, attachments or a recognized challenge to a prior document answer, and **T** that the model requested a valid document search. For adaptive generated turns that pass the initial checks, the search condition is

$$
\mathrm{search}=A\land(F\lor T).
$$

Nadir evaluates this in order. When **F** is true it skips the model decision. When **A** is false it withholds the tool. With an available index and no constraints, the provider receives `tool_choice=auto`. Nadir validates the function name and query payload. The server retains control over identity, filters and limits. A malformed call fails the turn.

The [provider adapter](../../internal/providers/chatcompletion/generator.go) implements [Groq tool use](https://console.groq.com/docs/tool-use/overview). Nadir does not compute an intent probability or compare a model confidence against a cutoff. The following examples describe intended behavior. Model choices still need hosted evaluation.

| Example | Default behavior | Adaptive behavior |
|---|---|---|
| “Hi” with no files | Search returns zero hits. React displays its fallback. | One conversational model call without the search tool. |
| “Summarize my contract” with no files | Same zero-hit fallback. | The model can ask for an upload. |
| “When did it launch?” after discussing Atlas | A follow-up rewrite may precede retrieval. | The model can request a standalone search for the Atlas launch date. |
| “Summarize these files” with attachments | Standard retrieval path. | The server forces a search scoped to those filenames. |
| Search succeeds with zero hits | No generated answer. | A no-match message streams without a second model call. |

## 2. Indexing, search and evidence

![Indexing, ranking and context calculations](evidence.png)

### A1–A4 · Build the active index

1. **Intake.** Compare the file path and SHA-256 of its bytes with the active version. Skip unchanged data. Markdown works directly. PDF conversion is optional. [Ingestion and retry logic](../../internal/core/documents/indexing/ingest.go)
2. **Recursive splitting.** Split sections at paragraph, newline, sentence and space boundaries before falling back to fixed spans. The target is 512 Unicode code points with up to 64 reused. A hard split advances by **512 − 64 = 448**. Natural boundaries vary. For sections up to 1,024 code points, the full section may accompany the smaller search chunk as answer context. [Section windows](../../internal/core/documents/chunking/chunker_recursive.go) · [Split ranges](../../internal/core/documents/chunking/split_ranges.go)
3. **Representation.** Include path and heading context. Structural enrichment adds title, section ancestry and section roles to search inputs while preserving verbatim citation text. Apply the document prefix to the dense input. Cloudflare Workers AI returns a 768-dimensional EmbeddingGemma vector. The lexical representation uses the full contextual text without the dense task prefix. [Embedding preparation](../../internal/core/documents/indexing/ingest.go) · [Sparse vectors](../../internal/providers/qdrant/documents/store_qdrant.go)
4. **Publication.** A UUIDv5 identifies each chunk from its namespace, path, source hash, starting line and chunk index. Stage inactive points, activate the new version, then retire stale points. A published change invalidates retrieval cache entries even if cleanup requires a retry. [ReplaceDocument and pointID](../../internal/providers/qdrant/documents/store_qdrant.go) · [Cache mutation guard](../../internal/core/retrieval/cache/service.go)

### B1 · Prepare the query and test the cache

The [fragment splitter](../../internal/core/retrieval/search/search.go) uses periods, question marks and semicolons. For multiple fragments it prepends the whole trimmed question. Nadir embeds up to 16 items in one batch when supported, with at most eight simultaneous fragment searches.

The first embedding serves as the cache key. With the default ranking policy, only unfiltered searches with caching allowed qualify. [Qdrant](../../internal/providers/qdrant/cache/service.go) returns at most one neighbor with a **0.90** score threshold. The [cache service](../../internal/core/retrieval/cache/service.go) checks corpus version, mutations and a 24-hour TTL. The result list must be nonempty and cover the requested search depth. A miss proceeds to B2. A hit skips B2–B4.

### B2 · Dense and sparse scores

**Dense cosine similarity** compares vector directions. It lets a query about a “deadline” match a passage about a “due date.”

$$
s_d(q,d)=\frac{q\cdot d}{\lVert q\rVert_2\lVert d\rVert_2}.
$$

**Sparse lexical ranking** lowercases and splits on characters outside letters and digits. The natural-language query path drops a fixed set of common English words. FNV-1a maps each remaining term to a 32-bit coordinate. Each value counts occurrences. Qdrant applies inverse document frequency (IDF), which gives rarer coordinates more influence. An equivalent scoring expression is

$$
s_s(q,d)=\sum_i \mathrm{count}_q(i)\,\mathrm{IDF}(i)\,\mathrm{count}_d(i).
$$

The code calls this a BM25-style leg. It constructs raw term counts without the full BM25 term-frequency saturation or document-length normalization. A query with no remaining lexical terms omits this leg. [Vector schema, tokenization and search](../../internal/providers/qdrant/documents/store_qdrant.go) · [Qdrant sparse indexing](https://qdrant.tech/documentation/manage-data/indexing/)

### B3–B4 · Fuse, deduplicate and diversify

The default path delegates reciprocal rank fusion to [Qdrant](https://qdrant.tech/documentation/search/hybrid-queries/). For equal weights, its default constant is 2 and ranks start at zero. A passage contributes only for lists in which it appears.

$$
\mathrm{RRF}(d)=\sum_{j:d\in L_j}\frac{1}{2+r_j(d)}.
$$

| Passage | Dense position | Lexical position | Score |
|---|---|---|---:|
| A | First | Third | 1/2 + 1/4 = **0.750** |
| B | Second | Second | 1/3 + 1/3 = **0.667** |
| C | Absent | First | 0 + 1/2 = **0.500** |

A wins this example. **0.750 measures rank agreement.** It gives no probability of correctness. If A says a contract includes a salary but gives no amount, it cannot establish the salary. Nadir relies on evidence instructions and selected deterministic checks for abstention. Its default ranking has no general sufficiency cutoff.

With five requested results, [multiSearch](../../internal/core/retrieval/search/search.go) asks for **5 × 3 = 15** fused candidates per fragment. The [store](../../internal/providers/qdrant/documents/store_qdrant.go) prefetches up to **15 × 5 = 75** from each available leg. These are limits. The final result can be smaller.

For each [chunk key](../../internal/core/retrieval/search/types.go) of path, starting line and chunk index, keep the maximum score across fragments. Section-aware ranking promotes the abstract and opening sections for overview questions. An independent lookup includes early section starts even when the query has no subject keywords. The default limit is twelve results overall and twelve per file. Optional reranking sees a wider pool before the final cap.

### C1–C4 · Fit, cite and stream

Let **F** here be the token estimate for the grounded instructions, reference hints, question and answer framing. The [prompt builder](../../internal/core/conversation/chat/prompt.go) computes

$$
B=\min(126976,131072-4096-64-F).
$$

A negative remainder triggers a budget error. For **F = 2,200**, the available evidence budget is **124,712 tokens**. The separate adaptive decision reserves 256 tokens for its own template and tool schema, then admits recent exchanges within the remaining window. The window constrains both calls independently.

The estimator takes the larger of a lexical count and the UTF-8 byte length divided by three rounded up. It packs citations in rank order. If the next passage is too large, binary search finds a shorter prefix that fits with its source label and truncation marker. Packing stops there. The model and reader see the same admitted evidence. [Citation stream handling](../../internal/core/conversation/chat/citation_stream.go) corrects some unambiguous attribution errors without checking all claims.

The [replay broker](../../internal/core/conversation/chat/broker.go) defaults to 4,096 events, a 1 MiB replay budget per turn, up to 64 retained turns and a ten-minute finished-turn lifetime. SSE cursors allow reconnection. The [usage ledger](../../internal/bootstrap/budget/ledger.go) reserves provider calls against per-user and site-wide limits where enabled. One chat message can consume multiple provider calls.

## Optional components and evaluation

- [Custom weighted fusion](../../internal/core/retrieval/search/fusion.go) is off. Its configured constant of 60 belongs to that optional implementation.
- [Reranking](../../internal/core/retrieval/search/search.go) is off. If both reranking and its adaptive gate are enabled, fewer than two candidates skip the pass. Missing ranking legs, disagreement over the leader or a small relative gap can trigger it. The gap is `abs(s1 − s2) / abs(s1)`, treated as zero near a zero denominator. The configured cutoff is 0.01.
- [Routing evaluation](../../eval/routing.py) compares observed searches with 100 labeled cases. Precision is `TP / (TP + FP)`, recall is `TP / (TP + FN)`, and recall-weighted F2 is `5TP / (5TP + 4FN + FP)`. A zero denominator yields an undefined metric. Citation correctness and abstention require review. [Locust](../../benchmark/README.md) measures time to first nonempty token and end-to-end workflow latency.

## Research context

[Query rewriting](https://arxiv.org/abs/2305.14283) explains the default rewrite–retrieve–read pattern. [SELF-multi-RAG](https://aclanthology.org/2024.findings-emnlp.622/) studies context-sensitive retrieval decisions. [Sufficient Context](https://arxiv.org/abs/2411.06037) studies when retrieved evidence can answer the question. These papers explain the design choices. Nadir uses its existing model's tool calls and does not train the papers' classifiers or run an independent evidence judge.
