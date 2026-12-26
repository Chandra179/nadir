import json
import unittest

import httpx

from eval.api import ApiClient, CollectionError
from eval.conversation import CORPUS, STEPS, checks, collect, summary
from eval.dataset import corpus_hashes


class ConversationTests(unittest.IsolatedAsyncioTestCase):
    def client(self, interrupt=False):
        hashes = corpus_hashes(CORPUS)
        inventory = [{"file_path": "demo/" + f, "source_sha": sha} for f, sha in hashes.items()]
        queries = []
        deleted = []

        def handle(request):
            path = request.url.path
            if path == "/api/v1/ready":
                return httpx.Response(200, json={"ready": True, "checks": {
                    "reranker": {"details": "disabled"},
                    "contextual_enrichment": {"details": "hosted model catalog"},
                }})
            if path == "/api/v1/documents":
                return httpx.Response(200, json={"documents": inventory})
            if path == "/api/v1/sessions/demo":
                if request.method == "DELETE":
                    deleted.append(path)
                    return httpx.Response(204)
                return httpx.Response(200, json={"turns": [{"query": queries[-1]}]})
            self.assertEqual(path, "/api/v1/turns")
            body = json.loads(request.content)
            _, query, file, attached, expected, _ = STEPS[len(queries)]
            self.assertEqual(body.get("session_id"), "demo" if queries else None)
            self.assertEqual(body["query"], query)
            self.assertEqual(body.get("attached_files"), ["demo/" + file] if attached else None)
            self.assertTrue(body["skip_cache"])
            queries.append(query)
            if interrupt and len(queries) == 2:
                return httpx.Response(503)
            return httpx.Response(200, json={
                "session_id": "demo", "answer": expected + " [1]", "has_answer": True,
                "citations": [{"number": 1, "text": (CORPUS / file).read_text(),
                               "source_sha": hashes[file], "file_path": "demo/" + file}],
            })

        api = ApiClient("http://nadir", transport=httpx.MockTransport(handle))
        self.addAsyncCleanup(api.close)
        return api, deleted

    async def test_conversation(self):
        api, deleted = self.client()
        report = await collect(api)
        result = summary(report)
        self.assertEqual(result["failures"], [])
        self.assertEqual(result["turns"], 6)
        self.assertEqual(result["features"], {"reranker": False, "contextual_enrichment": True})
        self.assertEqual(deleted, ["/api/v1/sessions/demo"])
        report["rows"].pop()
        with self.assertRaises(ValueError):
            summary(report)

    async def test_unexpected_followup_id_is_never_deleted(self):
        def changed_session(request):
            return httpx.Response(200, json={"session_id": "other"})

        api = ApiClient("http://nadir", transport=httpx.MockTransport(changed_session))
        self.addAsyncCleanup(api.close)
        with self.assertRaises(CollectionError):
            await api.turn("you sure?", 0, session_id="demo")
        self.assertFalse(api.sessions)

    async def test_cleanup_on_interruption(self):
        api, deleted = self.client(interrupt=True)
        with self.assertRaises(CollectionError):
            await collect(api)
        self.assertEqual(deleted, ["/api/v1/sessions/demo"])

    def test_wrong_answer_mixed_sources_and_unused_evidence(self):
        turn = {"citations": [
            dict(number=1, file_path="a", source_sha="current", text="seismic imaging"),
            dict(number=2, file_path="a", source_sha="old", text="seismic imaging"),
            dict(number=3, file_path="b", source_sha="wrong", text="medical imaging"),
        ]}
        self.assertTrue(checks(turn, "Flint [1, 2]", "a", "current", "Flint", "seismic")["cited_evidence"])
        result = checks(turn, "Quartz [2]", "a", "current", "Flint", "seismic")
        self.assertEqual(result, dict(answer_marker=False, evidence=True, cited_evidence=False, scope=False))
        self.assertFalse(any(checks({}, "The files do not establish it.", "a", "current",
                                    "Flint", "seismic").values()))
