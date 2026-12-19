"""Collect paired routing fixtures and score observed searches independently of answer quality."""
import argparse
import asyncio
import csv
import json
from pathlib import Path
import time
from urllib.parse import quote


def cases():
    with Path(__file__).with_name("routing_cases.tsv").open(encoding="utf8") as f:
        return list(csv.DictReader(f, delimiter="\t"))


def score(rows):
    def ratio(n, d):
        return n / d if d else None

    tp = fp = tn = fn = errors = 0
    missing, citations = [], []
    for row in rows:
        if "error" in row:
            errors += 1
            continue
        expected = row["mode"] == "document"
        observed = row["observed"] in ("document", "no_match")
        tp += expected and observed
        fn += expected and not observed
        fp += not expected and observed
        tn += not expected and not observed
        if row["category"] == "missing":
            missing.append(row.get("abstained"))
        elif expected:
            citations.append(row.get("citations_correct"))
    return {
        "tp": tp, "fp": fp, "tn": tn, "fn": fn, "errors": errors,
        "precision": ratio(tp, tp + fp), "recall": ratio(tp, tp + fn),
        "f2": ratio(5 * tp, 5 * tp + 4 * fn + fp),
        "unnecessary_retrieval": ratio(fp, fp + tn),
        "mode_accuracy": ratio(sum(r.get("observed") == r["mode"] for r in rows), len(rows)),
        "abstention": ratio(missing.count(True), len(missing) - missing.count(None)),
        "citation_correctness": ratio(citations.count(True), len(citations) - citations.count(None)),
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
        inventory = provenance["corpus_inventory"]
        expected = set() if empty else {"atlas.md", "orbit.md"}
        if {item["file_path"] for item in inventory["documents"]} != expected:
            raise ValueError("Use a dedicated empty index or the two routing fixtures")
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
                row.update(observed=mode, answer=answer, citations=turn.get("citations", []),
                           latency_ms=round(1000 * (time.monotonic() - start), 2))
                if case["category"] == "missing":
                    row["abstained"] = None
                elif case["mode"] == "document":
                    row["citations_correct"] = None
            except (CollectionError, TimeoutError) as error:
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
