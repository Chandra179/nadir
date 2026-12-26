import unittest

from eval.policy import assess, CORPUS, CURRENT, OLD, corpus_hashes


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
