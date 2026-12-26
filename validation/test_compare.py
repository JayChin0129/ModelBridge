import unittest
from compare import FIELDS, compare


def sample(trial, mode, accepted, tokens):
    return dict(zip(FIELDS, map(str, [trial, mode, accepted, 0, tokens, 10, 0, 5, 0])))


class PairedTrials(unittest.TestCase):
    def test_includes_failed_work(self):
        rows = [sample(i, m, int(i == 1), 50) for i in [1, 2] for m in ["direct", "bridge"]]
        self.assertEqual(compare(rows)["bridge"]["codex_tokens_per_accepted"], 120)

    def test_rejects_invalid_data(self):
        a, b = sample(1, "direct", 1, 30), sample(1, "bridge", 0, 50)
        self.assertIsNone(compare([a, b])["bridge"]["codex_tokens_per_accepted"])
        for rows in ([a], [a, b, b], [a, dict(b, usd="NaN")], [a, dict(b, prompt="text")]):
            with self.assertRaises(ValueError):
                compare(rows)


if __name__ == "__main__":
    unittest.main()
