"""Collect paired routing fixtures and score observed searches independently of answer quality."""
import argparse
import asyncio
import csv
import json
from pathlib import Path
import time
from urllib.parse import quote

import httpx

from eval.dataset import corpus_hashes, verify_corpus


def cases():
    with Path(__file__).with_name("routing_cases.tsv").open(encoding="utf8") as f:
        return list(csv.DictReader(f, delimiter="\t"))


def score(rows):
    def ratio(n, d):
        return n / d if d else None

    tp = fp = tn = fn = errors = required = correct = 0
    missing, citations, tasks = [], [], []
    for row in rows:
        expected = row["mode"] == "document"
        required += expected
        if "error" in row:
            errors += 1
            tasks.append(False)
            continue
        tasks.append(row.get("task_success") if row.get("answer", "").strip() else False)
        mode = row["observed"]
        searched = mode in ("document", "no_match")
        tp += expected and searched
        fn += expected and not searched
        fp += not expected and searched
        tn += not expected and not searched
        correct += mode == row["mode"]
        if row["category"] == "missing":
            missing.append(row.get("abstained") if row.get("answer", "").strip() else False)
        elif expected:
            evidence = mode == "document" and row.get("answer") and row.get("citations")
            citations.append(row.get("citations_correct") if evidence else False)

    def reviewed(values):
        if any(v is not None and type(v) is not bool for v in values):
            raise ValueError("review labels must be true, false or null")
        return ratio(values.count(True), len(values) - values.count(None))

    return {
        "questions": len(rows), "errors": errors, "completion_rate": ratio(len(rows) - errors, len(rows)),
        "tp": tp, "fp": fp, "tn": tn, "fn": fn,
        "precision": ratio(tp, tp + fp), "recall": ratio(tp, tp + fn),
        "required_search_success": ratio(tp, required),
        "unnecessary_retrieval": ratio(fp, fp + tn), "mode_accuracy": ratio(correct, len(rows)),
        "task_success": reviewed(tasks), "tasks_unreviewed": tasks.count(None),
        "abstention": reviewed(missing), "citation_correctness": reviewed(citations),
        "abstention_reviewed": len(missing) - missing.count(None),
        "citations_reviewed": len(citations) - citations.count(None),
        "unreviewed": missing.count(None) + citations.count(None),
    }


async def wait_saved(client, session, query):
    if not session:
        raise ValueError("follow-up requires history")
    async with asyncio.timeout(15):
        while True:
            detail = await client.request("GET", "/api/v1/sessions/" + quote(session, safe=""), allowed=(200, 404))
            if any(t["query"] == query for t in detail.get("turns", [])):
                return
            await asyncio.sleep(.1)


async def collect(args):
    from eval.api import ApiClient, CollectionError

    client = ApiClient(args.host)
    try:
        provenance = await client.provenance()
        empty = args.workspace == "empty"
        verify_corpus(provenance, {} if empty else corpus_hashes(Path(__file__).with_name("routing_corpus")))
        rows = []
        for case in cases():
            if (case["category"] == "empty") != empty:
                continue
            row = dict(case)
            session = ""
            try:
                if case["seed"]:
                    seed, _ = await client.turn(case["seed"], 5, allow_empty=True)
                    session = seed["session_id"]
                    await wait_saved(client, session, case["seed"])
                start = time.monotonic()
                turn, answer = await client.turn(case["query"], 5, session_id=session, allow_empty=True)
                # Legacy generated turns in these fixtures always search.
                mode = turn.get("answer_mode") or ("document" if turn["count"] else "no_match")
                row.update(observed=mode, answer=answer, task_success=None, citations=turn.get("citations", []),
                           latency_ms=round(1000 * (time.monotonic() - start), 2))
                if case["category"] == "missing":
                    row["abstained"] = None
                elif case["mode"] == "document":
                    row["citations_correct"] = None
            except (CollectionError, TimeoutError, httpx.HTTPError) as error:
                row["error"] = str(error)
            finally:
                errors = await client.cleanup()
                if errors:
                    raise RuntimeError(errors)
            rows.append(row)
        return {"provenance": provenance, "rows": rows}
    finally:
        await client.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host")
    parser.add_argument("--workspace", choices=["empty", "indexed"])
    parser.add_argument("--output", type=Path)
    parser.add_argument("--score", nargs="+", type=Path)
    args = parser.parse_args()
    if args.score:
        rows = [row for path in args.score for row in json.loads(path.read_text())["rows"]]
    else:
        if not (args.host and args.workspace and args.output) or args.output.exists():
            parser.error("supply --host --workspace and a new --output or use --score")
        report = asyncio.run(collect(args))
        with args.output.open("x") as f:
            json.dump(report, f, indent=2, ensure_ascii=False)
        rows = report["rows"]
    result = score(rows)
    print(json.dumps(result, indent=2))
    if result["errors"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
