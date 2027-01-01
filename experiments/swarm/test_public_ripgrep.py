"""Offline tests of the unscored, public development comparisons."""

import json
import unittest

from judge.cases import Case, Result
from public_ripgrep import differences, scenarios


class PublicComparisonTests(unittest.TestCase):
    def test_independent_inputs_and_all_public_groups(self):
        suite = list(scenarios())
        self.assertEqual(len(suite), 104)
        self.assertEqual(len(set(c.name for c in suite)), len(suite))
        self.assertEqual({c.group for c in suite}, set(range(1, 9)))
        self.assertEqual(suite, list(scenarios()))

    def test_plain_results_preserve_all_bytes_and_partial_failures(self):
        case = Case("plain", 1, ("x",))
        expected = Result(2, b"x\n", b"missing\n")
        self.assertEqual(differences(case, expected, expected), [])
        actual = Result(1, b"x", b"")
        self.assertEqual(differences(case, expected, actual), ["code", "stderr", "stdout"])

    def test_json_ignores_only_clock_readings_and_serialization(self):
        case = Case("json", 8, ("--json", "x"))

        def result(**overrides):
            message = dict(elapsed=dict(human="0s", secs=0, nanos=0), bytes_searched=12,
                           submatches=[1, 2])
            message.update(overrides)
            return Result(0, (json.dumps(message, sort_keys=True) + "\n").encode(), b"")

        original = result()
        alternate = result(elapsed=dict(human="1s", secs=1, nanos=24))
        self.assertEqual(differences(case, original, alternate), [])
        for wrong in (result(submatches=[2, 1]), result(bytes_searched=13), result(elapsed={}),
                      result(elapsed=dict(human="0s", secs=False, nanos=0)),
                      Result(0, original.stdout.rstrip(), b""),
                      Result(0, b'{"a":1,"a":2}\n', b"")):
            self.assertEqual(differences(case, original, wrong), ["stdout"])


if __name__ == "__main__":
    unittest.main()
