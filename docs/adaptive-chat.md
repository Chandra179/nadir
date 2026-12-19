# Adaptive chat v1

Set `CHAT_ADAPTIVE=true` on a staging API and restart it. The shipped default is false. Roll back by setting it to false and restarting. No schema migration or reindex is needed. Existing sessions can contain both kinds of turn.

## Behavior

- Generated turns check for one active point in the current workspace. An empty index disables the search tool. Inventory failures are reported separately.
- An explicit filter or current attachment restricts retrieval. Otherwise the chat model receives recent history and may request a single standalone search. A direct reply streams immediately after any control prefix. The model can request clarification or an upload. These choices depend on the hosted model and need evaluation.
- The search path uses the existing ranking, context budget, reference checks and citation handling. Retrieved content is the sole source for grounded claims. The answer prompt asks the model to identify unsupported details. There is no separate inference call to verify entailment.
- No tools are offered during grounded generation. Retrieval-only requests and the live-system limitation continue to work.
- The default history length is two prior successful exchanges. Use `REWRITE_TURNS` to compare 2, 4 and 6 in a standalone evaluation instance. The tool request uses the existing local context budget.

## API and telemetry

When routing is enabled, a generated turn can return `answer_mode=pending` and a stream URL before retrieval. Merge the SSE `metadata` event's `answer_mode`, `results`, `count`, `citations`, `rewritten_query`, `elapsed_ms` and `from_cache` into the live turn. Keep the original session, attachments and stream identity. The event shares the replay sequence with tokens. Modes include `general`, `document`, `no_match`, `upload` and `clarify`. History also recognizes cancellation during routing. Older turns omit the field.

Use differences in `/debug/metrics` counters over a single run. `chat_route` counts decisions by outcome, `chat_decision` measures time to a direct answer or tool request, and `chat_completion` counts attempted decision and grounded calls. `chat_tokens` counts input and output tokens where the streaming provider reports them. Missing usage means unknown cost. These counts exclude the legacy rewrite model and embedding usage. Use provider billing records for the full cost comparison. No prompt or filename is a metric label.

The subscriber queue now holds its replay backlog plus up to 512 live events. The existing bounded replay log retains the full configured window. A client that falls behind resumes from Last-Event-ID.

## Local comparison

These synthetic Go measurements use fake providers, two Go execution threads and three runs of 2,000 turns per scenario. The two modes share one code revision. The table shows median run means and allocated bytes per turn. It excludes actual network, inference and database latency.

| Scenario | Default time | Adaptive time | Default bytes | Adaptive bytes |
|---|---:|---:|---:|---:|
| Empty index | 2.5 µs | 108 µs | 1,208 | 26,977 |
| General question with indexed files | 175 µs | 107 µs | 28,706 | 27,009 |
| Document question | 127 µs | 161 µs | 29,694 | 31,553 |

The empty baseline returns no answer. The adaptive fixture creates and streams a reply. Each process completed 18,000 turns. Linux reported peak RSS of 21.3 MiB for default and 14.4 MiB for adaptive, with 2.00 and 2.51 CPU seconds respectively. A single process pair is too noisy to infer RAM savings. Context preparation for 2, 4 and 6 synthetic exchanges averaged 44, 59 and 61 µs over 100 iterations each.

```sh
GOMAXPROCS=2 go test ./internal/core/conversation/chat -run '^$' -bench BenchmarkTurnPipeline -benchtime=2000x -count=3
GOMAXPROCS=2 go test ./internal/core/conversation/chat -run '^$' -bench BenchmarkRoutingContext -benchtime=100x
```

## Hosted evaluation

Follow the [evaluation setup](../eval/README.md) and [Locust setup](../benchmark/README.md). Use isolated single-user staging collections for documents, cache and history. Use an empty instance and an otherwise identical instance containing only the two files from [routing_corpus](../eval/routing_corpus). Upload them under their original filenames. Use the same hosted models, corpus hashes and history settings in both modes. The runner records outputs locally and deletes only sessions it starts.

```sh
mkdir -p .local/routing
# Run each pair twice, first with the flag off, then on. Change tag with the server configuration.
tag=baseline
.local/eval/venv/bin/python -m eval.routing --host http://127.0.0.1:8200 --workspace empty --output .local/routing/$tag-empty.json
.local/eval/venv/bin/python -m eval.routing --host http://127.0.0.1:8201 --workspace indexed --output .local/routing/$tag-indexed.json
python3 -m eval.routing --score .local/routing/$tag-empty.json .local/routing/$tag-indexed.json
```

The 100 labeled cases include follow-ups and topic changes. For missing evidence, set `abstained` in the saved report to true only if the reply explicitly states the missing detail without guessing. Set `citations_correct` for answerable document cases after verifying each claim against the source. Rerun scoring. Null scores indicate missing review. Examine errors separately. Do not treat a zero-result search as automatic proof of abstention.

For load tests use the Linux API process ID for the target instance. The sampler runs beside Locust and samples RSS every 200 ms. Use a fresh output path per run.

```sh
python3 -m benchmark.process "$API_PID" .local/routing/$tag-general.json -- make benchmark ARGS="--host http://127.0.0.1:8201 --workload general --query 'Explain Docker' --users 1 --run-time 30s"
```

Repeat with `empty` on the empty API, `chat` with a handbook question, and `followup` with a related second question. The legacy empty workload can return no answer and is counted as a chat failure. Report the failure and leave TTFT undefined. Run 1, 2 and 4 users for two minutes each and 8 users for one minute if quota allows. Compare TTFT, workflow p50/p95, throughput, errors, CPU, sampled RSS, actual usage and Ragas quality with the same inputs. Record provider rate limits separately.

Track remaining tests in the [release checklist](../TODO.md). Before enabling production, verify zero cross-workspace disclosure, no empty-index document searches, required retrieval recall of at least 98%, unnecessary retrieval at most 5%, correct abstention and citation correctness at least 95%, and no material regression on existing grounded questions. Expand the held-out sample before making accuracy guarantees.
