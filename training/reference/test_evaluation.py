import unittest
from pathlib import Path
from dataset import Pair, train_indices, pairs, dataset
from metrics import classification, threshold, replay, calibrate, rank_scores


class EvaluationTest(unittest.TestCase):
    def setUp(self):
        self.rows = [Pair("a", i, i < 2, r, 0) for i, r in enumerate([1, 2, 3, 0])]

    def test_frozen_split_and_replay(self):
        path = Path(__file__).resolve().parents[2] / "cmd/ai-eval/testdata/learning-reference.json"
        data = dataset(path)
        train, valid, test = [pairs(s) for s in data["sets"]]
        self.assertEqual([len(train), len(valid), len(test)], [612, 364, 360])
        self.assertEqual(sum(p.rank > 1 and p.helpful for p in test), 4)
        self.assertTrue(any(not p.helpful and p.rank > 1 for p in test))

    def test_new_audit_stories(self):
        root = Path(__file__).resolve().parents[2] / "cmd/ai-eval/testdata"
        original = dataset(root / "learning-reference.json")
        audit = dataset(root / "learning-audit.json")
        self.assertEqual(original["sets"][0], audit["sets"][0])
        previous = {d["surface"] for s in original["sets"] for d in s["documents"]}
        self.assertFalse(previous.intersection(d["surface"] for d in audit["sets"][2]["documents"]))
        rows = pairs(audit["sets"][2])
        self.assertEqual(sum(p.rank > 1 and p.helpful for p in rows), 8)

    def test_threshold_and_ties(self):
        self.assertEqual(threshold(self.rows, [.3, .8, .1, .4]), .3)
        result = classification(self.rows, [.5] * 4, .5)
        self.assertEqual(result["averagePrecision"], .5)
        self.assertEqual(result["fp"], 2)

    def test_first_protected_and_unretrieved_never_inserted(self):
        r = replay(self.rows, [.1, .9, .1, .99], .5)
        self.assertTrue(r["eligibleForShadow"])
        self.assertEqual(r["kept"], 2)
        r = replay(self.rows, [.1, .4, .1, .9], .5)
        self.assertFalse(r["eligibleForShadow"])
        self.assertEqual(r["lost"], [["a", 1]])
        self.assertFalse(replay(self.rows[:1], [.9], .5)["eligibleForShadow"])

    def test_calibrate_only_secondary_hits(self):
        with self.assertRaises(ValueError):
            calibrate(self.rows, [.9, .6, .7, .2])
        rows = [Pair(str(i), d, d < 2, d+1, 0) for i in range(4) for d in range(3)]
        p = calibrate(rows, [.1, .7, .2] * 4)
        self.assertEqual(p["mode"], "absolute")
        self.assertAlmostEqual(p["threshold"], .69)
        self.assertEqual(rank_scores(rows, [.8, .6, .1] * 4, "relative")[1], .4)

    def test_invalid_scores(self):
        for scores in ([.3], [.4] * 3 + [float("nan")]):
            with self.assertRaises(ValueError):
                replay(self.rows, scores, .1)

    def test_sampler_keeps_hard_negatives(self):
        for epoch in range(4):
            self.assertTrue({0, 1, 2}.issubset(train_indices(self.rows, epoch)))


if __name__ == "__main__":
    unittest.main()
