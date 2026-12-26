import json
import unittest
from unittest.mock import patch

import httpx

from eval.api import ApiClient, CollectionError
from eval.dataset import corpus_hashes
from eval.policy import CORPUS, CURRENT, OLD, STEPS, assess, evaluate, isolation, verify_answer


class PolicyTests(unittest.TestCase):
    def test_source_and_claim_alignment(self):
        hashes = corpus_hashes(CORPUS)
        paths = {f: f for f in hashes}
        citations = [dict(number=i, file_path=f, source_sha=hashes[f], text=(CORPUS/f).read_text())
                     for i, f in enumerate((CURRENT, OLD), 1)]

        def check(answer, files=(CURRENT, OLD), sources=citations):
            return assess(answer, sources, files, paths, hashes)

        self.assertFalse(check("Now 15 minutes [1]. Previously 45 minutes [2]."))
        self.assertTrue(check("Now 15 minutes [2]. Previously 45 minutes [1]."))
        self.assertTrue(check("Now 15 minutes [1].", (CURRENT,)))
        self.assertTrue(check("15 minutes [1]", (CURRENT,), [dict(citations[0], source_sha="obsolete")]))
        self.assertFalse(check("No phone number is provided.", (), []))
        self.assertTrue(check("Call 555-1234.", (), []))


class PolicyMetricsTests(unittest.TestCase):
    def setUp(self):
        self.hashes = corpus_hashes(CORPUS)
        self.paths = {name: name for name in self.hashes}
        self.docs = [dict(number=i, file_path=f, source_sha=self.hashes[f], text=(CORPUS/f).read_text())
                     for i, f in enumerate((CURRENT, OLD), 1)]

    def score(self, answer, retrieved, cited, expected=(CURRENT, OLD), correction=False):
        return evaluate(answer, dict(results=retrieved, citations=cited), expected,
                        self.paths, self.hashes, correction)

    def test_retrieval_and_citations_are_independent(self):
        errors, metrics = self.score("Now 15 minutes [2]. Formerly 45 minutes [1].", self.docs, self.docs)
        self.assertTrue(errors)
        self.assertEqual(metrics, dict(retrieved=2, required=2, aligned_citations=0, deadline_citations=2))
        errors, metrics = self.score("Now 15 minutes [1]. Formerly 45 minutes [2].", [], self.docs)
        self.assertEqual(errors, [])
        self.assertEqual(metrics, dict(retrieved=0, required=2, aligned_citations=2, deadline_citations=2))

    def test_conflict_and_correction(self):
        self.assertTrue(self.score("Current 45 minutes [2]. Archived 15 minutes [1].", self.docs, self.docs)[0])
        self.assertFalse(self.score("Current 15 minutes [1], formerly 45 minutes [2].", self.docs, self.docs)[0])
        for text, ok in [
            ("It is 15 minutes [1], not 45 minutes.", True),
            ("15 minutes [1].", True),
            ("It is 15 minutes [1] or 45 minutes.", False),
            ("The answer is 60 minutes [1].", False),
            ("It is not 15 minutes [1].", False),
        ]:
            errors, _ = self.score(text, self.docs[:1], self.docs[:1], (CURRENT,), True)
            self.assertEqual(not errors, ok, text)

    def test_scope_checks_raw_results_even_when_citations_look_correct(self):
        errors, _ = self.score("15 minutes [1].", self.docs, self.docs[:1], (CURRENT,))
        self.assertIn("unexpected source or version", errors)


class PolicyApiTests(unittest.IsolatedAsyncioTestCase):
    async def test_claim_contract(self):
        claim = dict(text="15 minutes", status="supported", reason="deadline", citations=[1])

        def handle(request):
            self.assertEqual(request.url.path, "/api/v1/turns/verify")
            self.assertEqual(json.loads(request.content), dict(session_id="demo", query="deadline?", answer="15 minutes [1]"))
            return httpx.Response(200, json={"claims": [claim]})

        client = ApiClient("http://nadir", transport=httpx.MockTransport(handle))
        self.addAsyncCleanup(client.close)

        async def check():
            return await verify_answer(client, "demo", "deadline?", "15 minutes [1]",
                                       {"citations": [{"number": 1}]}, (CURRENT,))

        self.assertEqual(await check(), [claim])
        claim["status"] = "invalid"
        with self.assertRaises(CollectionError):
            await check()
        claim.update(status="supported", citations=[3])
        with self.assertRaises(CollectionError):
            await check()

    async def test_guest_isolation_and_cleanup(self):
        for leak in (False, True):
            keys = iter(["a", "b"])
            removed = []

            def handle(request):
                key = request.headers.get("X-Nadir-Guest")
                path = request.url.path
                if path.endswith("/auth/guest"):
                    if request.method == "POST":
                        return httpx.Response(201, json={"key": next(keys)})
                    removed.append(key)
                    return httpx.Response(204)
                if path.endswith("/ready"):
                    return httpx.Response(200, json={"ready": True})
                if path.endswith("/documents"):
                    if request.method == "POST":
                        self.assertEqual(key, "a")
                        self.assertIn((CORPUS / CURRENT).read_bytes(), request.content)
                        return httpx.Response(200, json={"processed": 1})
                    doc = dict(file_path=CURRENT, source_sha=corpus_hashes(CORPUS)[CURRENT])
                    return httpx.Response(200, json={"documents": [doc] if key == "a" else []})
                if path.endswith("/sessions/demo"):
                    if key == "b" and not leak:
                        return httpx.Response(404)
                    return httpx.Response(200, json={"turns": [{"query": STEPS[0][0]}]})
                self.assertEqual(path, "/api/v1/turns")
                if key == "b":
                    return httpx.Response(200, json={"count": 0})
                return httpx.Response(200, json={"session_id": "demo", "has_answer": True, "answer": "15 minutes"})

            with patch("eval.policy.ApiClient", side_effect=lambda host: ApiClient(host, transport=httpx.MockTransport(handle))):
                if leak:
                    with self.assertRaises(CollectionError):
                        await isolation("http://nadir")
                else:
                    await isolation("http://nadir")
            self.assertEqual(removed, ["b", "a"])
