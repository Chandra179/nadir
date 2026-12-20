# Adaptive chat evaluation

Compare the same build with `CHAT_ADAPTIVE` off and on. Restart after each change. See [routing behavior](../docs/adr/0039-adaptive-chat.md).

Use differences in `/debug/metrics` counters over a single run. `chat_route` counts decisions by outcome, `chat_decision` measures time to a direct answer or tool request, and `chat_completion` counts attempted decision and grounded calls. `chat_tokens` counts input and output tokens where the streaming provider reports them. Missing usage means unknown cost. These counts exclude the legacy rewrite model and embedding usage. Use provider billing records for the full cost comparison. No prompt or filename is a metric label.

## Hosted evaluation

Follow the [evaluation setup](README.md) and [Locust setup](../benchmark/README.md). Use isolated single-user staging collections for documents, cache and history. Use an empty instance and an otherwise identical instance containing only the two files from [routing_corpus](routing_corpus). Upload them under their original filenames. Use the same hosted models, corpus hashes and history settings in both modes. The runner records outputs locally and deletes only sessions it starts.

```sh
mkdir -p .local/routing
# Run each pair twice, first with the flag off, then on. Change tag with the server configuration.
tag=baseline
.local/eval/venv/bin/python -m eval.routing --host http://127.0.0.1:8200 --workspace empty --output .local/routing/$tag-empty.json
.local/eval/venv/bin/python -m eval.routing --host http://127.0.0.1:8201 --workspace indexed --output .local/routing/$tag-indexed.json
.local/eval/venv/bin/python -m eval.routing --score .local/routing/$tag-empty.json .local/routing/$tag-indexed.json
```

The 100 labeled cases include follow-ups and topic changes. For missing evidence, set `abstained` in the saved report to true only if the reply explicitly states the missing detail without guessing. Set `citations_correct` for answerable document cases after verifying each claim against the source. Set `task_success` for each response after checking whether it satisfied the request. Leave unknown judgments null and rerun scoring.

A `no_match` counts as a search attempt. An empty reply fails abstention and an answer without cited evidence fails citation review. Precision and recall describe completed requests. `required_search_success` includes failed requests in the required-search denominator. Check `completion_rate`, `errors`, `unreviewed` and `tasks_unreviewed` before comparing runs.

For load tests use the Linux API process ID for the target instance. The sampler runs beside Locust and samples RSS every 200 ms. Use a fresh output path per run.

```sh
python3 -m benchmark.process "$API_PID" .local/routing/$tag-general.json -- make benchmark ARGS="--host http://127.0.0.1:8201 --workload general --query 'Explain Docker' --users 1 --run-time 30s"
```

Repeat with `empty` on the empty API, `chat` with a handbook question, and `followup` with a related second question. The legacy empty workload can return no answer and is counted as a chat failure. Report the failure and leave TTFT undefined. Run 1, 2 and 4 users for two minutes each and 8 users for one minute if quota allows. Compare TTFT, workflow p50/p95, throughput, errors, CPU, sampled RSS, actual usage and answer quality with the same inputs. Record provider rate limits separately.

Track remaining tests in the [release checklist](../TODO.md). Before enabling production, verify zero cross-workspace disclosure, no empty-index document searches, required retrieval recall of at least 98%, unnecessary retrieval at most 5%, correct abstention and citation correctness at least 95%, and no material regression on existing grounded questions. Expand the held-out sample before making accuracy guarantees.
