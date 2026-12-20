# Evaluate Nadir

Use Python 3.12 from the repository root. The core evaluator needs HTTPX and
httpx-sse. Ragas is optional.

```sh
python3.12 -m venv .local/eval/venv
. .local/eval/venv/bin/activate
python -m pip install -r eval/requirements.lock
python -m eval retrieval --validate
python -m eval validate
python -m unittest discover -s eval/tests
```

## Reviewed questions

Edit [questions.json](golden/questions.json) by hand. Keep IDs stable. Each row
has a question, kind, review flag and relevant passages. Each snippet must
match once in its [source](samples) after whitespace and Markdown normalization.
Use empty evidence for unanswerable questions. Add a `reference` for answer
scoring. Retrieval reports reviewed cases separately. Answer collection selects
only reviewed rows with references.

Use an isolated staging API indexed with exactly the Markdown files in
`eval/samples`. The evaluator verifies filenames and SHA-256 hashes before
querying. Reimport changed files. Override both `--dataset` and `--samples-dir`
for another corpus. Standalone answer sets with `user_input`, `reference` and
optional `id` remain supported without fixture verification.

## Retrieval

```sh
host=http://127.0.0.1:8200
python -m eval retrieval --host "$host" --output-dir .local/baseline
# After changing retrieval settings
python -m eval retrieval --host "$host" --baseline .local/baseline/report.json
```

`make eval ARGS="--host $host"` runs the same retrieval check. It bypasses
cache and answer generation. Embeddings and enabled reranking can incur costs.
The default depth is five. Use `--probe-top-k 50` to investigate misses.

- Hit rate measures questions with at least one expected passage in the top k.
- Recall averages the fraction of expected passages found per question.
- MRR averages reciprocal first-hit ranks. Misses score zero.
- Unanswerable questions report search scores only. Check abstention with
  [routing cases](routing.md).

The baseline must match the dataset, corpus hashes and depth. Negative changes
in reviewed metrics are flagged for investigation. The coverage check requires
at least 30 reviewed answerable cases and zero execution errors. Compare
the actual metrics to assess improvement.

## Answer collection and optional Ragas scoring

```sh
python -m eval collect --host "$host" --output-dir .local/answers
# Optional, requires a judge credential
python -m pip install -r eval/requirements-ragas.lock
RAGAS_DO_NOT_TRACK=true python -m eval score --capture .local/answers/capture.json
```

`make eval-ragas ARGS="--host $host"` combines collection and scoring. Scoring
sends answers, references and evidence to the judge. The default uses Groq
`openai/gpt-oss-120b` with `GROQ_API_KEY`. Override with `--judge-base-url`,
`--judge-model` and `--judge-api-key-env`. Use a judge independent of the answer model.

Faithfulness checks the evidence admitted to the prompt. Factual correctness
compares claims with the reference using F1. Add `--context-metrics` for judged
precision and recall over retrieved passages. These extra checks consume quota.

## Shared result format

Retrieval and answer runs write [report.json](run-report-contract.json) under
`.local/evaluation/` or a new `--output-dir`. Collection saves `capture.json`.
Scoring reads it unchanged and writes `scores.csv`. Check completion, scored
coverage and `fully_scored` before comparing means. Failed or undefined scores
are excluded from means. Execution errors exit nonzero.

Use [Locust](../benchmark/README.md) for performance.
