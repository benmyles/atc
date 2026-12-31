"""Offline harness checks. The synthetic numbers here are not performance evidence."""

import io
import json
from pathlib import Path
import tempfile
import unittest

from fixtures import CASES, prepare
from port.reference import process
from port_cases import cases, verify
from study import accepted, load_plan, new_study, schedule, score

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
            new_study(folder, 10, 17, 120)
            plan = load_plan(folder)
            self.assertEqual(plan["runs"], 10)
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
            self.assertIn("--no-subagents", argv)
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
        from unittest.mock import patch
        from codex_team import run, validate_usage
        from subprocess import CompletedProcess, run as original
        from threading import Barrier

        ready = Barrier(4, timeout=5)

        def simulate(argv, **kw):
            if argv[0] != "codex":
                return original(argv, **kw)
            prompt = kw["input"]
            label = prompt.split("Your label is ")[1].split(".")[0]
            if label != "lead":
                ready.wait()
            elif "resume" in argv:
                (kw["cwd"] / "port" / "answer").write_text("demo")
            events = [
                {"type": "thread.started", "thread_id": label},
                {"type": "item.completed", "item": {"type": "agent_message", "text": "ok"}},
                {"type": "turn.completed", "usage": {"input_tokens": 10, "output_tokens": 5}},
            ]
            return CompletedProcess(argv, 0, "\n".join(map(json.dumps, events)))

        for arm in ("control", "atc"):
            with tempfile.TemporaryDirectory() as temp:
                root = Path(temp)
                source = root / "input"
                (source / "port").mkdir(parents=True)
                (source / "TASK.md").write_text("fixture")
                with patch("codex_team.shutil.which", return_value="mock"), \
                        patch("codex_team.subprocess.check_output", return_value="test\n"), \
                        patch("codex_team.subprocess.run", side_effect=simulate):
                    result = run(arm, "gojq", "92", source, root / "out", root / "usage")
                self.assertEqual(result, 0)
                self.assertEqual(validate_usage(json.loads((root / "usage").read_text())), 90)
                self.assertEqual((root / "out/answer").read_text(), "demo")

    def test_no_overwrite(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            prepare("port", root, root / "sample")
            with self.assertRaises(FileExistsError):
                prepare("port", root, root / "sample")


if __name__ == "__main__":
    unittest.main()
