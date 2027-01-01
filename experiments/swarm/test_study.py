"""Offline harness checks. The synthetic numbers here are not performance evidence."""

import contextlib
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import codex_team as team
from fixtures import CASES, HERE, prepare, profile
from port.reference import process
from port_cases import cases, verify
from study import accepted, fingerprint, load_plan, new_study, schedule, score
import study_control as controller
import study_ledger as ledger

GRADE = dict(clean_build=True, native_tests=True, standalone=True,
             cross_module_review=True, scope_preserved=True, implementation_files=10,
             subsystems=6, integration_scenarios=3, groups_passed=8,
             held_out_passed=110, held_out_total=110)


def sample(runs=10):
    plan = dict(blocks=schedule(runs, 17), runs=runs, seed=17, seconds=100)
    rows = [dict(case=b["case"], pair=b["pair"], arm=arm, result="ok",
                 seconds=10 if arm == "control" else 7, grade=GRADE,
                 tokens=100 if arm == "control" else 80)
            for b in plan["blocks"] for arm in b["order"]]
    return plan, rows


class Rehearsal:
    """Pure fixture transport. No model process, account or network access."""
    rewrites = False
    rework = False

    def __init__(self, host, root, arm, trial, version, deadline, app=None, job=None):
        self.host, self.root, self.arm = host, root, arm
        self.trial, self.version = trial, version
        self.ready = threading.Barrier(4, timeout=5)
        self.calls = []
        self.meter = self
        self.turns = []
        self.traces = (job or root) / "telemetry"
        self.traces.mkdir()

    def reconcile(self, index, record):
        record["turn_id"] = f"turn-{self.trial}-{index}"

    def stop(self, exc):
        self.fault = exc

    def package(self, submit, target, output, case):
        return submit(target, output, case)

    def coordination(self):
        return dict(checkpoints=4, clean=True, workspace_checked=True, tasks_checked=4)

    def finish(self):
        reply = dict(trial=self.trial, closed=True, tokens=15*len(self.turns),
                     turns=sorted(self.turns, key=lambda t: t["index"]),
                     raw_sha256=controller.tree_hash(self.traces))
        if self.host and self.host.change:
            self.host.change(reply)
        return reply

    def bootstrap(self):
        source = self.root / "input"
        for args in (["init", "-q", "-b", "main"], ["add", "-f", "TASK.md"],
                     ["commit", "-qm", "Benchmark input"]):
            subprocess.run(["git", *args], cwd=source, check=True, env=dict(
                PATH=os.environ["PATH"], HOME=str(self.root), GIT_CONFIG_GLOBAL=os.devnull,
                GIT_CONFIG_NOSYSTEM="1", GIT_AUTHOR_NAME="Trial", GIT_AUTHOR_EMAIL="t@example.invalid",
                GIT_COMMITTER_NAME="Trial", GIT_COMMITTER_EMAIL="t@example.invalid"))

    def turn(self, index, role, argv, prompt):
        if (argv[:2] != ["codex", "exec"] or role != prompt.split("Your label is ")[1].split(".")[0]
                or ("atc init" in prompt) != (self.arm == "atc")
                or ("task note ID TEXT" in prompt) != (self.arm == "atc")
                or ("diff --mine" in prompt) != (self.arm == "atc")):
            raise ValueError("Mismatched simulated session")
        thread = f"{self.trial}_{role}"
        if index >= 5 and argv[-3:] != ["resume", thread, "-"]:
            raise ValueError("Follow-up did not resume the original thread")
        if role != "lead":
            self.ready.wait()
        elif "resume" in argv:
            (self.root / "input/port/answer").write_text("demo")
            if self.rewrites:
                (self.root / "input/TASK.md").write_text("changed")
        self.calls.append((index, role))
        self.turns.append(dict(index=index, role=role, thread=thread,
            input_tokens=10, output_tokens=5, model=team.MODEL, effort=team.EFFORT[role],
            turn_id=f"turn-{self.trial}-{index}", responses=1, service_tier="default"))
        message = "REWORK" if 0 < index <= self.rework * 5 and role == "lead" else "ok"
        events = [
            {"type": "thread.started", "thread_id": thread},
            {"type": "item.completed", "item": {"type": "command_execution", "exit_code": 0,
                                                "command": "atc status" if self.arm == "atc" else "git status"}},
            {"type": "item.completed", "item": {"type": "agent_message", "text": message}},
            {"type": "turn.completed", "usage": {"input_tokens": 10, "output_tokens": 5}},
        ]
        return (json.dumps(event) for event in events)


class SimulatedHost:
    change = None

    def __init__(self, path):
        self.path = path

    def pins(self):
        return dict(transport="fixture")

    def preflight(self, plan, spent, grading, inputs):
        return dict(**self.pins(), versions={"codex": "simulated"})


class StudyTests(unittest.TestCase):
    def test_balanced_app_pairs_only(self):
        self.assertEqual(set(CASES), {"gojq", "ripgrep", "credo", "commitlint"})
        for seed in range(25):
            blocks = schedule(10, seed)
            self.assertEqual(blocks, schedule(10, seed))
            self.assertEqual(len(blocks), 5)
            self.assertEqual(blocks[:4], schedule(8, seed))
            self.assertEqual({b["case"] for b in blocks[:4]}, set(CASES))
            self.assertEqual(sum(b["order"][0] == "atc" for b in blocks[:4]), 2)
            first = next(b for b in blocks[:4] if b["case"] == blocks[-1]["case"])
            self.assertEqual(blocks[-1]["order"], first["order"][::-1])
            self.assertEqual(blocks[-1]["pair"], 2)
            self.assertNotEqual(blocks[-1]["seed"], first["seed"])
        for count in (2, 5, 9, 11, 12, 160):
            with self.assertRaises(ValueError):
                schedule(count, 17)

    def test_plan_budget_is_checked_before_launch(self):
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp) / "study"
            new_study(folder, 10, 17)
            plan = load_plan(folder)
            self.assertEqual(plan["runs"], 10)
            self.assertNotIn("seconds", plan)
            plan["blocks"].append(plan["blocks"][0])
            (folder / "plan.json").write_text(json.dumps(plan))
            with self.assertRaises(ValueError):
                load_plan(folder)

    def test_quality_gate(self):
        self.assertTrue(accepted(GRADE))
        for k, value in dict(implementation_files=1, subsystems=4, standalone=False,
                             integration_scenarios=2, groups_passed=7, held_out_passed=109).items():
            self.assertFalse(accepted({**GRADE, k: value}))

    def test_short_study_is_descriptive(self):
        result = score(*sample())
        self.assertEqual(result["scope"], "descriptive_only")
        self.assertEqual(result["team_runs"], 10)
        self.assertNotIn("upper95", result["workloads"]["gojq"])

    def test_each_workload_must_pass(self):
        plan, rows = sample()
        self.assertTrue(score(plan, rows)["all_meet_target"])
        for row in rows:
            if row["arm"] == "atc" and row["case"] == "credo":
                row["seconds"] = 11
        result = score(plan, rows)
        self.assertFalse(result["all_meet_target"])
        self.assertAlmostEqual(result["workloads"]["credo"]["time_ratio"], 1.1)

    def test_failure_is_charged_and_blocks_quality_regression(self):
        plan, rows = sample()
        lost = next(r for r in rows if r["arm"] == "atc" and r["pair"] == 2)
        lost["result"] = "timeout"
        report = score(plan, rows)["workloads"][lost["case"]]
        self.assertAlmostEqual(report["time_ratio"], (7 + 100) / 10)
        self.assertFalse(report["meets_target"])

    def test_incomplete_data_refused(self):
        plan, rows = sample()
        for bad in (rows[:-1], rows + rows[:1], [{**rows[0], "tokens": None}, *rows[1:]],
                    [{**rows[0], "result": "judge-timeout"}, *rows[1:]]):
            with self.assertRaises(ValueError):
                score(plan, bad)

    def test_smoke_oracle(self):
        valid = "".join(json.dumps(process(batch)) + "\n" for batch in cases(37))
        self.assertEqual(verify(37, io.StringIO(valid)), 83)
        with self.assertRaises(ValueError):
            verify(37, io.StringIO("{}\n" + valid))
        with self.assertRaises(ValueError):
            verify(37, io.StringIO(valid + "[]\n"))


    def test_codex_launch_and_usage(self):
        from codex_team import TEAM, WORKERS, command, parse_events, validate_usage
        records = []
        for role in ("lead", *WORKERS, "lead"):
            resume = role if records and role == "lead" else None
            argv = command(role, "/workspace", resume)
            self.assertEqual(argv[:2], ["codex", "exec"])
            self.assertEqual(argv[argv.index("--model")+1], "gpt-6.2-sol")
            self.assertEqual(argv[argv.index("--effort")+1], "xhigh" if role == "lead" else "high")
            self.assertEqual("--no-subagents" in argv, not resume)
            self.assertEqual("--no-read-memories" in argv, not resume)
            if resume:
                self.assertEqual(argv[-3:], ["resume", "lead", "-"])
            lines = [
                {"type": "thread.started", "thread_id": role},
                {"type": "item.completed", "item": {"type": "agent_message", "text": "ok"}},
                {"type": "turn.completed", "usage": {"input_tokens": 80, "cached_input_tokens": 55,
                                                     "output_tokens": 20, "reasoning_output_tokens": 15}},
            ]
            _, info = parse_events(map(json.dumps, lines), role, resume)
            records.append(info)
        usage = dict(team=TEAM, codex_version="test", tokens=600, turns=records)
        self.assertEqual(validate_usage(usage), 600)
        with self.assertRaises(RuntimeError):
            parse_events(map(json.dumps, lines[:-1]), "lead")
        records[1]["requested_effort"] = "xhigh"
        with self.assertRaises(ValueError):
            validate_usage(usage)

    def test_controller_with_stubbed_codex(self):
        for arm in ("control", "atc"):
            for rework, tamper in ((0, False), (1, False), (1, True), (3, False)):
                with tempfile.TemporaryDirectory() as temp:
                    root = Path(temp)
                    source = root / "input"
                    (source / "port").mkdir(parents=True)
                    (source / "TASK.md").write_text("fixture")
                    host = Rehearsal(None, root, arm, "fixture", "simulated", 0)
                    host.rework, host.rewrites = rework, tamper
                    result = team.run(arm, "gojq", "92", source, root / "out", root / "usage",
                                      host=host)
                    self.assertEqual(result, int(tamper))
                    usage = json.loads((root / "usage").read_text())
                    self.assertEqual(team.validate_usage(usage), 90 + 75 * rework)
                    self.assertEqual(len(host.calls), 6 + 5 * rework)
                    self.assertEqual(team.attest(usage, host.finish(), "fixture", {}),
                                     90 + 75 * rework)
                    if not tamper:
                        self.assertEqual((root / "out/answer").read_text(), "demo")
                    else:
                        self.assertFalse((root / "out").exists())

    def test_seed_71_and_pair_reporting(self):
        repeat = schedule(10, 71)[-1]
        self.assertEqual(repeat["case"], "ripgrep")
        plan, rows = sample()
        case = rows[-1]["case"]
        report = score(plan, rows)["workloads"][case]
        self.assertEqual([r["pair"] for r in report["by_pair"]], [1, 2])
        self.assertNotEqual(report["by_pair"][0]["first"], report["by_pair"][1]["first"])
        for row in rows:
            if row["arm"] == "atc":
                row["result"] = "failed"
        report = score(plan, rows)["workloads"][case]
        self.assertNotIn("time_ratio", report)
        self.assertIsNone(report["atc"]["tokens_per_success"])
        self.assertEqual(report["atc"]["total_tokens"], 160)
        self.assertEqual(report["atc"]["total_charged_seconds"], 200)

    def test_profile_and_judge_counts(self):
        import tomllib
        for name in CASES:
            config = tomllib.loads(profile(name))
            self.assertEqual(config["quick"]["cwd"], "port")
            self.assertEqual(config["quick"]["command"][0], {
                "gojq": "cargo", "ripgrep": "go", "credo": "npm", "commitlint": "env"}[name])
            self.assertIn("cd port", config["checks"]["all"]["command"][-1])
        for field, bad in (("held_out_total", 110.0), ("subsystems", True),
                           ("implementation_files", 10.1), ("groups_passed", "8")):
            self.assertFalse(accepted({**GRADE, field: bad}))
        self.assertFalse(accepted(None))
        self.assertFalse(accepted({}))

    def test_submission_cannot_include_external_bytes(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            target = root / "port"
            target.mkdir()
            private = root / "private"
            private.write_text("private")
            for link in ("symlink", "hardlink", "fifo"):
                path = target / link
                if link == "symlink":
                    path.symlink_to(private)
                elif link == "hardlink":
                    os.link(private, path)
                else:
                    os.mkfifo(path)
                out = root / link
                out.mkdir()
                self.assertFalse(team.submit(target, out, "ripgrep"))
                self.assertFalse(any(out.iterdir()))
                path.unlink()

    def test_driver_cannot_skip_study_controller(self):
        result = subprocess.run([sys.executable, "-B", HERE / "codex_team.py", "control",
                                 "gojq", "1", "in", "out", "usage"], capture_output=True,
                                 env={"PATH": "/nonexistent"})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"study.py", result.stderr)

    def test_no_overwrite(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            prepare("port", root, root / "sample")
            with self.assertRaises(FileExistsError):
                prepare("port", root, root / "sample")


class AdmissionTests(unittest.TestCase):
    """Offline execution through the real admission, audit and scoring path."""

    def setUp(self):
        self.enterContext(contextlib.redirect_stdout(io.StringIO()))
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = root = Path(self.temp.name)
        self.enterContext(patch.object(ledger, "LEDGER", root / "audit" / "credit.sqlite"))
        self.enterContext(patch.object(controller, "Host", SimulatedHost))
        self.enterContext(patch.object(controller, "Trial", Rehearsal))
        self.enterContext(patch.object(controller, "prepare", self.fixture))
        self.enterContext(patch.dict(os.environ, ATC_JUDGE_DIR=str(root)))
        self.folder = root / "first"
        new_study(self.folder, 10, 71)
        self.plan = load_plan(self.folder)
        self.judge = root / "judge"
        self.judge.write_text("""#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
if sys.argv[1] == "--preflight":
    print(json.dumps({"ready": True, "freeze_sha256": "c"*64, "target_sha256": {}, "cases": %r}))
elif sys.argv[1] == "--contract":
    print("offline rehearsal " + sys.argv[2])
else:
    assert os.environ["ATC_JUDGE_FREEZE_SHA256"] == "c"*64
    assert (Path(sys.argv[3]) / "answer").read_text() == "demo"
    assert not (Path(sys.argv[3]).parent / "input").exists()
    assert "ATC_STUDY_HOST" not in os.environ
    sys.path.insert(0, %r)
    from judge.common import tree_hash
    grade = dict(%r, submission_sha256=tree_hash(Path(sys.argv[3])))
    Path(sys.argv[4]).write_text(json.dumps(grade))
""" % ({app: [str(b["seed"]) for b in self.plan["blocks"] if b["case"] == app]
        for app in CASES}, str(HERE), dict(GRADE, evidence_sha256="d"*64,
                                           freeze_sha256="c"*64, review_seconds=1)))
        self.judge.chmod(0o700)

    @staticmethod
    def fixture(name, cache, destination, *, policy):
        (destination / "port").mkdir(parents=True)
        (destination / "TASK.md").write_text(policy)
        (destination / "reference").mkdir()
        (destination / "reference" / name).write_text("fixture")

    def act(self, action, config=True, ordinal=1):
        return controller.execute(action, self.folder, self.plan, self.root, self.judge,
                                  self.root if config else None, fingerprint, accepted, ordinal=ordinal)

    def test_preflight_no_charge_or_unmetered_launch(self):
        with self.assertRaisesRegex(ValueError, "preflight"):
            self.act("run")
        with self.assertRaisesRegex(ValueError, "host"):
            self.act("preflight", config=False)
        self.act("preflight")
        self.assertEqual(ledger.budget()["spent"], 0)
        self.assertFalse(ledger.LEDGER.exists())
        self.judge.write_text(self.judge.read_text() + "\n# drift\n")
        with self.assertRaisesRegex(ValueError, "changed"):
            self.act("run")
        self.assertEqual(ledger.budget()["spent"], 0)

    def test_frozen_schedule_through_scoring_and_tamper_detection(self):
        self.act("preflight")
        for ordinal in range(1, 11):
            self.act("run", ordinal=ordinal)
            self.assertEqual(ledger.budget()["spent"], ordinal)
        verified = controller.verified(self.folder, self.plan, accepted)
        self.assertEqual(len(verified), 10)
        self.assertEqual({row["result"] for row in verified}, {"ok"})
        self.assertEqual(len({row["trial"] for row in verified}), 10)
        self.assertEqual(ledger.budget()["remaining"], 0)
        report = score(self.plan, verified)
        self.assertEqual(report["workloads"]["ripgrep"]["atc"]["total_tokens"], 180)
        self.assertEqual(report["workloads"]["ripgrep"]["control"]["total_review_seconds"], 2)
        audit = controller.audit(self.folder)
        self.assertTrue(all(row["matches_ledger"] for row in audit["results"]))
        with self.assertRaisesRegex(ValueError, "remaining"):
            with ledger.exclusive(1):
                self.fail("An eleventh launch was allowed")
        first = verified[0]
        job = self.folder / "{case}-{pair}-{arm}".format(**first)
        answer = job / "submission/answer"
        answer.write_text("changed")
        with self.assertRaisesRegex(ValueError, "submission"):
            controller.verified(self.folder, self.plan, accepted)
        answer.write_text("demo")
        path = self.folder / "results.jsonl"
        lines = list(controller.rows(self.folder))
        lines[0]["tokens"] += 1
        path.write_text("".join(json.dumps(row) + "\n" for row in lines))
        with self.assertRaisesRegex(ValueError, "evidence"):
            controller.verified(self.folder, self.plan, accepted)
        self.assertFalse(controller.audit(self.folder)["results"][0]["matches_ledger"])

    def test_missing_effective_model_preserves_charge_and_invalidates(self):
        self.act("preflight")
        with patch.object(SimulatedHost, "change", lambda self, reply: reply["turns"][2].pop("model")):
            with self.assertRaises((ValueError, KeyError)):
                self.act("run")
        self.assertEqual(ledger.budget()["spent"], 1)
        results = controller.audit(self.folder)["results"]
        self.assertEqual(len(results), 1)
        self.assertEqual(results[0]["result"], "invalid")
        self.assertEqual(results[0]["metered_tokens"], 90)
        self.assertEqual(results[0]["reported_tokens"], 90)
        self.assertNotIn("tokens", results[0])
        self.assertTrue(results[0]["matches_ledger"])
        with self.assertRaisesRegex(ValueError, "Incomplete"):
            controller.verified(self.folder, self.plan, accepted)
        self.folder = self.root / "other"
        new_study(self.folder, 10, 71)
        with self.assertRaisesRegex(ValueError, "remaining"):
            self.act("preflight")

    def test_ledger_lock_and_interrupted_launch(self):
        with ledger.exclusive(10) as con:
            with self.assertRaisesRegex(ValueError, "Another study"):
                with ledger.exclusive(10):
                    self.fail("Parallel controller acquired the ledger")
            probe = """
from pathlib import Path
import study_ledger as ledger
import sys
ledger.LEDGER = Path(sys.argv[1])
try:
    with ledger.exclusive(1):
        raise SystemExit("unexpected concurrent admission")
except ValueError as exc:
    if "Another study" not in str(exc):
        raise
"""
            subprocess.run([sys.executable, "-B", "-c", probe, ledger.LEDGER], cwd=HERE, check=True)
            self.assertEqual(ledger.start(con, "lost", "digest", "gojq", 1, "atc"), 1)
        with patch.dict(os.environ, HOME=str(self.root / "another-home")):
            self.assertEqual(ledger.budget()["remaining"], 9)
            self.assertIsNone(ledger.budget()["attempts"][0]["result"])
            with self.assertRaisesRegex(ValueError, "unresolved"):
                with ledger.exclusive(8):
                    self.fail("Ambiguous prior launch ignored")

    def test_resume_keeps_charged_prefix_and_abandoned_trial(self):
        self.act("preflight")
        real = controller.run_one

        def interrupt(con, results, host, folder, plan, frozen, cache, judge, row, sessions, gate):
            if ledger.budget()["spent"] == 3:
                ledger.start(con, "interrupted", frozen["plan"], row["case"], row["pair"], row["arm"])
                raise InterruptedError()
            return real(con, results, host, folder, plan, frozen, cache, judge, row, sessions, gate)

        with patch.object(controller, "run_one", side_effect=interrupt):
            with self.assertRaises(InterruptedError):
                for ordinal in range(1, 5):
                    self.act("run", ordinal=ordinal)
        before = list(controller.rows(self.folder))
        self.assertEqual(len(before), 3)
        self.assertEqual(ledger.budget()["spent"], 4)
        self.assertEqual(self.act("run", ordinal=4), "invalid")
        self.assertEqual(ledger.budget()["spent"], 4)
        with self.assertRaisesRegex(ValueError, "ordinal"):
            self.act("run", ordinal=4)
        for ordinal in range(5, 11):
            self.act("run", ordinal=ordinal)
        after = list(controller.rows(self.folder))
        self.assertEqual(len(after), 10)
        self.assertEqual(after[:3], before)
        self.assertEqual(after[3]["result"], "invalid")
        self.assertEqual(after[3]["trial"], "interrupted")
        self.assertEqual([r["ordinal"] for r in after], list(range(1, 11)))
        self.assertEqual(len({r["trial"] for r in after}), 10)
        self.assertEqual(ledger.budget()["remaining"], 0)
        with self.assertRaisesRegex(ValueError, "suffix"):
            self.act("run")

    def test_no_coordination_evidence_cannot_win(self):
        plan, data = sample()
        data[0]["coordination"] = dict(review_required=True)
        self.assertFalse(score(plan, data)["all_meet_target"])
        self.assertTrue(score(plan, data)["workloads"][data[0]["case"]]["coordination_review_required"])

    def test_command_signals_and_reroute(self):
        events = [
            dict(type="thread.started", thread_id="worker"),
            dict(type="item.completed", item=dict(type="command_execution", exit_code=4,
                command="/bin/sh -c 'atc --as W1 claim f'", aggregated_output="f held by W2 on task 1")),
            dict(type="item.completed", item=dict(type="agent_message", text="example")),
            dict(type="turn.completed", usage=dict(input_tokens=4, output_tokens=2)),
        ]
        _, record = team.parse_events(map(json.dumps, events), "W1")
        self.assertEqual(record["contention_signals"], 1)
        self.assertEqual(record["vcs_signals"], dict(atc=1, git=0))
        for item in (dict(type="error", message="model rerouted: requested -> other"),
                     dict(type="sub_agent_activity"), dict(type="web_search")):
            bad = [events[0], dict(type="item.completed", item=item), *events[1:]]
            with self.assertRaises(RuntimeError):
                team.parse_events(map(json.dumps, bad), "W1")

    def test_exact_metering_and_early_timeout(self):
        import copy
        usage = dict(team=team.TEAM, codex_version="simulated", tokens=90, turns=[])
        hosted = SimulatedHost(None)
        metered = []
        for i, role in enumerate((*team.ROUND, "lead")):
            common = dict(role=role, thread=role, index=i, input_tokens=10, output_tokens=5,
                          turn_id=f"turn-{i}", responses=1)
            metered.append(dict(common, model=team.MODEL, effort=team.EFFORT[role],
                                service_tier="default"))
            usage["turns"].append(dict(common, requested_model=team.MODEL,
                                       requested_effort=team.EFFORT[role]))
        receipt = dict(turns=metered, trial="mock", raw_sha256="b"*64, closed=True, tokens=90)
        self.assertEqual(team.attest(usage, receipt, "mock", hosted.pins()), 90)
        for key, value in (("model", "other"), ("effort", "low"), ("role", "lead"),
                           ("service_tier", "wrong"), ("output_tokens", 4), ("thread", "lead")):
            shadow = copy.deepcopy(receipt)
            shadow["turns"][2][key] = value
            with self.assertRaises(ValueError):
                team.attest(usage, shadow, "mock", hosted.pins())
        receipt["turns"] = receipt["turns"][:2]
        receipt["tokens"] = 30
        usage["turns"] = usage["turns"][:1]
        usage["issued"] = [0, 1, 2, 3, 4]
        with self.assertRaises(ValueError):
            team.attest(usage, receipt, "mock", hosted.pins())
        self.assertEqual(team.attest(usage, receipt, "mock", hosted.pins(), interrupted=True), 30)

    def test_no_duplicate_session_or_usage_events(self):
        start = dict(type="thread.started", thread_id="a")
        done = dict(type="turn.completed", usage=dict(input_tokens=10, output_tokens=5))
        answer = dict(type="item.completed", item=dict(type="agent_message", text="demo"))
        for sequence in ([start, start, answer, done], [start, answer, done, done],
                         [start, answer, dict(done, model="unexpected")],
                         [start, answer, dict(done, usage=dict(done["usage"], cached_input_tokens=11))],
                         [start, answer, dict(done, usage=dict(input_tokens=0, output_tokens=0))]):
            with self.assertRaises(RuntimeError):
                team.parse_events(map(json.dumps, sequence), "lead")
        sanitized = controller.safe_receipt(dict(turns=[dict(index=1, prompt="private")],
                                                output="private"))
        self.assertNotIn("private", json.dumps(sanitized))

    def test_real_interruption_keeps_original_fault_and_partial_receipt(self):
        now = time.monotonic()
        simulated = SimpleNamespace(monotonic=lambda: now)

        class Timeout(Rehearsal):
            def turn(self, index, role, argv, prompt):
                nonlocal now
                answer = super().turn(index, role, argv, prompt)
                if index == 5:
                    now += 10001
                    raise KeyboardInterrupt()
                return answer

        self.act("preflight")
        frozen = controller.load(self.folder / "freeze.json")
        identity = next(controller.ordered(self.plan))
        host = SimulatedHost(None)
        with ledger.exclusive(10) as con, (self.folder / "results.jsonl").open("x") as stream:
            with patch.object(controller, "Trial", Timeout), patch.object(controller, "time", simulated), \
                    self.assertRaises(KeyboardInterrupt):
                controller.run_one(con, stream, host, self.folder, self.plan, frozen, self.root,
                                   self.judge, identity, set(), accepted)
        entry = next(controller.rows(self.folder))
        self.assertEqual(entry["result"], "invalid")
        self.assertEqual(entry["fault"], "KeyboardInterrupt")
        self.assertEqual(entry["metered_tokens"], 90)
        self.assertNotIn("tokens", entry)
        self.assertEqual(entry["reported_tokens"], 75)
        self.assertEqual(ledger.budget()["spent"], 1)

    def test_unbounded_diagnostic_keeps_every_response_beyond_old_thresholds(self):
        now = 1024.0
        simulated = SimpleNamespace(monotonic=lambda: now, time_ns=time.time_ns)

        class LongTrial(Rehearsal):
            rework = 3

            def __init__(self, *args):
                super().__init__(*args)
                if args[5] is not None:
                    raise AssertionError("Team has a deadline")

            def turn(self, index, role, argv, prompt):
                nonlocal now
                events = list(super().turn(index, role, argv, prompt))
                if index == 0:
                    self.turns[0]["input_tokens"] += 9_000_000
                    done = json.loads(events[-1])
                    done["usage"]["input_tokens"] += 9_000_000
                    events[-1] = json.dumps(done)
                    now += 12000
                return iter(events)

            def finish(self):
                result = super().finish()
                result["tokens"] += 9_000_000
                return result

        self.folder = self.root / "diagnostic"
        new_study(self.folder, None, 71, case="ripgrep", arm="atc")
        self.plan = load_plan(self.folder)
        self.assertEqual(list(controller.ordered(self.plan)),
                         [dict(case="ripgrep", arm="atc", seed="565540473", pair=1)])
        self.act("preflight")
        with patch.object(controller, "Trial", LongTrial), patch.object(controller, "time", simulated):
            self.assertEqual(self.act("run"), "ok")
        row, = controller.verified(self.folder, self.plan, accepted)
        self.assertEqual(row["seconds"], 12000)
        self.assertEqual(row["tokens"], 9_000_315)
        self.assertEqual(row["tokens"], row["metered_tokens"])
        self.assertEqual(len(row["usage"]["turns"]), 21)
        report = score(self.plan, [row])
        self.assertEqual(report["scope"], "diagnostic")
        self.assertTrue(report["accepted"])
        self.assertTrue(report["diagnostic_passed"])
        missing = score(self.plan, [dict(row, coordination=dict(review_required=True))])
        self.assertTrue(missing["accepted"])
        self.assertFalse(missing["diagnostic_passed"])
        self.assertTrue(missing["coordination_review_required"])
        self.assertIsNone(report["all_meet_target"])
        with self.assertRaisesRegex(ValueError, "suffix"):
            self.act("run", ordinal=2)
        self.folder = self.root / "copy"
        new_study(self.folder, None, 71, case="ripgrep", arm="atc")
        with self.assertRaisesRegex(ValueError, "already charged"):
            self.act("preflight")
        self.assertEqual(ledger.budget()["spent"], 1)

    def test_historical_plan_is_read_only_and_new_failure_charges_actual_time(self):
        legacy = {k: v for k, v in self.plan.items() if k != "scope"}
        legacy.update(format=2, seconds=7200)
        (self.folder / "plan.json").write_text(json.dumps(legacy))
        self.assertEqual(load_plan(self.folder, current=False), legacy)
        with self.assertRaisesRegex(ValueError, "read-only"):
            load_plan(self.folder)
        plan, rows = sample()
        plan.pop("seconds")
        for row in rows:
            if row["arm"] == "atc":
                row.update(result="failed", seconds=9001)
        detail = score(plan, rows)["workloads"][rows[-1]["case"]]["atc"]
        self.assertEqual(detail["total_charged_seconds"], 18002)
        self.assertIsNone(detail["charged_seconds_per_success"])

    def test_judge_fault_aborts_and_counted_once(self):
        self.judge.write_text(self.judge.read_text().replace(
            '    grade = dict(', '    raise SystemExit(2)\n    grade = dict('))
        self.act("preflight")
        with self.assertRaisesRegex(ValueError, "Judge fault"):
            self.act("run")
        row = next(controller.rows(self.folder))
        self.assertEqual(row["result"], "invalid")
        self.assertEqual(row["tokens"], 90)
        self.assertEqual(ledger.budget()["remaining"], 9)
        self.assertEqual(len(list(controller.rows(self.folder))), 1)

    def test_rejected_submission_keeps_review_and_case_evidence(self):
        script = self.judge.read_text()
        script = script.replace("    Path(sys.argv[4]).write_text(json.dumps(grade))",
                                "    grade['held_out_passed'] -= 1\n"
                                "    Path(sys.argv[4]).write_text(json.dumps(grade))\n"
                                "    raise SystemExit(1)")
        self.judge.write_text(script)
        self.act("preflight")
        self.assertEqual(self.act("run"), "failed")
        self.assertEqual(ledger.budget()["spent"], 1)
        with self.assertRaisesRegex(ValueError, "ordinal"):
            self.act("run")
        self.assertEqual(ledger.budget()["spent"], 1)
        row = next(controller.rows(self.folder))
        self.assertEqual(row["result"], "failed")
        self.assertEqual(row["grade"]["held_out_passed"], 109)
        self.assertEqual(row["review_seconds"], 1)


if __name__ == "__main__":
    unittest.main()
