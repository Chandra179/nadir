"""Black-box acceptance checks for a synthetic company notebook."""
import argparse
import asyncio
import json
import re
from pathlib import Path

from eval.api import ApiClient
from eval.dataset import corpus_hashes, verify_corpus
from eval.routing import wait_saved

CORPUS = Path(__file__).with_name("policy_corpus")
CURRENT, OLD = "current.md", "archived.md"
DEADLINES = {CURRENT: 15, OLD: 45}
STEPS = (
    ("What is the critical incident acknowledgement deadline?", (CURRENT,), (CURRENT,)),
    ("Are you sure?", (), (CURRENT,)),
    ("What was the deadline in this archived policy?", (OLD,), (OLD,)),
    ("Compare both deadlines. Which policy supersedes the other?", (CURRENT, OLD), (CURRENT, OLD)),
    ("What is the escalation phone number?", (CURRENT,), ()),
)


def assess(answer, citations, expected, paths, hashes):
    scope = expected or (CURRENT,)
    allowed = {(paths[f], hashes[f]) for f in scope}
    failures = []
    if any((c["file_path"], c.get("source_sha")) not in allowed for c in citations):
        failures.append("unexpected source or version")
    by_number = {c["number"]: c for c in citations}
    markers = re.compile(r"\[\s*(\d+(?:\s*,\s*\d+)*)\s*\]")
    if not expected:
        if not re.search(r"\b(no|not|missing|unspecified|cannot|unavailable|doesn't)\b", answer, re.I) or re.search(r"\d{3}", answer):
            failures.append("expected abstention")
        return failures
    supported = set()
    for sentence in re.split(r"\n|(?<=[.!?])\s+(?!\[)", answer):
        used = {int(n) for group in markers.findall(sentence) for n in group.split(",")}
        for n in used:
            if n not in by_number:
                failures.append(f"unknown citation {n}")
                continue
            c = by_number[n]
            for f in expected:
                duration = rf"\b{DEADLINES[f]}\s*min(?:ute)?s?\b"
                if (paths[f] == c["file_path"] and hashes[f] == c.get("source_sha")
                        and re.search(duration, sentence, re.I) and re.search(duration, c["text"], re.I)):
                    supported.add(f)
    failures.extend(f"missing cited deadline for {f}" for f in expected if f not in supported)
    if len(expected) == 1:
        for f in DEADLINES.keys() - set(expected):
            if re.search(rf"\b{DEADLINES[f]}\s*min", answer, re.I):
                failures.append("unexpected deadline")
    return failures


async def run(host, delay):
    client = ApiClient(host)
    failures = 0
    try:
        hashes = corpus_hashes(CORPUS)
        info = await client.provenance()
        verify_corpus(info, hashes)
        paths = {Path(d["file_path"]).name: d["file_path"]
                 for d in info["corpus_inventory"]["documents"]}
        session = ""
        for query, attach, expected in STEPS:
            if session and delay:
                await asyncio.sleep(delay)
            turn, answer = await client.turn(query, 0, session_id=session, allow_empty=True,
                                             attached_files=[paths[f] for f in attach])
            session = turn["session_id"]
            await wait_saved(client, session, query)
            errors = assess(answer, turn.get("citations") or [], expected, paths, hashes)
            failures += bool(errors)
            print(json.dumps(dict(question=query, answer=answer, failures=errors,
                                  retry=turn.get("retry_query"))))
    finally:
        try:
            errors = await client.cleanup()
            if errors:
                raise RuntimeError(errors)
        finally:
            await client.close()
    return int(bool(failures))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", required=True)
    parser.add_argument("--delay", type=float, default=0)
    args = parser.parse_args()
    raise SystemExit(asyncio.run(run(args.host, args.delay)))
