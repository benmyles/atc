"""Synthetic evidence only. No access to user rollouts, clients or ledger."""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from agent_feedback import individual, individual_signals, issues, summarize
from codex_team import EFFORT, MODEL
from judge.common import tree_hash


def event(command, output):
    return dict(type="command_execution", command=command, aggregated_output=output)


class AgentFeedbackTests(unittest.TestCase):
    def test_public_categories_only(self):
        cases = [
            ("task add app --path project", 'expected path: "project" must be a regular file without links',
             "planning_scope_rejected"),
            ("claim file", 'answer task 12: private', "question_blocks_work"),
            ("checkpoint --apply " + "a"*61, "stale checkpoint preview", "malformed_approval"),
            ("diff --task 12", "no checkpoint on task 12", "diff_before_checkpoint"),
            ("release private", 'no matching active claim for "private"', "release_without_claim"),
            ("claim file", "stale read of private", "stale_read")]
        for command, message, expected in cases:
            with self.subTest(expected):
                envelope = dict(version=1, ok=False, error=dict(message=message, kind="conflict"))
                for text in ("atc: " + message, json.dumps(envelope)):
                    signals = issues(event("atc --as worker " + command, text))
                    self.assertIn(expected, signals)
                    self.assertNotIn("private", str(signals))
        self.assertEqual(issues(event("echo notatc", "atc: stale read of private")), set())
        self.assertEqual(issues(dict(type="agent_message", text="private")), set())

    def test_features_are_counts_not_message_content(self):
        command = ("atc --as W1 task note 1 'private' --to W3 && atc --as W1 inbox\n"
                   "atc --as W1 diff --mine && atc --as W1 diff --mine\n"
                   "atc --json --as=W1 checkpoint -m 'approved' --apply @/tmp/secret")
        self.assertEqual(issues(event(command, "")), {
            "commands_with_atc", "nonblocking_note", "inbox", "worker_diff", "saved_approval"})
        self.assertNotIn("blocking_question", issues(event("atc help task ask", "")))
        self.assertIn("blocking_question", issues(event("atc --as W2 task ask 3 'text'", "")))

    def test_diagnostic_inside_an_otherwise_successful_command_group(self):
        cmd = "atc --as W1 diff --mine --stat; atc --as W1 status --mine"
        item = dict(event(cmd, "atc: unknown option --stat\nprivate"), exit_code=0)
        self.assertEqual(issues(item), {"commands_with_atc", "worker_diff", "worker_status",
                                        "diff_stat_requested", "atc_diagnostic", "unknown_option",
                                        "stat_not_supported"})
        self.assertIn("diff_stat_requested", issues(event("atc diff --task 31 --live --stat", "")))
        self.assertNotIn("diff_stat_requested", issues(event("atc diff -- --stat", "")))
        for cmd in ["atc --as W2 help renew", "atc renew --help"]:
            self.assertIn("renew_help", issues(event(cmd, "")))

    def test_private_receipt_and_changed_events(self):
        with tempfile.TemporaryDirectory() as folder:
            job = Path(folder)
            traces = job / "telemetry"
            traces.mkdir(mode=0o700)
            stream = traces / "0.events"
            command = event("atc --as private help checkpoint", "private")
            stream.write_text(json.dumps(dict(type="item.completed", item=command)) + "\n")
            stream.chmod(0o600)
            receipt = dict(raw_sha256=tree_hash(traces))
            (job / "receipt.json").write_text(json.dumps(receipt))
            result = job / "result.json"
            result.write_text(json.dumps(dict(ordinal=1, arm="atc", receipt=receipt)))
            result.chmod(0o600)
            self.assertEqual(summarize(job), dict(ordinal=1, signals=dict(commands_with_atc=1,
                                                                         help_requested=1)))
            stream.write_text("tampered")
            with self.assertRaises(ValueError):
                summarize(job)

    def test_individual_operation_signals_keep_the_team_categories_fixed(self):
        cases = [
            ("restore 1.2 --preview --json", "restore_preview",
             "restore requires the checkout, target and private state on one mount"),
            ("restore 1.2 --apply @private", "restore_apply",
             "restore state and checkout must be on one mount"),
        ]
        for command, flag, error in cases:
            for output in ["atc: " + error, json.dumps(dict(version=1, ok=False, error=dict(message=error)))]:
                item = event("atc --json --as lead " + command, output)
                self.assertEqual(individual_signals(item) - issues(item), {flag, "restore_mount_refused"})
            item = event("atc " + command, "")
            self.assertEqual(individual_signals(item) - issues(item), {flag})
        for command, flag in [("inbox --limit 2 --after=4", "inbox_continuation"),
                              ("release file --resource renderer", "resource_release"),
                              ("check all --checkpoint 1.2 --wait", "historical_check")]:
            item = event("atc --as=Test " + command, "")
            self.assertEqual(individual_signals(item) - issues(item), {flag})
        for command in ["release -- --resource", "restore --help && atc recover --preview",
                        "help restore --apply", "inbox --afterwards", "check all\natc diff --checkpoint"]:
            item = event("atc " + command, "")
            self.assertEqual(individual_signals(item), issues(item))

    def test_individual_signals_do_not_classify_expected_failures_as_mistakes(self):
        for command, output, code, signal in [
            ("read old new", "atc: unexpected arguments for read", 2, "read_argument_count"),
            ("read old new", "atc: Read one file per call", 2, "read_argument_count"),
            ("task note 1 private", "No inbox received it.", 0, "note_without_inbox"),
            ("task note 1 x --json", '{"ok":true,"version":1,"recipients":[]}', 0, "note_without_inbox"),
            ("task note 1 x --to Lead", "Lead and lead have separate inboxes", 0, "lead_case_warning"),
            ("logs 2", "", 0, "empty_command_output_with_logs"),
            ("receipt 2", "private", 0, "receipt_requested"),
            ("quick", "private", 1, "quick_command_nonzero"),
        ]:
            with self.subTest(signal):
                item = dict(event("atc --as=W1 " + command, output), exit_code=code)
                self.assertIn(signal, individual_signals(item))
                self.assertNotIn(signal, issues(item))
        item = dict(event("atc task note 1 'quick receipt 2 logs 2'", ""), exit_code=1)
        self.assertEqual(individual_signals(item), {"commands_with_atc", "nonblocking_note"})

    def test_individual_event_integrity_and_private_output(self):
        with tempfile.TemporaryDirectory() as folder:
            job = Path(folder)
            traces = job / "telemetry"
            traces.mkdir(mode=0o700)
            stream = traces / "0.events"
            rows = [
                dict(type="thread.started", thread_id="fixture-private"),
                dict(type="item.completed", item=event("atc help claim", "private")),
                dict(type="item.completed", item=dict(type="agent_message", text="private")),
                dict(type="turn.completed", usage=dict(input_tokens=20, output_tokens=3)),
            ]
            stream.write_text("".join(json.dumps(r) + "\n" for r in rows))
            stream.chmod(0o600)
            turn = dict(index=0, role="lead", thread="fixture-private", responses=1,
                        model=MODEL, effort=EFFORT["lead"], service_tier="default",
                        input_tokens=20, output_tokens=3, thread_totals=[20, 3])
            receipt = dict(closed=True, turns=[turn], tokens=23, raw_sha256=tree_hash(traces))
            path = job / "receipt.json"
            path.write_text(json.dumps(receipt))
            path.chmod(0o600)

            def run(*jobs):
                script = Path(__file__).with_name("agent_feedback.py")
                result = subprocess.run([sys.executable, "-B", script, "--individual", *jobs],
                                        text=True, capture_output=True)
                self.assertNotIn("private", result.stdout + result.stderr)
                self.assertNotIn(folder, result.stdout + result.stderr)
                return result

            summary = dict(commands=1, tokens=23, signals=dict(commands_with_atc=1, help_requested=1))
            self.assertEqual(json.loads(run(job).stdout),
                             dict(scope="individual_usability_only", sessions=[summary]))
            self.assertNotEqual(run(job, job).returncode, 0)
            for change in [dict(tokens=24), dict(tokens=23.0), dict(closed=False),
                           dict(turns=[turn, turn]), dict(turns=[dict(turn, role="W1")]),
                           dict(turns=[dict(turn, responses=0)]), dict(turns=[dict(turn, thread="other")])]:
                path.write_text(json.dumps(receipt | change))
                with self.assertRaises(ValueError):
                    individual(job)
            path.write_text(json.dumps(receipt))
            stream.chmod(0o644)
            with self.assertRaises(ValueError):
                individual(job)
            stream.chmod(0o600)
            stream.write_text(stream.read_text() + "{}\n")
            self.assertNotEqual(run(job).returncode, 0)
            stream.write_text('{"type":"private"}')
            path.write_text(json.dumps(receipt | dict(raw_sha256=tree_hash(traces))))
            self.assertNotEqual(run(job).returncode, 0)


if __name__ == "__main__":
    unittest.main()
