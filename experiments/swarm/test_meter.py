"""Local Codex rollout regression tests with synthetic records only."""

import io
import json
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest

from codex_team import MODEL, EFFORT
from study_meter import Meter


def count(inputs, outputs):
    return dict(input_tokens=inputs, cached_input_tokens=inputs // 2, output_tokens=outputs,
                reasoning_output_tokens=outputs // 2, total_tokens=inputs + outputs)


def settings():
    return dict(type="event_msg", payload=dict(
        type="thread_settings_applied", thread_id="T", thread_settings=dict(
            model=MODEL, reasoning_effort="xhigh", model_provider_id="openai",
            service_tier="default", active_permission_profile=dict(id="trial"))))


def context(turn):
    entries = [dict(path=dict(path=p), access="write")
               for p in ["/workspace/port", "/work", "/home", "/tmp", "/state"]]
    entries.append(dict(path=dict(path="/session"), access="deny"))
    policy = dict(network="restricted", file_system=dict(type="restricted", entries=entries))
    return dict(type="turn_context", payload=dict(
        model=MODEL, effort="xhigh", cwd="/workspace", turn_id=turn,
        approval_policy="never", multi_agent_version="disabled", permission_profile=policy,
        active_permission_profile=dict(id="trial"),
        sandbox_policy=dict(type="workspace-write", network_access=False)))


def response(turn="A", i=1, prior=0):
    return dict(type="token_usage_record", payload=dict(
        thread_id="T", turn_id=turn, session_id="T", root_turn_id=turn,
        response_id=f"{turn}_{i}", model=MODEL, usage=count(80, 20),
        turn_token_usage=count(80*i, 20*i),
        thread_token_usage=count(80*(prior+i), 20*(prior+i))))


class MeterTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        root = self.root = Path(folder.name)
        self.rollout = root / "lead/sessions/2027/01/01/rollout-example.jsonl"
        self.rollout.parent.mkdir(parents=True)
        self.meter = Meter(root, root / "records", "rehearsal", "atc")

    def append(self, *events):
        with self.rollout.open("a") as stream:
            for event in events:
                stream.write(json.dumps(event) + "\n")

    def test_resume_charges_only_new_responses(self):
        self.append(settings(), context("A"), response(), response(i=2))
        segment = io.BytesIO()
        self.meter.scan(0, "lead", segment)
        self.meter.scan(0, "lead", segment, final=True)
        self.assertEqual(segment.getvalue(), self.rollout.read_bytes())
        self.append(settings(), context("B"), response("B", prior=2))
        self.meter.scan(5, "lead", io.BytesIO(), final=True)
        record = dict(thread="T", input_tokens=240, output_tokens=60)
        self.meter.reconcile(5, record)
        self.assertEqual(record["cli_totals"], [240, 60])
        self.assertEqual((record["input_tokens"], record["output_tokens"]), (80, 20))
        summary = self.meter.finish()
        self.assertEqual(summary["tokens"], 300)
        self.assertEqual([r["responses"] for r in summary["turns"]], [2, 1])
        with self.assertRaises(ValueError):
            self.meter.reconcile(5, dict(thread="T", input_tokens=241, output_tokens=60))

    def test_partial_record_can_finish_only_while_running(self):
        self.append(settings(), context("A"))
        raw = json.dumps(response())
        with self.rollout.open("a") as stream:
            stream.write(raw[:15])
        self.meter.scan(0, "lead", io.BytesIO())
        self.assertEqual(self.meter.tokens, 0)
        with self.assertRaisesRegex(ValueError, "Torn"):
            self.meter.scan(0, "lead", io.BytesIO(), final=True)
        with self.rollout.open("a") as stream:
            stream.write(raw[15:] + "\n")
        self.meter.scan(0, "lead", io.BytesIO(), final=True)
        self.assertEqual(self.meter.tokens, 100)

    def test_mismatch_or_duplicate_prevents_credit(self):
        changes = [
            (0, "thread_id", "other"),
            (1, "approval_policy", "on-request"),
            (1, "multi_agent_version", "enabled"),
            (1, "effort", "high"),
            (2, "session_id", "other"),
            (2, "model", "substitute"),
            (2, "root_turn_id", "unknown"),
            (2, "thread_token_usage", count(500, 400)),
            (2, "turn_token_usage", count(160, 40)),
            (2, "usage", dict(count(80, 20), cached_input_tokens=81)),
            (2, "usage", dict(count(80, 20), total_tokens=99)),
        ]
        for i, (k, key, value) in enumerate(changes):
            with self.subTest(key=key):
                meter = Meter(self.root, self.root / str(i), "fixture", "atc")
                events = [settings(), context("A"), response()]
                events[k]["payload"][key] = value
                with self.assertRaises(ValueError):
                    for event in events:
                        meter.consume(0, "lead", event)
        for event in (settings(), context("A"), response()):
            self.meter.consume(0, "lead", event)
        with self.assertRaisesRegex(ValueError, "attribution"):
            self.meter.consume(0, "lead", response())

    def test_unbounded_usage_never_terminates_a_role(self):
        large = response()
        for field in ("usage", "turn_token_usage", "thread_token_usage"):
            large["payload"][field] = count(5_000_001, 350)
        self.append(settings(), context("A"), large)
        with subprocess.Popen([sys.executable, "-I", "-c", "input()"], stdin=subprocess.PIPE,
                              start_new_session=True) as child:
            try:
                with self.meter.watch(0, "lead", child):
                    # Wait until the watcher has consumed the record, then
                    # let the still-running fixture finish via ordinary stdin.
                    deadline = time.monotonic() + 5
                    while not self.meter.tokens and time.monotonic() < deadline:
                        time.sleep(0.01)
                    self.assertEqual(self.meter.tokens, 5_000_351)
                    self.assertIsNone(child.poll())
                    child.communicate(input=b"done\n", timeout=5)
                    self.assertEqual(child.returncode, 0)
            finally:
                if child.poll() is None:
                    child.kill()
        self.assertEqual(self.meter.finish()["tokens"], 5_000_351)
        self.assertTrue(self.meter.finish()["closed"])

    def test_arbitrary_waves_preserve_role_and_thread_counters(self):
        roles = ("lead", "W1", "W2", "W3", "W4")
        for index in range(101):
            role = roles[index % len(roles)]
            round_no = index // len(roles)
            turn = f"turn-{index}"
            thread = f"session-{role}"
            metadata, details = settings(), context(turn)
            metadata["payload"]["thread_settings"]["reasoning_effort"] = EFFORT[role]
            metadata["payload"]["thread_id"] = thread
            details["payload"]["effort"] = EFFORT[role]
            token = response(turn, prior=round_no)
            token["payload"].update(thread_id=thread, session_id=thread)
            for event in (metadata, details, token):
                self.meter.consume(index, role, event)
            record = dict(thread=thread, input_tokens=80*(round_no+1), output_tokens=20*(round_no+1))
            self.meter.reconcile(index, record)
            self.assertEqual(record["turn_id"], turn)
            self.assertEqual([record["input_tokens"], record["output_tokens"]], [80, 20])
        self.assertEqual(self.meter.finish()["tokens"], 10100)
        self.assertEqual(len(self.meter.finish()["turns"]), 101)
        with self.assertRaisesRegex(ValueError, "Wrong role"):
            self.meter.consume(101, "W4", settings())
        with self.assertRaisesRegex(ValueError, "Switched or reused"):
            self.meter.consume(105, "lead", context("next"))
            self.meter.consume(105, "lead", response("next"))

    def test_invalid_model_stops_owned_temporary_process(self):
        bad = response()
        bad["payload"]["model"] = "substitute"
        self.append(settings(), context("A"), bad)
        with subprocess.Popen([sys.executable, "-I", "-c", "import signal; signal.pause()"],
                              start_new_session=True) as child:
            try:
                with self.assertRaisesRegex(ValueError, "Inconsistent response"):
                    with self.meter.watch(0, "lead", child):
                        self.assertEqual(child.wait(timeout=5), -signal.SIGKILL)
            finally:
                if child.poll() is None:
                    child.kill()
        self.assertEqual(self.meter.finish()["tokens"], 0)
        self.assertTrue(self.meter.finish()["closed"])


if __name__ == "__main__":
    unittest.main()
