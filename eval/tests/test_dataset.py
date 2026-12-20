import json
from pathlib import Path
import tempfile
import unittest

from eval.dataset import GOLDEN, SAMPLES, corpus_hashes, load_dataset, load_golden, verify_corpus


class DatasetTests(unittest.TestCase):
    def test_reviewed_answers_share_questions_and_ids(self):
        rows, _ = load_golden(GOLDEN)
        samples = load_dataset(GOLDEN)
        expected = {r["id"]: r["question"] for r in rows if r["reviewed"] and "reference" in r}
        self.assertTrue(expected)
        self.assertEqual({s["id"]: s["user_input"] for s in samples}, expected)

    def test_invalid_or_unreviewed_reference(self):
        row = json.loads(GOLDEN.read_text())[0]
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "questions.json"
            for invalid in (dict(row, reference=" "), dict(row, reviewed=False)):
                path.write_text(json.dumps([invalid]))
                with self.assertRaises(ValueError):
                    load_dataset(path)

    def test_exact_inventory(self):
        hashes = corpus_hashes(SAMPLES)
        documents = [{"file_path": "/fixture/" + name, "source_sha": sha} for name, sha in hashes.items()]
        verify_corpus({"corpus_inventory": {"documents": documents}}, hashes)
        for wrong in (documents[1:], documents + documents[:1], []):
            with self.assertRaises(ValueError):
                verify_corpus({"corpus_inventory": {"documents": wrong}}, hashes)
