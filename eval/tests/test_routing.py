import unittest
from eval.routing import cases, score


class RoutingTest(unittest.TestCase):
    def test_cases(self):
        data = cases()
        self.assertEqual(len(data), 100)
        self.assertEqual(len({(c['seed'], c['query']) for c in data}), 100)
        self.assertEqual(sum(c['category'] == 'empty' for c in data), 5)
        self.assertTrue(all(c['query'] and c['mode'] in {'document', 'general', 'upload', 'clarify'} for c in data))

    def test_scores(self):
        rows = [dict(mode=a, observed=b, category="missing") for a in ("general", "document")
                for b in ("no_match", "general")]
        result = score(rows)
        self.assertEqual(result['precision'], .5)
        self.assertEqual(result['f2'], .5)
        self.assertEqual(result['unnecessary_retrieval'], .5)
        self.assertIsNone(result['abstention'])
        rows[0]['abstained'] = False
        self.assertEqual(score(rows)['abstention'], 0)
