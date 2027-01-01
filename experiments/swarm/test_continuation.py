"""Synthetic pair-boundary recovery. No Codex, account or real ledger access."""

import contextlib
from concurrent.futures import ThreadPoolExecutor
import io
import os
from pathlib import Path
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

import continuation
import continuation_host
import codex_team
from fixtures import HERE, prepare
from judge.freeze import target
from judge.common import load, save, sha256, tree_hash
import study
import study_control as control
import study_ledger as ledger
from study_host import client_tools
from study_meter import Meter
from test_study import GRADE, Rehearsal, SimulatedHost


class OfflineHost(SimulatedHost):
    resources = {"cpu": 4}

    def pins(self):
        return dict(atc_sha256=sha256(self.path),
                    resources=self.resources, clients={"codex": "a"*64})


class Team(Rehearsal):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        for name in ("home", "work", "state"):
            (self.root / name).mkdir()

    def bootstrap(self):
        # This test needs no compiler or even a temporary Git database.
        pass


def fixture(name, cache, destination, *, policy):
    (destination / "port").mkdir(parents=True)
    (destination / "TASK.md").write_text(policy)
    (destination / "reference").mkdir()
    (destination / "reference" / name).write_text("synthetic")


def judge_probe(judge, plan):
    return dict(executable=sha256(judge), freeze_sha256="b"*64,
                contracts={k: "synthetic " + k for k in study.CASES})


def judge_grade(judge, frozen, job, output, row, accepted):
    result = dict(GRADE, submission_sha256=tree_hash(output), freeze_sha256=frozen["freeze_sha256"],
                  evidence_sha256="c"*64, review_seconds=1)
    if row["ordinal"] == 1:
        result["held_out_passed"] -= 1
    save(job / "grade.json", result)
    row.update(grade=result, review_seconds=1)
    return "ok" if accepted(result) else "failed"


class ContinuationTests(unittest.TestCase):
    def setUp(self):
        lab = self.lab = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.object(ledger, "LEDGER", lab / "account" / "history.sqlite"))
        self.enterContext(patch.object(control, "Host", OfflineHost))
        self.enterContext(patch.object(control, "Trial", Team))
        self.enterContext(patch.object(control, "prepare", fixture))
        self.enterContext(patch.object(control, "inspect_judge", judge_probe))
        self.enterContext(patch.object(control, "grade", judge_grade))
        self.enterContext(contextlib.redirect_stdout(io.StringIO()))
        self.first, self.second = lab / "original", lab / "continuation"
        self.old, self.new, self.judge = [lab / name for name in ("old", "new", "judge")]
        for path in (self.old, self.new, self.judge):
            path.write_text(path.name)
            path.chmod(0o700)
        study.new_study(self.first, 10, 71)
        self.original = study.load_plan(self.first)
        args = (self.first, self.original, lab, self.judge, self.old, study.fingerprint, study.accepted)
        control.execute("preflight", *args)
        self.assertEqual(control.execute("run", *args, ordinal=1), "failed")
        self.assertEqual(ledger.budget()["spent"], 1)
        self.assertEqual(control.execute("run", *args, ordinal=2), "ok")
        self.assertEqual(ledger.budget()["spent"], 2)
        self.before = tree_hash(self.first)
        self.first_charges = ledger.budget()["attempts"]
        self.args = self.second, self.first, self.old, self.new, lab, self.judge

    def preflight(self):
        continuation.preflight(*self.args)
        self.assertEqual(ledger.budget()["spent"], 2)

    def launch(self):
        entries = ledger.budget()["attempts"]
        ordinal = len(entries) + int(bool(entries[-1]["result"]))
        return continuation.run(*self.args, ordinal=ordinal)

    def complete(self):
        for n in range(ledger.budget()["spent"] + 1, 11):
            self.assertEqual(self.launch(), "ok")
            self.assertEqual(ledger.budget()["spent"], n)

    def check_complete(self):
        charges = ledger.budget()["attempts"]
        self.assertEqual(charges[:2], self.first_charges)
        self.assertEqual(tree_hash(self.first), self.before)
        self.assertEqual([c["n"] for c in charges], list(range(1, 11)))
        self.assertEqual(len({c["trial"] for c in charges}), 10)
        self.assertEqual([(c["app"], c["arm"], c["pair"]) for c in charges],
                         [(r["case"], r["arm"], r["pair"])
                          for r in control.ordered(self.original)])
        with self.assertRaisesRegex(ValueError, "No more launches"):
            self.launch()

    def test_only_replacement_hash_and_exact_suffix(self):
        self.preflight()
        self.preflight()
        child = load(self.second / "plan.json")
        self.assertEqual(child["blocks"], self.original["blocks"][1:])
        self.assertNotEqual(child["blocks"], study.schedule(8, 71))
        self.assertEqual(child["blocks"][-1]["pair"], 2)
        self.assertEqual(child["blocks"][-1]["order"], ["control", "atc"])
        self.assertEqual(child["blocks"][-1]["seed"], 1276600986)
        self.assertEqual(child["files"], {**self.original["files"],
                                         "continuation.py": sha256(continuation.SOURCE),
                                         "continuation_host.py": sha256(continuation.HOST_SOURCE)})
        parent = load(self.first / "freeze.json")
        child_freeze = load(self.second / "freeze.json")
        self.assertEqual(child_freeze, dict(parent, plan=ledger.digest(child), spent=2,
                         host=dict(parent["host"], atc_sha256=sha256(self.new))))
        self.complete()
        self.check_complete()
        report, code = continuation.report(self.second, self.first, True)
        self.assertEqual(code, 1)
        self.assertEqual(report["scope"], "descriptive_by_build")
        self.assertIsNone(report["all_meet_target"])
        self.assertEqual(report["original_atc_sha256"], sha256(self.old))
        self.assertEqual(report["replacement_atc_sha256"], sha256(self.new))
        first_pair = report["original"]["workloads"]["ripgrep"]
        self.assertEqual(first_pair["pair"], 1)
        self.assertEqual(first_pair["atc"]["failures"], 1)
        self.assertEqual(first_pair["atc"]["total_charged_seconds"],
                         next(control.rows(self.first))["seconds"])
        self.assertNotIn("time_ratio", first_pair)
        self.assertEqual(report["continuation"]["workloads"]["ripgrep"]["pair"], 2)
        self.assertEqual(set(report["continuation"]["workloads"]), set(study.CASES))

    def test_binary_controller_and_source_drift(self):
        self.new.write_text(self.old.read_text())
        with self.assertRaises(ValueError):
            self.preflight()
        self.new.write_text("new")
        self.preflight()
        for file in (self.old, self.new, self.judge):
            with self.subTest(file.name):
                before = file.read_bytes()
                file.write_bytes(b"changed")
                with self.assertRaises(ValueError):
                    self.launch()
                file.write_bytes(before)
        with patch.object(continuation, "SOURCE", self.judge), self.assertRaises(ValueError):
            self.launch()
        with patch.object(OfflineHost, "resources", {"cpu": 8}), self.assertRaises(ValueError):
            self.launch()
        self.assertEqual(ledger.budget()["spent"], 2)

    def test_parent_row_digest_is_required_after_freeze(self):
        self.preflight()
        stream = self.first / "results.jsonl"
        stream.write_text(stream.read_text().replace('"tokens": 90', '"tokens": 91'))
        with self.assertRaisesRegex(ValueError, "Original launch"):
            self.launch()
        self.assertEqual(ledger.budget()["spent"], 2)

    def test_original_telemetry_is_required_before_freeze(self):
        trace = self.first / "ripgrep-1-atc" / "telemetry" / "added"
        trace.write_text("drift")
        with self.assertRaisesRegex(ValueError, "accounting"):
            self.preflight()
        self.assertFalse((self.second / "freeze.json").exists())

    def test_other_plan_charge_cannot_be_skipped(self):
        self.preflight()
        with ledger.exclusive(1) as con:
            ledger.start(con, "extra", "other", "gojq", 1, "atc")
        with self.assertRaisesRegex(ValueError, "another study"):
            self.launch()
        self.assertEqual(ledger.budget()["spent"], 3)

    def test_lock_prevents_concurrent_preflight(self):
        with ledger.exclusive(8):
            with self.assertRaisesRegex(ValueError, "Another study"):
                self.preflight()
        self.assertEqual(ledger.budget()["spent"], 2)

    def test_no_reissue_after_torn_row(self):
        self.preflight()
        original = control.run_one

        def abort(con, stream, host, folder, plan, frozen, cache, judge, identity, sessions, gate):
            if ledger.budget()["spent"] == 4:
                ledger.start(con, "lost-reply", ledger.digest(plan), identity["case"],
                             identity["pair"], identity["arm"])
                stream.write('{"trial":"lost-')
                raise InterruptedError()
            return original(con, stream, host, folder, plan, frozen, cache, judge, identity,
                            sessions, gate)

        with patch.object(control, "run_one", side_effect=abort), self.assertRaises(InterruptedError):
            self.launch()
            self.launch()
            self.launch()
        self.assertEqual(ledger.budget()["spent"], 5)
        before = ledger.budget()["attempts"][:4]
        self.assertEqual(self.launch(), "invalid")
        self.assertEqual(ledger.budget()["spent"], 5)
        self.complete()
        self.check_complete()
        charges = ledger.budget()["attempts"]
        self.assertEqual(charges[:4], before)
        self.assertEqual(charges[4]["trial"], "lost-reply")
        self.assertEqual(charges[4]["result"], "invalid")
        self.assertEqual((self.second / "partial-lost-reply.jsonl").read_text(), '{"trial":"lost-')
        report, code = continuation.report(self.second, self.first, True)
        self.assertEqual(code, 2)
        self.assertEqual(report["scope"], "inconclusive")

    def test_reconcile_tenth_commit_without_relaunch(self):
        self.preflight()
        original = ledger.finish

        def abort(con, row):
            if row["ordinal"] == 10:
                raise InterruptedError()
            return original(con, row)

        with patch.object(ledger, "finish", side_effect=abort), self.assertRaises(InterruptedError):
            self.complete()
        self.assertEqual(ledger.budget()["spent"], 10)
        self.assertIsNone(ledger.budget()["attempts"][-1]["result"])
        with patch.object(control, "run_one", side_effect=AssertionError("duplicate")):
            self.launch()
        self.check_complete()
        self.assertEqual(ledger.budget()["attempts"][-1]["result"], "ok")

    def test_incomplete_worker_forfeit_remains_charged_and_inconclusive(self):
        class Forfeit(Team):
            def turn(self, index, role, argv, prompt):
                if self.arm == "control" and role == "W3":
                    self.ready.wait()
                    raise RuntimeError("synthetic thread startup failure")
                return super().turn(index, role, argv, prompt)

        first, second = self.lab / "partial", self.lab / "suffix"
        with patch.object(ledger, "LEDGER", self.lab / "forfeit" / "audit.sqlite"):
            study.new_study(first, 10, 71)
            args = (first, study.load_plan(first), self.lab, self.judge, self.old,
                    study.fingerprint, study.accepted)
            with patch.object(control, "Trial", Forfeit):
                control.execute("preflight", *args)
                self.assertEqual(control.execute("run", *args, ordinal=1), "failed")
                with self.assertRaisesRegex(RuntimeError, "synthetic thread startup failure"):
                    control.execute("run", *args, ordinal=2)
            lost = list(control.rows(first))[1]
            self.assertEqual(lost["result"], "invalid")
            self.assertNotIn("tokens", lost)
            self.assertEqual(lost["metered_tokens"], 60)
            self.assertEqual(ledger.budget()["spent"], 2)
            suffix_args = (second, first, self.old, self.new, self.lab, self.judge)
            continuation.preflight(*suffix_args)
            for ordinal in range(3, 11):
                continuation.run(*suffix_args, ordinal=ordinal)
            self.assertEqual(ledger.budget()["spent"], 10)
            self.assertEqual(list(control.rows(first))[1], lost)
            report, status = continuation.report(second, first, True)
            self.assertIsNone(report["all_meet_target"])
            self.assertEqual(status, 2)
            self.assertEqual(report["scope"], "inconclusive")
            self.assertNotIn("tokens", report["original"]["results"][1])
            self.assertEqual(report["original"]["results"][1]["metered_tokens"], 60)
            self.assertEqual(set(report["continuation"]["workloads"]), set(study.CASES))

    def test_scoped_bootstrap_and_marker_ownership(self):
        root = self.lab / "private-fixture"
        port = root / "input/port"
        port.mkdir(parents=True)
        original = control.Trial, continuation_host.study_host.Trial, codex_team.submit
        with continuation_host.installed():
            trial = control.Trial(None, root, "control", "sim", "", 10, "ripgrep")
            for name in continuation_host.NAMES:
                self.assertEqual((port / name).stat().st_mode & 0o777, 0o555)
            (port / "source.go").write_text("package main\n")
            output = self.lab / "output"
            output.mkdir()
            self.assertTrue(codex_team.submit(port, output, "ripgrep"))
            self.assertEqual(sorted(p.name for p in output.iterdir()), ["source.go"])
            (port / ".git").rename(port / "moved")
            (port / ".git").mkdir()
            with self.assertRaises(ValueError):
                codex_team.submit(port, output, "ripgrep")
            self.assertTrue((port / ".git").is_dir())
            self.assertEqual(trial.arm, "control")
        self.assertEqual(original, (control.Trial, continuation_host.study_host.Trial, codex_team.submit))


@unittest.skipUnless(all(os.environ.get(name) for name in ("STUDY_TEST_IMAGES", "STUDY_CACHE", "STUDY_ATC")),
                     "provide offline STUDY_TEST_IMAGES, STUDY_CACHE and STUDY_ATC")
class ConcurrentClientTests(unittest.TestCase):
    """Four airgapped client processes against a synthetic HTTP fixture per arm."""
    def test_four_clients_in_both_arms(self):
        self.clients = client_tools()
        self.atc = Path(os.environ["STUDY_ATC"]).resolve(strict=True)
        self.targets = {"ripgrep": target(Path(os.environ["STUDY_TEST_IMAGES"]), "ripgrep")}
        for arm in ("control", "atc"):
            with self.subTest(arm=arm), tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                prepare("ripgrep", Path(os.environ["STUDY_CACHE"]), root / "input")
                trial = continuation_host.Trial(self, root, arm, "simulated", "", time.monotonic()+150,
                                                "ripgrep")
                trial.bootstrap()
                trial.probe_access()
                trial.meter = Meter(root, root / "traces", "simulated", arm, provider="fixture")
                barrier = threading.Barrier(4, timeout=30)
                for role in codex_team.WORKERS:
                    (root / role / "probe").write_text("synthetic")
                    script = (HERE / "offline_codex.py").read_text()
                    # Keep the four writes disjoint and avoid Git mutations
                    # in the treatment. Model responses remain local and fixed.
                    shell = "echo success >> port/tested\ngit add port/tested\ngit commit -qm smoke"
                    self.assertIn(shell, script)
                    script = script.replace(shell, f"echo success >> port/tested-{role}")
                    (root / f"input/port/{role}.py").write_text(script)

                def probe(index):
                    role = codex_team.WORKERS[index]
                    args = codex_team.command(role, "/workspace")
                    barrier.wait()
                    lines = trial.exec(["python3", "-IB", f"/workspace/port/{role}.py", *args[2:]],
                                       client=True, online=False, auth=False, role=role, index=index+1)
                    message, record = codex_team.parse_events(lines.splitlines(), role)
                    trial.meter.reconcile(index + 1, record)
                    self.assertEqual(message, "fixture")
                    self.assertEqual((root / f"input/port/tested-{role}").read_text(), "success\n")
                    return record["thread"]

                with ThreadPoolExecutor(max_workers=4) as pool:
                    threads = list(pool.map(probe, range(4)))
                self.assertEqual(len(set(threads)), 4)
                self.assertEqual(trial.meter.finish()["tokens"], 1200)
                output = root / "output"
                output.mkdir()
                self.assertTrue(trial.package(codex_team.submit, root / "input/port", output, "ripgrep"))
                self.assertFalse(set(continuation_host.NAMES) & {p.name for p in output.iterdir()})


if __name__ == "__main__":
    unittest.main()
