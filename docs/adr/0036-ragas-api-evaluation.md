# 0036 — API evaluation

Evaluate through the public API so tests cover the deployed retrieval and generation paths. Maintain questions, evidence and optional reference answers in one reviewed dataset. Score retrieval directly. Capture answers once so optional Ragas scoring can reuse them without calling Nadir again.

Compare changes on the same corpus and questions in isolated collections. Use Locust separately for latency and throughput.

See [quality evaluation](../../eval/README.md) and [load testing](../../benchmark/README.md).
