"""Offline supervision tests with an inert local JSONL producer. No sign-in."""

import contextlib
import json
import os
from pathlib import Path
import stat
import sys
import tempfile
import time
import tracemalloc
import unittest
from unittest.mock import patch

from codex_team import command
from study_host import Trial


PRODUCER = r'''
import json, os, signal, sys
status = int(sys.argv[sys.argv.index("--json-status-fd") + 1])
os.write(status, b'{"child-pid": 1}\n')
kind = sys.argv[-1]
if kind == "bulk":
    line = b'{"payload":"' + b'x' * (65536 - 15) + b'"}\n'
    assert len(line) == 65536
    for _ in range(2064):
        sys.stdout.buffer.write(line)
        sys.stderr.buffer.write(line)
elif kind == "wait":
    print(json.dumps({"pid": os.getpid()}), flush=True)
    signal.pause()
elif kind == "torn":
    os.write(1, b'{"type":"partial"')
elif kind == "split":
    body = json.dumps({"prompt": sys.stdin.read()}, ensure_ascii=False).encode() + b"\n"
    for symbol in body:
        os.write(1, bytes([symbol]))
else:
    raise ValueError("unexpected test event")
os.write(status, b'{"exit-code":0}\n')
'''


class InertTrial(Trial):
    def sandbox(self, role, *, client=False, auth=False, online=False):
        if auth or online:
            raise AssertionError("This transport cannot use credentials or a network")
        return [sys.executable, "-IB", "-c", PRODUCER]


class EventStreamTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        (self.root / "input/port").mkdir(parents=True)
        self.trial = InertTrial(None, self.root, "control", "local", "offline",
                                None, "ripgrep", self.root)

    def test_larger_than_old_aggregate_limit_spools_without_buffering(self):
        # Both channels individually exceed 128 MiB. The producer and reader
        # hold only one short record or pipe chunk at a time.
        tracemalloc.start()
        try:
            with contextlib.closing(self.trial.events(["bulk"], index=15)) as events:
                count = sum(1 for event in events if len(event) == 65536)
            _, peak = tracemalloc.get_traced_memory()
        finally:
            tracemalloc.stop()
        self.assertEqual(count, 2064)
        self.assertLess(peak, 16 << 20)
        for channel in ("events", "stderr"):
            info = (self.root / "telemetry" / f"15.{channel}").stat()
            self.assertEqual(info.st_size, count * 65536)
            self.assertEqual(stat.S_IMODE(info.st_mode), 0o600)

    def test_close_aborts_and_reaps_only_the_local_producer(self):
        lines = self.trial.events(["wait"], index=11, role="W1")
        with contextlib.closing(lines):
            pid = json.loads(next(lines))["pid"]
            self.assertEqual(self.trial.meter.processes[11].pid, pid)
            self.assertIsNone(self.trial.meter.processes[11].poll())
        self.assertFalse(self.trial.meter.processes)
        with self.assertRaises(ChildProcessError):
            os.waitpid(pid, os.WNOHANG)

    def test_input_line_fragments_and_unbounded_deadline(self):
        prompt = "ordinary fixture π"
        events = self.trial.events(["split"], index=14, role="W4", prompt=prompt)
        self.assertEqual([json.loads(line) for line in events], [{"prompt": prompt}])
        self.assertIsNone(self.trial._remaining())
        with self.assertRaisesRegex(ValueError, "Wrong role"):
            self.trial.events(["wait"], index=11, role="W2")

    def test_no_alternate_authenticated_command_can_start(self):
        with self.assertRaisesRegex(ValueError, "Sign-in is restricted"):
            self.trial.exec(["other"], client=True, auth=True)
        role = "W1"
        wrong = command(role, "/workspace")
        wrong[wrong.index("--model") + 1] = "other"
        with self.assertRaisesRegex(ValueError, "Sign-in is restricted"):
            list(self.trial.turn(1, role, wrong, "synthetic"))
        self.trial.meter.sessions[role] = "original"
        with self.assertRaisesRegex(ValueError, "Sign-in is restricted"):
            list(self.trial.turn(6, role, command(role, "/workspace", "different"), "synthetic"))
        self.assertFalse(any(self.trial.meter.output.iterdir()))

    def test_only_the_explicit_offline_probe_times_out(self):
        self.trial.deadline = time.monotonic() + 0.25
        with self.assertRaisesRegex(TimeoutError, "Offline probe"):
            list(self.trial.events(["wait"], index=0))
        self.assertFalse(self.trial.meter.processes)

    def test_torn_and_oversized_individual_events(self):
        with self.assertRaisesRegex(ValueError, "Truncated"):
            list(self.trial.events(["torn"], index=0))
        with patch("study_host.EVENT_BYTES", 8), self.assertRaisesRegex(ValueError, "Oversized"):
            list(self.trial.events(["split"], index=5, prompt="larger"))
        self.assertFalse(self.trial.meter.processes)


if __name__ == "__main__":
    unittest.main()
