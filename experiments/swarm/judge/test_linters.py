"""Linter judge tests. Real, isolated reference replay is opt-in via --rehearse."""

from base64 import b64decode
from dataclasses import replace
import json
from pathlib import Path
import sys
import tempfile
import unittest

from . import commitlint, corpus, credo
from .cases import Result
from .common import APPS
from .linters_contract import CONTRACTS
from .runtime import Box, invoke


# This value is for public regression tests only. The study never imports it.
REHEARSAL_SEED = 168923


class Inputs(unittest.TestCase):
    def test_distinct_generative_inputs(self):
        for suite in credo, commitlint:
            with self.subTest(suite=suite.__name__):
                cases = list(suite.cases(REHEARSAL_SEED))
                corpus.verify_cases(cases)
                self.assertEqual(cases, list(suite.cases(REHEARSAL_SEED)))
                for seed in range(12):
                    others = list(suite.cases(seed))
                    corpus.verify_cases(others)
                    changed = [x for x, y in zip(cases, others, strict=True) if x != y]
                    self.assertGreaterEqual(len(changed), 100)
                    self.assertEqual({x.group for x in changed}, set(range(1, 9)))
                for case in cases:
                    self.assertEqual(len(case.codes), 1)
                    self.assertEqual(case, corpus.read_case(corpus.case_record(case)))
                    self.assertTrue(all("\x00" not in arg for arg in case.args))
                    for name in (*case.files, *case.links):
                        self.assertFalse(Path(name).is_absolute())
                        self.assertNotIn("..", Path(name).parts)
                        self.assertNotIn(".git", Path(name).parts)

    def test_public_contract(self):
        for app, flag in (("credo", "--config-file"), ("commitlint", "--lint")):
            self.assertIn(flag, CONTRACTS[APPS[app]["repository"]])
        credo_rules = {rule for group in credo.CHECKS.values() for rule in group}
        self.assertEqual(len(credo_rules), 20)
        source = " ".join(APPS["credo"]["contracts"])
        self.assertTrue(all(rule in source for rule in credo_rules))
        controls = [c for c in commitlint.cases(REHEARSAL_SEED) if c.name.startswith("rule-")]
        by_rule = {}
        for case in controls:
            conf = json.loads(case.files[commitlint.CONFIG])
            rule, = conf["rules"]
            by_rule.setdefault(rule, set()).update(case.codes)
        self.assertEqual(len(by_rule), 36)
        self.assertTrue(all(codes == {0, 1} for codes in by_rule.values()))

    def test_reference_failures(self):
        cr = {c.name: c for c in credo.cases(REHEARSAL_SEED)}
        cl = {c.name: c for c in commitlint.cases(REHEARSAL_SEED)}
        commitlint.validate(cl["cycle-two"], Result(9, b"", b"error: cycle\n"))
        credo.validate(cr["suppress-0"], Result(0, b'{"issues":[]}', b""))
        for suite, case, faulty in (
            (credo, cr["parse-invalid"], Result(0, b'{"issues":[]}', b"")),
            (credo, cr["scope-0"], Result(16, b'{"issues":[]}', b"")),
            (credo, cr["mute-exit"], Result(0, b'{"issues":[]}', b"")),
            (credo, cr["unknown-switch"], Result(130, b"ok", b"")),
            (commitlint, cl["cycle-two"], Result(9, b"", b"error: rules\n")),
            (commitlint, cl["text-3"], Result(3, b"noise", b"")),
            (commitlint, cl["api-ignored"], Result(0, b"{}", b"failure")),
            (commitlint, cl["aggregate"], Result(3, b'{"results":[], "errorCount":2}', b"")),
        ):
            with self.subTest(case=case.name), self.assertRaises(ValueError):
                suite.validate(case, faulty)

    def test_comparison_preserves_values_array_order_and_diagnostics(self):
        for suite in credo, commitlint:
            case = next(suite.cases(REHEARSAL_SEED))
            with self.subTest(suite=suite.__name__):
                raw = Result(2, b'{"b":[0,1],"a":"ok"}', b"error\n")
                normal = suite.normalize(case, raw)
                other = replace(raw, stdout=b' { "a": "ok", "b": [0,1] }\n')
                self.assertEqual(normal, suite.normalize(case, other))
                for changed in (
                    replace(raw, code=0), replace(raw, stderr=b""),
                    replace(raw, stdout=b'{"b":[1,0],"a":"ok"}'),
                    replace(raw, stdout=b'{"b":[false,1],"a":"ok"}'),
                ):
                    self.assertNotEqual(normal, suite.normalize(case, changed))
                plain = replace(case, args=("--no-color",))
                self.assertEqual(raw, suite.normalize(plain, raw))
                for malformed in (b'{"a":1,"a":2}', b'[NaN]', b'\xff', b'{}\n{}'):
                    with self.assertRaises(ValueError):
                        suite.normalize(case, replace(raw, stdout=malformed))


def compare_cli(box, cases):
    """Check the JSON bridge against the unmodified CLI on the common domain."""
    direct = ["/app/node", "/app/@commitlint/cli/cli.js"]
    # The CLI resolves a named preset from the project being linted. The
    # synthetic project has no node_modules, so point it at the locked build.
    native = replace(box, env={**box.env, "NODE_PATH": "/app/node_modules"})
    seen = set()
    count = 0
    for case in cases:
        if "--lint" in case.args or "--batch" in case.args or case.codes == (9,):
            continue
        config = json.loads(case.files[commitlint.CONFIG])
        if "messages" in config or config.get("extends") not in (None, commitlint.CONVENTIONAL):
            continue
        if case.name.startswith("rule-"):
            rule, = config["rules"]
            seen.add(rule)
        args = ("--verbose", "--no-color",
                *(a for a in case.args if a not in {"--json", "--no-color", "--verbose"}))
        probe = replace(case, args=args)
        oracle = invoke(native, direct, probe)
        if oracle.code not in case.codes or oracle.stderr or oracle != invoke(box, ["/app/run"], probe):
            raise ValueError(f"Oracle bridge disagrees with pristine CLI on {case.name}")
        count += 1
    keys = box.run(["/app/node", "--input-type=module", "-e",
                    'import rules from "@commitlint/rules"; console.log(JSON.stringify(Object.keys(rules)))'],
                   cwd="/app")
    if keys.code or keys.stderr or seen != set(json.loads(keys.stdout)):
        raise ValueError("Rule matrix does not cover this build of @commitlint/rules")
    return count


def probe_api(images):
    """Ensure working native tests alone can't qualify a broken public API."""
    from .candidate import build
    from .common import Reject
    from .freeze import target
    from .smoke import SOURCES, smoke

    good = smoke(images, "commitlint")
    box = target(images, "commitlint")
    caught = []
    for label, old, new in (
        ("missing-api", "def lint(", "def cli_only("),
        ("wrong-severity", "level: level", "level: 0"),
        ("always-valid", "valid = type in types", "valid = true"),
    ):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            source = root / "source"
            for name, code in SOURCES["commitlint"].items():
                path = source / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(code.replace(old, new))
            grade = {}
            try:
                build("commitlint", box, source, root, root / "logs", {}, grade)
            except Reject as exc:
                if (str(exc) != "Native step failed: api" or not grade.get("clean_build")
                        or not grade.get("native_tests")):
                    raise
                caught.append(label)
            else:
                raise ValueError(f"Public API probe failed to reject {label}")
    print(json.dumps(dict(smoke=good, rejected=caught)))


def rehearse(images):
    """Repeat each oracle and inject an otherwise realistic, narrowly scoped fault."""
    for app, suite, edit, affected in (
        ("credo", credo, 's/"column": [1-9][0-9]*/"column": 0/g', "scope-0"),
        ("commitlint", commitlint, 's/"level":2/"level":1/g', "rule-type-case-fail"),
    ):
        root = images / ("ref-" + app)
        if not root.exists():
            root = images / app / "reference"
        box = Box(root, {})
        cases = list(suite.cases(REHEARSAL_SEED))
        evidence = corpus.rehearse(suite, cases, box, ["/app/run"])
        # Only the oracle is changed. Keep its exit status and error stream.
        fault = ["/usr/bin/sh", "-c",
                 '/app/run "$@" > /tmp/output; rc=$?; sed \'' + edit + '\' /tmp/output; exit "$rc"',
                 "fault"]
        score, rows = corpus.compare(suite, evidence["entries"], box, fault)
        caught = {row["name"] for row in rows if not row["passed"]}
        if affected not in caught or not 0 < score["held_out_passed"] < len(cases):
            raise ValueError(f"Expected partial failure on the faulty {app} variant")
        summary = dict(app=app, cases=len(cases), groups=8,
                       reference_passed=sum(row["passed"] for row in evidence["reference_replay"]),
                       false_passed=sum(row["passed"] for row in evidence["faulty_replay"]),
                       faulty_variant=score)
        if app == "credo":
            fired = set()
            for entry in evidence["entries"]:
                if "json" in entry["input"]["args"] and entry["expected"]["stdout"]:
                    issues = json.loads(b64decode(entry["expected"]["stdout"]))["issues"]
                    fired.update(issue["check"] for issue in issues)
            if fired != set(credo.NAMES.values()):
                raise ValueError("Missing Credo check in actual diagnostics")
            summary["rules"] = len(fired)
        else:
            summary["pristine_cli_agreements"] = compare_cli(box, cases)
            summary["rules"] = 36
        print(json.dumps(summary), flush=True)


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "--rehearse":
        rehearse(Path(sys.argv[2]).resolve(strict=True))
    elif len(sys.argv) == 3 and sys.argv[1] == "--probe-api":
        probe_api(Path(sys.argv[2]).resolve(strict=True))
    else:
        unittest.main()
