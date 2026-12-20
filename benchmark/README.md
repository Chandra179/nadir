# API benchmarks with Locust

Use a [local](../README.md) or [Compose](../deploy/compose/README.md) staging
API with separate document, cache and history collections. Hosted inference
consumes quota. **Uploads stay in the index** under a new filename on each run.

## Setup and commands

From the repository root, use Python 3.12 and a query that matches your index.

```sh
python3.12 -m venv .local/benchmark/venv
.local/benchmark/venv/bin/python -m pip install -r benchmark/requirements.txt
host=http://127.0.0.1:8200
make benchmark ARGS="--host $host --query 'Explain the indexed design' --run-time 10s"
make benchmark-ui ARGS="--host $host --query 'Explain the indexed design'"
```

The API must pass `/api/v1/ready`. Headless runs default to one user, 60 seconds,
top five results and a 120-second workflow timeout. Set `--users`, `--spawn-rate`,
`--run-time`, `--top-k` and `--timeout` as needed. The UI runs at
[localhost:8089](http://127.0.0.1:8089). Stop the run and exit to save reports.

## Workloads

Choose `--workload` and provide `--query` for every workload except upload.

| Workload | What it measures |
| --- | --- |
| `retrieval` (default) | Search without answer generation |
| `chat` | A complete answer, including any stream |
| `mixed` | Alternating retrieval and chat |
| `general` | General question with documents indexed |
| `empty` | Generated response with an empty index |
| `cache` | Repeated search until a semantic cache hit |
| `followup` | History persistence and a rewritten `--follow-up` question |
| `upload` | Multipart upload and indexing of `--upload-file` |

Only `cache` uses the semantic cache. For routing comparisons see
[adaptive chat evaluation](../eval/routing.md).

## Measurements and reports

Each run writes local reports under `.local/benchmark/`. Use `--output-dir` to
choose a new directory. Reports can include sensitive input text.

- Use `runs[].summary.completed_workflows_per_second` in
  [report.json](../eval/README.md#shared-result-format) for throughput.
  Locust's aggregate mixes HTTP requests, workflows and token timing.
- Use the CSV or HTML `WORKFLOW` rows for latency percentiles. `TTFT` measures
  time from the generating POST to the first nonempty token of a successful
  streamed answer. Immediate answers have no TTFT sample.
- Check failures and `runs[].summary.server_operations` for server timing.
  These metrics include other work running on the same API process.

The runner cancels unfinished turns and deletes sessions it created.
Run the stub API tests with local socket access.

```sh
.local/benchmark/venv/bin/python -m unittest discover -s benchmark/tests
```
