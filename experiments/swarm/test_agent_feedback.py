"""Synthetic evidence only. No access to user rollouts, clients or ledger."""

import json
from pathlib import Path
import tempfile
import unittest

from agent_feedback import issues, summarize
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


if __name__ == "__main__":
    unittest.main()
