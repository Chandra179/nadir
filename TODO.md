# Nadir roadmap

[Product direction and agent responsibilities](START.md)

## Before P0 — correctness and maintenance

- [x] Fix follow-up scope on file switches, distinguish question from actual searches and show only used citations as answer sources.
- [ ] Replace the optional Ragas Pillow source pin with a PyPI release fixing GHSA-rr9w-vmjp-9cg9 once available. The dashboard audit is clean.
- [ ] Keep the adaptive release checklist below as the gate for signed-in routing.

## P0 — trustworthy answers

- [x] Test policy lookup, conflicting revisions, absent facts, corrections and permission isolation in an evaluation harness. Track citation accuracy separately from retrieval recall.
- [x] Check each factual claim against its cited version. Flag unsupported statements, contradictory sources and ambiguous effective dates. Preserve page, section, table and figure references.
- [x] Track active file and subject across turns. Handle multilingual challenges, edited turns and deleted files. Test quota exhaustion and guest versus signed-in behavior.
- [x] Make each search observable with a bounded execution budget. Include cancellation, retry reason and attempt count.

- [x] Open inline citations in a version-checked text preview and highlight the passage. Fall back to a labeled excerpt for older uploads.

The [claim check](internal/edge/http/README.md) runs on demand at sentence granularity. The [policy evaluation](eval/README.md) covers synthetic documents and guest isolation. The production rollout checks below remain separate.

## P0.1 — correctness and reliability

- [ ] Check numbers, units, dates and contradictions against cited evidence. Reject a 45-minute claim when the source says 15 minutes and the quote contains only “minutes”.
- [ ] Parse Markdown when extracting claims. Keep numbered lists and abbreviations intact and ignore citation-like markers inside code.
- [ ] Identify saved answers by stable turn ID within the workspace and session so repeated answers can have different evidence.
- [ ] Invalidate cached and in-flight verification results when a source changes or disappears, even if the answer text stays the same.
- [ ] Allow manual reverification and distinguish insufficient evidence from provider errors, timeouts and quota limits.
- [ ] Resolve paraphrased and multilingual follow-ups against the active subject while respecting explicit file switches.
- [ ] Render claim formatting consistently and test citation highlighting across Markdown emphasis and line breaks.

## P0.2 — evaluation and scalability

Use the [adaptive chat release checklist](#adaptive-chat-release-checklist) for staging procedures and thresholds.

- [ ] Score answer correctness separately from retrieval and citation alignment. Fail comparisons that reverse which policy supersedes the other.
- [ ] Add adversarial verification tests for misleading quotes, conflicting revisions and unsupported claims. Report false positives and inconclusive checks separately.
- [ ] Replay all 100 routing prompts with adaptive chat off and on. Compare retrieval, citations and abstentions.
- [ ] Test isolation across two signed-in accounts and guests. Verify document revocation across search, cache, history, previews and stream replay.
- [ ] Reproduce missed stream subscriptions under burst traffic and verify reconnect, cancellation and replay without lost or duplicate events.
- [ ] Record baseline p50 and p95 latency, throughput, error rates, memory, CPU, token usage and cost per workload for comparison with P1.

## P1 — bounded research agent

- [ ] Add read-only tools behind typed Go interfaces. Split comparisons into scoped subquestions. Stop on adequate evidence, redundant results, deadline, cancellation or a cost ceiling.
- [ ] Compare answer quality, p95 latency and cost against P0. Persist resumable jobs and move stream state off process before adding API replicas.

## P2 — hierarchical document retrieval

- [ ] Index section summaries with links to original pages and table cells. Compare chapter and whole-document retrieval against flat search. Recompute only changed sections and purge deleted versions.

## P3 — connected enterprise knowledge

- [ ] Add tenant membership, group permissions and source ACL refresh before sharing. Test revocation across caches, history, replay and exports.
- [ ] Pilot a read-only connector with incremental sync, deletion propagation and audit records. Add MCP adapters behind permission checks.
- [ ] Benchmark GraphRAG only on cross-document questions that still fail. Measure indexing costs and verify source-level access throughout traversal.

## Adaptive chat release checklist

Keep `CHAT_ADAPTIVE=false` for signed-in workspaces until staging results have been reviewed. Guests always use adaptive chat.
See the [test commands](eval/routing.md#hosted-evaluation) and [routing decision](docs/adr/0039-adaptive-chat.md).

### Staging comparison

- [ ] Record the commit, model versions, corpus hashes, history limits and cache state. Run the same build with adaptive chat off and on, restarting between runs. Use isolated document, cache and history collections.
- [ ] Replay all [100 prompts](eval/routing_cases.tsv) with their seed conversations. Run the five empty cases on a clean index and the other 95 against [Atlas and Orbit](eval/routing_corpus). Save both sets of answers, routes and errors.
- [ ] Confirm zero document searches on an empty index. Check that greetings and general questions receive direct answers and file requests prompt for an upload. Simulate an inventory outage and verify an explicit error.
- [ ] Verify required-search recall ≥98% (at least 51/52) and unnecessary retrieval ≤5% (at most 2/48). Inspect implicit follow-ups, topic switches, clarification and bilingual cases. Require complete runs with zero errors.
- [ ] Review source support for each answer. Require ≥95% correct citations (at least 40/42) and ≥95% correct abstention (10/10). Compare against the baseline and investigate regressions. [Ragas](eval/README.md) is optional.
- [ ] Test two accounts with distinct private files. Confirm zero leakage through search, cache, history, citations and stream replay. Verify attachment and filter restrictions.

### Streaming and performance

- [ ] Reproduce missed subscriptions between POST and the first SSE connection. The local unpaced run missed 25/72,000 turns on 206f5aa, 125/72,000 with the new flag off and 146/72,000 with it on. A paced repeat missed 0/18,000. Check retention at 64 turns, delayed connections and burst traffic.
- [ ] Verify reconnect with Last-Event-ID, slow clients, cancellation during routing and generation, edit, retry and reload. Check for missing or duplicated metadata, text and citations. Confirm older conversations still render.
- [ ] Run [Locust](benchmark/README.md) for empty, general, document and follow-up workloads at 1, 2 and 4 users for two minutes each, then 8 users for one minute if quota permits. Compare p50/p95 first-token and completion latency, throughput, errors, rate limits, peak RSS, CPU, token usage and cost. Count absent answers separately.
- [ ] Restart staging with the flag off and verify rollback, retrieval-only requests and saved sessions. Share the paired results and outstanding risks before deciding on production enablement.
