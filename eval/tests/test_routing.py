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
        rows = [dict(mode=a, observed=b, category="missing", answer="answer") for a in ("general", "document")
                for b in ("no_match", "general")]
        result = score(rows)
        self.assertEqual(result['precision'], .5)
        self.assertEqual(result['recall'], .5)
        self.assertEqual(result['unnecessary_retrieval'], .5)
        self.assertIsNone(result['abstention'])
        rows[0]['abstained'] = False
        self.assertEqual(score(rows)['abstention'], 0)

    def test_search_is_distinct_from_citation_and_task_success(self):
        case = dict(mode="document", category="explicit", answer="reply")
        rows = [dict(case, observed="no_match", task_success=False),
                dict(case, observed="document", citations=[{"text": "source"}], task_success=True),
                dict(case, error="timeout")]
        result = score(rows)
        self.assertEqual(result["completion_rate"], 2 / 3)
        self.assertEqual(result["recall"], 1)
        self.assertEqual(result["required_search_success"], 2 / 3)
        self.assertEqual(result["task_success"], 1 / 3)
        self.assertEqual(result["unreviewed"], 1)
        rows[1]["citations_correct"] = True
        self.assertEqual(score(rows)["citation_correctness"], .5)

    def test_empty_reply_is_not_an_abstention(self):
        case = dict(category="missing", mode="document", observed="no_match", answer="")
        self.assertEqual(score([case])["abstention"], 0)
        with self.assertRaises(ValueError):
            score([dict(case, answer="no evidence", abstained="yes")])
