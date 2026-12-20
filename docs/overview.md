---
title: "Nadir"
description: "Nadir answers questions from private documents using meaning and keyword search."
seoTitle: "Nadir: Answers from Private Documents"
seoDescription: "How Nadir searches documents, writes answers, and checks quality and speed."
answerSummary: "Nadir finds useful text by meaning and by matching words, then uses it to write answers with source references. Optional Ragas scoring checks answer quality, a retrieval check scores search ranking, and Locust measures speed."
tags: [system-design, llm, rag]
links:
  github: "https://github.com/Chandra179/nadir"
created: 2026-09-10
updated: 2026-12-07
---

# Nadir: Retrieval-Augmented Generation

RAG as a service with chat-based conversation, using an LLM as the answer generator.

## Algorithms and approach

```text
Documents -> Markdown AST -> Chunk document -> Embed (dense vector) + word counts (BM25 sparse vector) -> Qdrant

Question -> Query rewrite (optional) -+-> Embed question  -> Dense search (cosine)  -+
                                      |                                             +-> RRF fusion
                                      +-> Question words -> Keyword search (BM25) --+
                                                                                    |
                                                                       Reranker model (optional)
                                                                                    |
                                                                       Language model answer + source references
```

1. **Parse:** Goldmark parses each Markdown document into an abstract syntax tree (AST), which structures the text into headings, lists and text blocks.
2. **Chunk:** The text is split with recursive chunking or sentence-window chunking.
3. **Embed and store:** An embedding model turns each chunk into a vector, and the vector is stored in Qdrant.
4. **Rewrite (optional):** The user's question is rewritten before retrieval.
5. **Retrieve:** Hybrid search combines vector search with **BM25 keyword search**, and **Reciprocal Rank Fusion (RRF)** merges the two rankings.
6. **Rerank (optional):** After the top-k results are fetched, a reranker model reorders them from the highest to the lowest relevance score.
7. **Generate:** The retrieved text is passed as context to the LLM, which generates the answer.

## Chat architecture

A POST request rewrites the question, searches and returns the sources. A
background worker then runs the language model and writes the answer to an event
log. The browser watches that log over Server-Sent Events (SSE), so a dropped
connection does not stop the answer.

```text
Browser                         Chat service                                Adapters
   |  POST question                  |
   |-------------------------------->|  edit or new session? -> prune / create ----> History store
   |                                 |  rewrite follow-up (uses past turns) -------> Language model
   |                                 |  search (hybrid, cache) -------------------> Qdrant
   |                                 |  build prompt within the token budget
   |                                 |  shortcut answers (no model call) ----+
   |                                 |  register turn in broker              |
   |<--- sources + turn id ----------|  start worker (detached context)      |
   |                                 |                                       |
   |  GET stream (Last-Event-ID)     |        Worker (one per turn)          |
   |-------------------------------->|          call language model -------------> Language model
   |                                 |          tokens -> citation filter    |
   |<=== SSE: token, token, done ====|<-------  append to event log (seq 1..n)
   |                                 |          save finished turn ---------------> History store
   |  drop connection                |
   |  reconnect from last seq ======>|  replay log after seq, then go live
   |  POST cancel ------------------>|  stop worker; keep and save partial answer
```

Patterns used:

- **Rewrite-Retrieve-Read:** follow-up questions are rewritten into standalone
  search queries before retrieval, then the answer is read from the found text.
- **Background worker with a publish/subscribe event log:** the worker is the
  only publisher; any number of connections subscribe. Each event has a
  sequence number, so a reconnecting browser resumes with `Last-Event-ID`
  instead of losing text. A subscriber that falls behind is closed and replays.
- **Ports and adapters (hexagonal):** the chat service depends on small
  interfaces for search, generation and history. Qdrant, the language model
  server and HTTP are adapters behind them.
- **Optimistic concurrency:** editing or deleting a conversation while a turn
  is starting or running is detected with a version token, and the turn stops
  instead of writing into changed history.

## Evaluation

[Retrieval checks](../eval/README.md) measure how often the expected passages
appear and how high they rank. [Routing cases](../eval/routing.md) cover direct
answers, document searches, follow-ups and missing evidence. Optional Ragas
scoring checks generated answers against cited evidence and reference answers.

Compare runs on the same corpus and check completion rates before interpreting
scores. Use [Locust](../benchmark/README.md) for latency and throughput.

## References

- [RRF paper](https://plg.uwaterloo.ca/~gvcormac/cormacksigir09-rrf.pdf).
- [Qdrant: Combining search methods](https://qdrant.tech/documentation/search/hybrid-queries/).
- [Query rewriting paper](https://arxiv.org/abs/2305.14283).
- [Ragas: Scoring methods](https://docs.ragas.io/en/stable/concepts/metrics/available_metrics/).
- [Locust: Performance testing](https://docs.locust.io/en/stable/what-is-locust.html).
