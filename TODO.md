# Adaptive chat release checklist

Keep `CHAT_ADAPTIVE=false` for signed-in workspaces until staging results have been reviewed. Guests always use adaptive chat.
See the [test commands](eval/routing.md#hosted-evaluation) and [routing decision](docs/adr/0039-adaptive-chat.md).

## Staging comparison

- [ ] Record the commit, model versions, corpus hashes, history limits and cache state. Run the same build with adaptive chat off and on, restarting between runs. Use isolated document, cache and history collections.
- [ ] Replay all [100 prompts](eval/routing_cases.tsv) with their seed conversations. Run the five empty cases on a clean index and the other 95 against [Atlas and Orbit](eval/routing_corpus). Save both sets of answers, routes and errors.
- [ ] Confirm zero document searches on an empty index. Check that greetings and general questions receive direct answers and file requests prompt for an upload. Simulate an inventory outage and verify an explicit error.
- [ ] Verify required-search recall ≥98% (at least 51/52) and unnecessary retrieval ≤5% (at most 2/48). Inspect implicit follow-ups, topic switches, clarification and bilingual cases. Require complete runs with zero errors.
- [ ] Review source support for each answer. Require ≥95% correct citations (at least 40/42) and ≥95% correct abstention (10/10). Compare against the baseline and investigate regressions. [Ragas](eval/README.md) is optional.
- [ ] Test two accounts with distinct private files. Confirm zero leakage through search, cache, history, citations and stream replay. Verify attachment and filter restrictions.

## Streaming and performance

- [ ] Reproduce missed subscriptions between POST and the first SSE connection. The local unpaced run missed 25/72,000 turns on 206f5aa, 125/72,000 with the new flag off and 146/72,000 with it on. A paced repeat missed 0/18,000. Check retention at 64 turns, delayed connections and burst traffic.
- [ ] Verify reconnect with Last-Event-ID, slow clients, cancellation during routing and generation, edit, retry and reload. Check for missing or duplicated metadata, text and citations. Confirm older conversations still render.
- [ ] Run [Locust](benchmark/README.md) for empty, general, document and follow-up workloads at 1, 2 and 4 users for two minutes each, then 8 users for one minute if quota permits. Compare p50/p95 first-token and completion latency, throughput, errors, rate limits, peak RSS, CPU, token usage and cost. Count absent answers separately.
- [ ] Restart staging with the flag off and verify rollback, retrieval-only requests and saved sessions. Share the paired results and outstanding risks before deciding on production enablement.
