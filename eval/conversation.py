"""Check a single conversation against two papers that cite one another."""
import argparse
import asyncio
import json
from pathlib import Path
import re
import time

from eval.api import ApiClient
from eval.dataset import corpus_hashes, verify_corpus
from eval.routing import wait_saved


CORPUS = Path(__file__).with_name("conversation_corpus")
# Questions are unique so wait_saved cannot match an earlier request.
STEPS = (
    ("summary", "whats the docs about", "paper-a.md", True, "Flint", "seismic"),
    ("verify", "you sure?", "paper-a.md", False, "Flint", "seismic"),
    ("detail", "What is its release identifier?", "paper-a.md", False, "Amber", "Amber"),
    ("switch", "Summarize this paper.", "paper-b.md", True, "Quartz", "medical"),
    ("verify_switch", "Are you sure?", "paper-b.md", False, "Quartz", "medical"),
    ("detail_switch", "And its release identifier?", "paper-b.md", False, "Cobalt", "Cobalt"),
)


def checks(turn, answer, path, sha, expected, anchor):
    citations = turn.get("citations") or []
    used = {int(n) for group in re.findall(r"\[\s*(\d+(?:\s*,\s*\d+)*)\s*\]", answer)
            for n in group.split(",")}
    supporting = {c["number"] for c in citations
                  if anchor.casefold() in c["text"].casefold()
                  and c["file_path"] == path and c.get("source_sha") == sha}
    return {
        "answer_marker": bool(re.search(rf"\b{re.escape(expected)}\b", answer, re.I)),
        "evidence": bool(supporting),
        "cited_evidence": bool(used & supporting) and used <= {c["number"] for c in citations},
        "scope": bool(citations) and all(
            c["file_path"] == path and c.get("source_sha") == sha for c in citations),
    }


async def collect(client, delay=0):
    provenance = await client.provenance()
    hashes = corpus_hashes(CORPUS)
    verify_corpus(provenance, hashes)
    paths = {Path(d["file_path"]).name: d["file_path"]
             for d in provenance["corpus_inventory"]["documents"]}
    session = ""
    rows = []
    try:
        for name, query, file, attach, expected, anchor in STEPS:
            if rows and delay:
                await asyncio.sleep(delay)
            path = paths[file]
            start = time.monotonic()
            turn, answer = await client.turn(query, 0, session_id=session,
                                             attached_files=[path] if attach else [], allow_empty=True)
            latency = round(1000 * (time.monotonic() - start), 2)
            session = turn["session_id"]
            await wait_saved(client, session, query)
            rows.append(dict(name=name, query=query, file=file, answer=answer,
                             rewritten=turn.get("rewritten_query"), latency_ms=latency,
                             citations=turn.get("citations") or [],
                             checks=checks(turn, answer, path, hashes[file], expected, anchor)))
    finally:
        errors = await client.cleanup()
        if errors:
            raise RuntimeError(errors)
    return {"provenance": provenance, "rows": rows}


def summary(report):
    verify_corpus(report["provenance"], corpus_hashes(CORPUS))
    rows = report["rows"]
    if [(r["name"], r["query"], r["file"]) for r in rows] != [s[:3] for s in STEPS]:
        raise ValueError("conversation steps changed, rerun baseline")
    probes = report["provenance"]["readiness"]["checks"]
    return {
        "features": {k: probes[k]["details"] != "disabled" for k in ("reranker", "contextual_enrichment")},
        "turns": len(rows),
        "total_ms": round(sum(r["latency_ms"] for r in rows), 2),
        "failures": [f"{r['name']}.{key}" for r in rows for key, ok in r["checks"].items() if not ok],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", required=True)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--baseline", type=Path)
    parser.add_argument("--delay", type=float, default=0, help="seconds between turns for provider quotas")
    args = parser.parse_args()
    if args.output.exists():
        parser.error("use a new --output file")
    baseline = summary(json.loads(args.baseline.read_text())) if args.baseline else None

    async def run():
        client = ApiClient(args.host)
        try:
            return await collect(client, args.delay)
        finally:
            await client.close()

    report = asyncio.run(run())
    result = summary(report)
    if baseline:
        result["baseline"] = baseline
        result["regressions"] = sorted(set(result["failures"]) - set(baseline["failures"]))
        result["fixed"] = sorted(set(baseline["failures"]) - set(result["failures"]))
    with args.output.open("x", encoding="utf8") as f:
        json.dump(dict(report, summary=result), f, indent=2, ensure_ascii=False)
    print(json.dumps(result, indent=2))
    if result["failures"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
