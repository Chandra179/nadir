"""Black-box acceptance checks for a synthetic company notebook."""
import argparse
import asyncio
from contextlib import asynccontextmanager
import json
import re
from pathlib import Path
from urllib.parse import quote

from eval.api import ApiClient, CollectionError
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
    ("I thought the current deadline was 45 minutes. Correct me if wrong.", (CURRENT,), (CURRENT,)),
    ("What is the escalation phone number?", (CURRENT,), ()),
)
MARKER = re.compile(r"\[\s*(\d+(?:\s*,\s*\d+)*)\s*\]")
DURATION = re.compile(r"\b(\d+)\s*min(?:ute)?s?\b", re.I)
GUEST = "/api/v1/auth/guest"


def durations(text):
    return {int(n) for n in DURATION.findall(text)}


def evaluate(answer, turn, expected, paths, hashes, correction=False):
    """Score retrieved passages independently of citations admitted to the prompt."""
    citations = turn.get("citations") or []
    results = turn.get("results") or []
    versions = {(paths[f], hashes[f]): f for f in expected or (CURRENT,)}

    def source(c):
        return versions.get((c["file_path"], c.get("source_sha")))

    errors = []
    if any(not source(c) for c in citations + results):
        errors.append("unexpected source or version")
    found = {source(r) for r in results if source(r) in expected and
             DEADLINES[source(r)] in durations(r["text"])}
    by_number = {c["number"]: c for c in citations}
    supported = set()
    total = correct = 0
    # Split after trailing citation groups, including the common 'fact. [1]' form.
    sentences = re.split(r"\n|(?<=[.!?])\s+(?!\[)|(?<=\])\s+(?=[A-Z])", answer)
    for sentence in sentences:
        numbers = [int(n) for group in MARKER.findall(sentence) for n in group.split(",")]
        stated = durations(sentence)
        for n in numbers:
            c = by_number.get(n)
            if c is None:
                errors.append(f"unknown citation {n}")
            if not stated:
                continue
            total += 1
            file = source(c) if c else None
            if file in expected and DEADLINES[file] in stated & durations(c["text"]):
                supported.add(file)
                correct += 1
            else:
                errors.append(f"misaligned citation {n}")
        if stated and not numbers and not (correction and stated == {45}):
            errors.append("uncited deadline")
    if not expected:
        if not re.search(r"\b(no|not|missing|unspecified|cannot|unavailable|doesn't|isn't)\b", answer, re.I) or re.search(r"\d{3}", MARKER.sub("", answer)):
            errors.append("expected abstention")
    else:
        errors.extend(f"missing cited deadline for {f}" for f in expected if f not in supported)
        unexpected = durations(answer) - {DEADLINES[f] for f in expected}
        if correction and re.search(r"\b(?:not|isn't|rather than|instead of)\s+45\b", answer, re.I):
            unexpected.discard(45)
        if expected == (CURRENT,) and re.search(r"\b(?:not|isn't|rather than|instead of)\s+15\b", answer, re.I):
            errors.append("correct deadline denied")
        if unexpected:
            errors.append("unexpected deadline")
        if re.search(r"\b(?:current|now|effective|new)\b[^.!?\n,;0-9]{0,50}\b45\s*min", answer, re.I) and (
                len(expected) > 1 or correction):
            if not re.search(r"\b(?:not|isn't|rather than|instead of)\s+45\b", answer, re.I):
                errors.append("retired deadline presented as current")
    return errors, dict(retrieved=len(found), required=len(expected),
                        aligned_citations=correct, deadline_citations=total)


def assess(answer, citations, expected, paths, hashes):
    return evaluate(answer, {"citations": citations}, expected, paths, hashes)[0]


async def verify_answer(client, session, query, answer, turn, expected):
    report = await client.request("POST", "/api/v1/turns/verify", json={
        "session_id": session, "query": query, "answer": answer,
    })
    claims = report.get("claims")
    known = {c["number"] for c in turn.get("citations") or []}
    if not isinstance(claims, list) or (expected and not claims):
        raise CollectionError("missing claim assessment")
    for claim in claims:
        if not (isinstance(claim, dict) and isinstance(claim.get("text"), str)
                and claim["text"].strip() and isinstance(claim.get("reason"), str)
                and claim.get("status") in ("supported", "unsupported", "conflict", "uncertain", "uncited")
                and isinstance(claim.get("citations"), list)
                and all(type(n) is int and n in known for n in claim["citations"])
                and (claim["status"] != "supported" or claim["citations"])):
            raise CollectionError("invalid claim assessment")
    return claims


@asynccontextmanager
async def guest(client):
    try:
        created = await client.request("POST", GUEST, allowed=(201,))
        if not created.get("key"):
            raise CollectionError("guest creation returned no key")
        client.client.headers["X-Nadir-Guest"] = created["key"]
        try:
            yield client
        finally:
            await client.request("DELETE", GUEST, allowed=(204,))
    finally:
        await client.close()


async def isolation(host):
    # Use two throwaway guests. Never query a session the harness did not create.
    async with guest(ApiClient(host)) as owner, guest(ApiClient(host)) as other:
        await owner.request("POST", "/api/v1/documents",
                            files={"files": (CURRENT, (CORPUS / CURRENT).read_bytes(), "text/markdown")})
        verify_corpus(await owner.provenance(), {CURRENT: corpus_hashes(CORPUS)[CURRENT]})
        query = STEPS[0][0]
        turn, _ = await owner.turn(query, 0)
        session = turn["session_id"]
        await wait_saved(owner, session, query)
        verify_corpus(await other.provenance(), {})
        await other.request("GET", "/api/v1/sessions/" + quote(session, safe=""), allowed=(404,))
        probe = await other.request("POST", "/api/v1/turns", json={
            "query": query, "generate": False, "skip_cache": True,
        })
        if probe.get("count") != 0 or probe.get("results") or probe.get("citations") or probe.get("answer"):
            raise CollectionError("unexpected content in empty guest workspace")


async def run(host, delay, verify=False):
    client = ApiClient(host)
    failures = 0
    totals = dict(retrieved=0, required=0, aligned_citations=0, deadline_citations=0)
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
            errors, stats = evaluate(answer, turn, expected, paths, hashes, query.startswith("I thought"))
            if stats["retrieved"] != stats["required"]:
                errors.append("missing retrieval evidence")
            for key, value in stats.items():
                totals[key] += value
            if turn.get("search_attempts", 0) > 2:
                errors.append("search budget exceeded")
            claims = await verify_answer(client, session, query, answer, turn, expected) if verify else None
            failures += bool(errors)
            print(json.dumps(dict(question=query, answer=answer, failures=errors, claims=claims,
                                  retry=turn.get("retry_query"), attempts=turn.get("search_attempts"),
                                  retry_reason=turn.get("retry_reason"), **stats)))
    finally:
        try:
            errors = await client.cleanup()
            if errors:
                raise RuntimeError(errors)
        finally:
            await client.close()
    print(json.dumps(dict(failed_steps=failures, retrieval_recall=totals["retrieved"] / totals["required"],
                          citation_accuracy=(totals["aligned_citations"] / totals["deadline_citations"]
                                             if totals["deadline_citations"] else None), **totals)))
    return int(bool(failures))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", required=True)
    parser.add_argument("--delay", type=float, default=0)
    parser.add_argument("--verify", action="store_true", help="also request claim diagnostics")
    parser.add_argument("--guest-isolation", action="store_true", help="run only the two-guest isolation check")
    args = parser.parse_args()
    if args.guest_isolation:
        asyncio.run(isolation(args.host))
        print(json.dumps({"guest_isolation": "passed"}))
    else:
        raise SystemExit(asyncio.run(run(args.host, args.delay, args.verify)))
