"""Deterministic retrieval scoring against a reviewed golden set.

No generation and no judge model: each question is sent to the API with
``generate: false`` and every returned chunk is compared with the source
passages the golden set says must come back. Labels anchor on a verbatim
snippet and a file name, never a chunk ID, so re-chunking cannot invalidate
them.
"""

import asyncio
from collections import Counter
import json
from pathlib import Path, PurePosixPath

from eval.api import ApiClient
from eval.report import now
from eval.dataset import KINDS, check_sources, corpus_hashes, load_golden, normalize, verify_corpus


CUTOFFS = (1, 3, 5, 10)
MIN_REVIEWED = 30


def ranked(turn):
    chunks = turn.get("results") or []
    if not isinstance(chunks, list) or not all(isinstance(x, dict) and isinstance(x.get("text"), str)
                                                and isinstance(x.get("file_path"), str) for x in chunks):
        raise ValueError("turn response has invalid results")
    return sorted(chunks, key=lambda x: x.get("retrieval_rank", 0))


def match_rank(results, rel):
    """1-based position of the first chunk that holds the snippet, or None."""
    snippet = normalize(rel["snippet"])
    for position, chunk in enumerate(results, 1):
        if PurePosixPath(chunk["file_path"]).name == rel["file"] and snippet in normalize(chunk["text"]):
            return position
    return None


def score_question(row, results, top_k=10):
    cutoffs = [k for k in CUTOFFS if k <= top_k]
    results = results[:top_k]
    files = [PurePosixPath(x["file_path"]).name for x in results]
    per_file = Counter(files)
    entry = {"id": row["id"], "kind": row["kind"], "reviewed": row["reviewed"], "status": "completed",
             "returned": len(results), "distinct_files": len(per_file),
             "max_chunks_per_file": max(per_file.values(), default=0)}
    if not row["relevant"]:
        entry["top_score"] = results[0].get("score") if results else None
        return entry
    ranks = [match_rank(results, rel) for rel in row["relevant"]]
    found = [rank for rank in ranks if rank is not None]
    first = min(found) if found else None
    entry.update(ranks=ranks, first_rank=first,
                 hit={k: first is not None and first <= k for k in cutoffs},
                 recall={k: sum(rank is not None and rank <= k for rank in ranks) / len(ranks) for k in cutoffs})
    if row["distractor_files"]:
        distractor = next((i for i, name in enumerate(files, 1) if name in row["distractor_files"]), None)
        entry["distractor_rank"] = distractor
        entry["distractor_first"] = distractor is not None and (first is None or distractor < first)
    return entry


def mean(values):
    values = list(values)
    return sum(values) / len(values) if values else None


def aggregate(entries, top_k=10):
    done = [e for e in entries if e["status"] == "completed"]
    answerable = [e for e in done if "ranks" in e]
    unanswerable = [e for e in done if "ranks" not in e]
    out = {"questions": len(entries), "failed": len(entries) - len(done), "answerable": len(answerable),
           "unanswerable": len(unanswerable)}
    out["completion_rate"] = len(done) / len(entries) if entries else None
    if answerable:
        out["hit_rate"] = {str(k): mean(e["hit"][k] for e in answerable) for k in CUTOFFS if k <= top_k}
        out["recall"] = {str(k): mean(e["recall"][k] for e in answerable) for k in CUTOFFS if k <= top_k}
        out["mrr"] = mean(1 / e["first_rank"] if e["first_rank"] else 0 for e in answerable)
    distractors = [e for e in answerable if "distractor_first" in e]
    if distractors:
        out["distractor_first_rate"] = mean(e["distractor_first"] for e in distractors)
    if done:
        out["result_shape"] = {"mean_returned": mean(e["returned"] for e in done),
                               "mean_distinct_files": mean(e["distinct_files"] for e in done),
                               "mean_max_chunks_per_file": mean(e["max_chunks_per_file"] for e in done)}
    scores = [e["top_score"] for e in unanswerable if isinstance(e.get("top_score"), (int, float))]
    if scores:
        out["unanswerable_top_score"] = {"mean": mean(scores), "max": max(scores)}
    return out


def summarize(entries, top_k):
    reviewed = [e for e in entries if e["reviewed"]]
    reviewed_answerable = sum("ranks" in e for e in reviewed if e["status"] == "completed")
    return {"top_k": top_k, "overall": aggregate(entries, top_k), "reviewed": aggregate(reviewed, top_k),
            "by_kind": {kind: aggregate([e for e in entries if e["kind"] == kind], top_k) for kind in KINDS},
            "gate": {"reviewed_answerable": reviewed_answerable, "minimum": MIN_REVIEWED,
                     "gate_quality": reviewed_answerable >= MIN_REVIEWED and all(e["status"] == "completed" for e in entries)}}


async def collect(run, rows, snapshot, host, top_k, timeout, probe_top_k, *, api_factory=ApiClient):
    api = api_factory(host, timeout)
    entries = run.record["results"]["questions"]
    run.record["provenance"]["dataset"] = snapshot
    run.record["inputs"]["planned"] = len(rows)
    try:
        provenance = await api.provenance()
        run.record["provenance"]["api"] = provenance
        verify_corpus(provenance, snapshot["corpus"])
        for row in rows:
            try:
                async with asyncio.timeout(timeout):
                    turn = await api.request("POST", "/api/v1/turns", json={
                        "query": row["question"], "top_k": top_k, "generate": False, "skip_cache": True})
                    if turn.get("from_cache"):
                        raise ValueError("API returned a cache hit despite skip_cache")
                    entry = score_question(row, ranked(turn), top_k)
                    unfound = [rel for rel, rank in zip(row["relevant"], entry.get("ranks", [])) if rank is None]
                    if unfound and probe_top_k > top_k:
                        # Separates "ranked too low" from "never retrieved", which often
                        # means the label itself is wrong (for example a snippet that
                        # straddles a chunk boundary).
                        deep = ranked(await api.request("POST", "/api/v1/turns", json={
                            "query": row["question"], "top_k": probe_top_k, "generate": False, "skip_cache": True}))
                        entry["probe"] = {"top_k": probe_top_k, "ranks": [match_rank(deep, rel) for rel in row["relevant"]]}
                    entries.append(entry)
            except Exception as error:
                message = f"{row['id']}: {type(error).__name__}: {error}"
                run.record["errors"].append(message)
                entries.append({"id": row["id"], "kind": row["kind"], "reviewed": row["reviewed"],
                                "status": "failed", "error": message})
            run.save()
    finally:
        try:
            run.record["errors"].extend(await api.cleanup())
        finally:
            await api.close()


def compare(baseline, snapshot, summary):
    previous = json.loads(Path(baseline).read_text())["runs"][0]
    prior = previous["provenance"].get("dataset", {})
    if (previous["run_type"] != "retrieval" or previous["status"] != "completed"
            or previous["summary"].get("top_k") != summary["top_k"]
            or any(prior.get(k) != snapshot[k] for k in ("sha256", "corpus"))):
        raise ValueError("baseline must be a completed retrieval run with identical dataset, corpus and top_k")
    before, after = previous["summary"]["reviewed"], summary["reviewed"]
    if not before.get("answerable") or not after.get("answerable"):
        raise ValueError("comparison needs reviewed answerable questions")
    delta = {"mrr": after["mrr"] - before["mrr"]}
    for metric in ("hit_rate", "recall"):
        for k, value in after[metric].items():
            delta[f"{metric}@{k}"] = value - before[metric][k]
    return {"baseline_run": previous["run_id"], "delta": delta,
            "regressions": [key for key, change in delta.items() if change < 0]}


def finish(run, top_k, interrupted, baseline=None):
    entries = run.record["results"]["questions"]
    run.record["summary"] = summarize(entries, top_k)
    planned = run.record["inputs"].get("planned", len(entries))
    run.record["summary"]["planned"] = planned
    run.record["summary"]["pending"] = planned - len(entries)
    run.record["summary"]["completion_rate"] = sum(e["status"] == "completed" for e in entries) / planned if planned else None
    probed = [e for e in entries if "probe" in e]
    run.record["summary"]["never_retrieved"] = sorted(
        e["id"] for e in probed if any(rank is None for rank in e["probe"]["ranks"]))
    if interrupted or run.record["errors"] or planned != len(entries):
        run.record["summary"]["gate"]["gate_quality"] = False
    elif baseline:
        try:
            summary = run.record["summary"]
            summary["comparison"] = compare(baseline, run.record["provenance"]["dataset"], summary)
        except (OSError, KeyError, ValueError, IndexError, TypeError, AttributeError) as error:
            summary["gate"]["gate_quality"] = False
            run.record["errors"].append(f"invalid baseline: {error}")
    run.finish(interrupted)


def run_command(options, run_factory):
    """Entry point for ``python -m eval retrieval``; returns a process exit code."""
    rows, snapshot = load_golden(options.golden)
    problems = check_sources(rows, options.samples_dir)
    reviewed = sum(row["reviewed"] for row in rows)
    if options.validate or problems:
        for problem in problems:
            print(f"label problem: {problem}")
        print(f"Golden set: {len(rows)} items, {reviewed} reviewed, {len(problems)} label problems")
        return 1 if problems else 0
    if not options.host:
        raise ValueError("--host is required unless --validate is given")
    snapshot["corpus"] = corpus_hashes(options.samples_dir)
    inputs = {k: str(v) if isinstance(v, Path) else v for k, v in vars(options).items() if k != "output_dir"}
    run = run_factory("retrieval", inputs, options.output_dir)
    run.record["provenance"]["scorer"] = {"started_at": now(), "cache": "skipped", "generation": "disabled"}
    run.record["results"] = {"questions": []}
    interrupted = False
    try:
        asyncio.run(collect(run, rows, snapshot, options.host, options.top_k, options.timeout, options.probe_top_k))
    except (asyncio.CancelledError, KeyboardInterrupt):
        interrupted = True
        run.record["errors"].append("retrieval scoring interrupted")
    except Exception as error:
        run.record["errors"].append(f"{type(error).__name__}: {error}")
    finish(run, options.top_k, interrupted, options.baseline)
    summary = run.record["summary"]
    overall = summary["reviewed"]
    print(json.dumps({"reviewed": overall, "completion_rate": summary["completion_rate"],
                      "comparison": summary.get("comparison"), "gate": summary["gate"],
                      "errors": len(run.record["errors"])}, indent=2))
    return 130 if interrupted else 1 if run.record["errors"] else 0
