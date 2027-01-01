"""Unit tests and an optional end-to-end exercise with isolated reference images."""

from dataclasses import replace
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

from . import corpus, gojq, ripgrep
from .cases import Result
from .common import canonical
from .runtime import Box


# Only for tests. The study generates independent, private seeds.
REHEARSAL_SEED = 168923


class Inputs(unittest.TestCase):
    def test_distinct_reproducible_invocations(self):
        for suite in gojq, ripgrep:
            with self.subTest(suite=suite.__name__):
                a = list(suite.cases(REHEARSAL_SEED))
                b = list(suite.cases(REHEARSAL_SEED + 1))
                corpus.verify_cases(a)
                self.assertEqual(a, list(suite.cases(REHEARSAL_SEED)))
                changed = [x for x, y in zip(a, b, strict=True) if x != y]
                self.assertGreaterEqual(len(changed), 100)
                self.assertEqual({x.group for x in changed}, set(range(1, 9)))
                self.assertTrue(any(x.codes[0] >= 2 for x in a))
                for case in a:
                    self.assertRegex(case.name, r"^[a-z0-9-]+$")
                    self.assertEqual(len(case.codes), 1)
                    saved = canonical(corpus.case_record(case))
                    self.assertEqual(case, corpus.read_case(json.loads(saved)))
                    self.assertTrue(all("\0" not in arg for arg in case.args))
                    for name in (*case.files, *case.links, *case.links.values()):
                        self.assertFalse(Path(name).is_absolute())
                        self.assertNotIn("..", Path(name).parts)

    def test_reference_assertions(self):
        jq = {c.name: c for c in gojq.cases(REHEARSAL_SEED)}
        rg = {c.name: c for c in ripgrep.cases(REHEARSAL_SEED)}
        gojq.validate(jq["import"], Result(0, b"0\n", b""))
        gojq.validate(jq["exit-no-value"], Result(4, b"", b""))
        ripgrep.validate(rg["quiet"], Result(0, b"", b""))
        for suite, case, result in [
            (gojq, jq["ops-update"], Result(0, jq["ops-update"].stdin, b"")),
            (gojq, jq["syntax-file"], Result(3, b"", b"missing location")),
            (gojq, jq["runtime-divzero"], Result(5, b"", b"")),
            (gojq, jq["exit-no-value"], Result(0, b"", b"")),
            (ripgrep, rg["partial"], Result(2, b"", b"missing file")),
            (ripgrep, rg["ignore-nested"], Result(0, b"./ignore.txt:x\n", b"")),
            (ripgrep, rg["unicode-offset"], Result(0, b"1:0:bad\n", b"")),
            (ripgrep, rg["replace-swap"], Result(0, rg["replace-swap"].stdin, b"")),
        ]:
            with self.subTest(case=case.name), self.assertRaises(ValueError):
                suite.validate(case, result)


def json_output(nanos, *, count=2, reverse=False, sort=False):
    duration = dict(secs=0, nanos=nanos, human=f"{nanos / 1e9:.6f}s")
    records = []
    for offset in ([9, 1] if reverse else [1, 9]):
        records.append(dict(type="match", data=dict(submatches=[dict(start=offset)])))
    stats = dict(matches=count, elapsed=duration, bytes_printed=101)
    records.append(dict(type="end", data=dict(stats=stats)))
    records.append(dict(type="summary", data=dict(elapsed_total=duration, stats=stats)))
    return Result(0, "".join(json.dumps(row, sort_keys=sort) + "\n" for row in records).encode(), b"")


class Measurements(unittest.TestCase):
    def setUp(self):
        self.case = next(c for c in ripgrep.cases(REHEARSAL_SEED) if c.name == "json-stdin")

    def test_only_clocks_and_json_serialization_are_incidental(self):
        target = ripgrep.normalize(self.case, json_output(12000))
        self.assertEqual(target, ripgrep.normalize(self.case, json_output(700000, sort=True)))
        for wrong in (json_output(12000, count=1), json_output(12000, reverse=True),
                      replace(target, stderr=b"err"), replace(target, code=2)):
            self.assertNotEqual(target, ripgrep.normalize(self.case, wrong))
        ripgrep.validate(self.case, target)
        with self.assertRaises(ValueError):
            ripgrep.validate(self.case, json_output(12000, count=1))
        plain = replace(self.case, args=("x",))
        self.assertEqual(json_output(12000), ripgrep.normalize(plain, json_output(12000)))

    def test_malformed_json_loses_without_losing_the_following_cases(self):
        original = json_output(12000)
        raw = original.stdout
        corrupt = [
            raw.rstrip(), raw + b"\n", b"\xff\n", b"[]\n",
            raw.replace(b'"secs": 0', b'"secs": false'),
            raw.replace(b'"secs": 0', b'"secs": 0,"secs": 1'),
            raw.replace(b'"nanos": 12000', b'"nanos": 1000000000'),
            raw.replace(b'"elapsed_total"', b'"other"'),
            raw.replace(b'"matches": 2', b'"matches": NaN'),
        ]
        attempts = [replace(original, stdout=bad) for bad in corrupt] + [original]
        expected = corpus.observation(ripgrep.normalize(self.case, original))
        inputs = [corpus.case_record(replace(self.case, name=f"record-{i}"))
                  for i in range(len(attempts))]
        with patch.object(corpus, "invoke", side_effect=attempts):
            score, rows = corpus.compare(
                ripgrep, [dict(input=item, expected=expected) for item in inputs], None, [])
        self.assertEqual(score["held_out_passed"], 1)
        self.assertEqual(score["groups_passed"], 0)
        self.assertEqual([row["passed"] for row in rows], [False] * len(corrupt) + [True])


def rehearse(images):
    """Exercise genuine binaries, a failing program and narrowly faulty variants.

    These wrappers run only in the reference image during the negative control.
    They respectively drop diagnostics and search files excluded by ignore rules.
    """
    for suite, app, binary, fault, affected in [
        (gojq, "gojq", "/app/gojq",
         ["/usr/bin/sh", "-c", 'exec /app/gojq "$@" 2>/dev/null', "bad"], "syntax-file"),
        (ripgrep, "ripgrep", "/app/rg",
         ["/app/rg", "--no-ignore"], "ignore-nested"),
    ]:
        box = Box(images / ("ref-" + app), {})
        cases = list(suite.cases(REHEARSAL_SEED))
        evidence = corpus.rehearse(suite, cases, box, [binary])
        score, rows = corpus.compare(suite, evidence["entries"], box, fault)
        caught = {row["name"] for row in rows if not row["passed"]}
        if affected not in caught or not 0 < score["held_out_passed"] < len(cases):
            raise ValueError(f"Expected partial failure on the faulty {app} variant")
        print(json.dumps(dict(app=app, inputs=len(cases), groups=8,
                              reference_passed=sum(r["passed"] for r in evidence["reference_replay"]),
                              false_passed=sum(r["passed"] for r in evidence["faulty_replay"]),
                              faulty_variant=score)))


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "--rehearse":
        rehearse(Path(sys.argv[2]).resolve(strict=True))
    else:
        unittest.main()
