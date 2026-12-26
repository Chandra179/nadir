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

The optional scorer builds Pillow from a SHA-256 pinned [upstream fix](https://github.com/python-pillow/Pillow/commit/f1d7ae17507a9131ee5f7599dd045a6ef4d40e08)
for [GHSA-rr9w-vmjp-9cg9](https://github.com/advisories/GHSA-rr9w-vmjp-9cg9).
Install a C compiler and Python, JPEG and zlib development headers first.
The policy runner only needs the core dependencies.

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

## Multi-turn document checks

Upload both [conversation fixtures](conversation_corpus) unchanged to an isolated
staging workspace with history enabled. Each synthetic paper cites the other as a
distractor. Use a fresh index for each enrichment setting. Do not reuse a
collection indexed before changing enrichment, even if its source hashes match.

Run these commands from the repository root with the evaluation environment active.

```sh
host=http://127.0.0.1:8200
mkdir -p .local/conversation
# First use RERANKER_ENABLED=false and CONTEXTUAL_ENABLED=false.
python -m eval.conversation --host "$host" --output .local/conversation/base.json
# Restart with RERANKER_ENABLED=true on the same corpus.
python -m eval.conversation --host "$host" --baseline .local/conversation/base.json --output .local/conversation/ranked.json
# Restart with both flags true and upload the fixtures into a fresh collection.
python -m eval.conversation --host "$host" --baseline .local/conversation/ranked.json --output .local/conversation/enriched.json
```

Use `--delay 16` to pause 16 seconds between turns on rate-limited accounts.
The runner checks inventory hashes, sends six generated requests in a single
session using the server's default retrieval depth, waits for history between
turns, bypasses the search cache and removes the test session. Only the first
and fourth requests attach a file. Inference, reranking and enrichment may
incur charges. The readiness probes report enabled services but cannot prove
that a specific call succeeded or a stored chunk was enriched.

A completed run writes its report even when a check fails and returns nonzero
on failures. Compare changed checks and total request latency across runs.
The checks look for expected terms, admitted evidence, inline citation numbers
and file version scope. Review answers and citations manually for claim accuracy,
including whether verification actually corrected any previous mistake.
A passing keyword check alone cannot establish correctness. Repeat on larger
representative documents before drawing performance conclusions.

## Company policy regression test

In a fresh staging workspace with history, upload only the two unchanged
Markdown files in [policy_corpus](policy_corpus). Use the core evaluation
environment from the repository root.

```sh
.local/eval/venv/bin/python -m eval.policy --host http://127.0.0.1:8200 --delay 16
```

The runner verifies the inventory before use and cleans up its own session.
It exercises a current deadline, a challenge, a switch to a retired version,
a comparison, a correction of a false premise and a request for an undocumented
phone number. Each JSON line includes the reply, available retry information,
and failed checks. A failed check produces a nonzero exit.

The final record separates two measurements. Retrieval recall counts the
expected deadline and file version pairs found in raw results, excluding the
unanswerable step. Citation accuracy counts matching source versions and
duration strings per inline reference in sentences containing a deadline.
It is null if there are no such references. Missing citations fail separately.
Manually review the authority decision and exact claim alignment, especially
if a sentence mentions two deadlines. Add `--verify` to collect the server's
claim diagnostics for each saved answer. This checks the response contract
and prints verdicts without using the server's verdict as a gold label.

On a staging server with guest access enabled, run the isolation probe separately.

```sh
.local/eval/venv/bin/python -m eval.policy --host http://127.0.0.1:8200 --guest-isolation
```

It creates two temporary guests, uploads only the synthetic current policy to
one, and checks the other cannot see its document, conversation or retrieval
results. This uses hosted inference and deletes both guests afterward.
Run signed-in account isolation tests separately before sharing company data.
