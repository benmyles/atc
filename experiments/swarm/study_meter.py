"""Meter only the fresh rollouts created by this trial's Codex CLI.

Codex 0.180.0 can put a thread's cumulative usage in turn.completed on
resume. Per-response rollout records disambiguate the current turn. Never
consult the operator's own session directory.
"""

import contextlib
import json
import os
import signal
import threading

from codex_team import EFFORT, MODEL, role_for
from judge.common import tree_hash, unique

FIELDS = ("input_tokens", "output_tokens")


def check_role(index, role):
    if type(index) is not int or index < 0 or role_for(index) != role:
        raise ValueError("Wrong role for the turn index")


def counts(usage):
    values = tuple(usage[k] for k in FIELDS)
    if any(type(v) is not int or v < 0 for v in values) or not sum(values):
        raise ValueError("Missing metered input/output tokens")
    if usage.get("total_tokens", sum(values)) != sum(values):
        raise ValueError("Mismatched token total")
    for key, upper in (("cached_input_tokens", values[0]), ("reasoning_output_tokens", values[1])):
        n = usage.get(key, 0)
        if type(n) is not int or not 0 <= n <= upper:
            raise ValueError("Invalid token subtotal")
    return values


def context(data, arm, role):
    """Check the resolved turn, including the command policy that was active."""
    files = data["permission_profile"]["file_system"]
    entries = {(e["path"].get("path"), e["access"]) for e in files["entries"]}
    writes = {"/workspace/port", "/tmp", "/work", "/home"}
    if arm == "atc":
        writes.add("/state")
    if (data["model"] != MODEL or data["effort"] != EFFORT[role]
            or data["multi_agent_version"] != "disabled" or data["cwd"] != "/workspace"
            or data["approval_policy"] != "never" or data["sandbox_policy"]["network_access"]
            or data["sandbox_policy"]["type"] != "workspace-write"
            or data["active_permission_profile"]["id"] != "trial"
            or data["permission_profile"]["network"] != "restricted"
            or files["type"] != "restricted" or ("/session", "deny") not in entries
            or {p for p, mode in entries if mode == "write"} != writes):
        raise ValueError("Effective model, effort, subagent or sandbox policy mismatch")


class Meter:
    def __init__(self, root, output, trial, arm, *, provider="openai"):
        self.root, self.output, self.trial, self.arm = root, output, trial, arm
        output.mkdir(mode=0o700)
        self.provider = provider
        self.lock = threading.RLock()
        self.processes, self.cursors, self.turns = {}, {}, {}
        self.responses, self.turn_ids = set(), set()
        self.thread_totals, self.settings = {}, {}
        self.sessions = {}
        self.tokens = 0
        self.fault = None

    def stop(self, fault):
        with self.lock:
            if self.fault is None:
                self.fault = fault
            for child in self.processes.values():
                if child.poll() is None:
                    with contextlib.suppress(ProcessLookupError):
                        os.killpg(child.pid, signal.SIGKILL)

    def consume(self, index, role, item):
        check_role(index, role)
        kind, data = item.get("type"), item.get("payload", {})
        if kind == "event_msg" and data.get("type") == "thread_settings_applied":
            settings = data["thread_settings"]
            if (settings.get("model") != MODEL or settings.get("reasoning_effort") != EFFORT[role]
                    or settings.get("service_tier") != "default"
                    or settings.get("model_provider_id") != self.provider
                    or settings["active_permission_profile"]["id"] != "trial"):
                raise ValueError("Unexpected Codex client settings")
            self.settings[role] = (settings["service_tier"], data.get("thread_id"))
        if kind == "turn_context":
            context(data, self.arm, role)
            turn = data["turn_id"]
            if index not in self.turns:
                if not turn or turn in self.turn_ids:
                    raise ValueError("Missing or repeated rollout turn")
                self.turn_ids.add(turn)
                self.turns[index] = dict(index=index, role=role, turn_id=turn,
                                         model=data["model"], effort=data["effort"],
                                         input_tokens=0, output_tokens=0, responses=0)
            elif self.turns[index]["turn_id"] != turn:
                raise ValueError("Unexpected extra model turn")
        if kind != "token_usage_record":
            return
        record = self.turns[index]
        thread = data["thread_id"]
        if (not isinstance(thread, str) or not thread
                or role not in self.sessions and thread in self.sessions.values()
                or self.sessions.setdefault(role, thread) != thread):
            raise ValueError("Switched or reused Codex thread")
        if (data["model"] != record["model"] or data["turn_id"] != record["turn_id"]
                or data.get("session_id", data["thread_id"]) != data["thread_id"]
                or data.get("root_turn_id", data["turn_id"]) != data["turn_id"]
                or data["thread_id"] != record.setdefault("thread", data["thread_id"])
                or not data["response_id"] or data["response_id"] in self.responses):
            raise ValueError("Inconsistent response model, session or attribution")
        self.responses.add(data["response_id"])
        actual = counts(data["usage"])
        self.tokens += sum(actual)
        for k, n in zip(FIELDS, actual):
            record[k] += n
        record["responses"] += 1
        if counts(data["turn_token_usage"]) != counts(record):
            raise ValueError("Response and turn totals disagree")
        previous = self.thread_totals.get(record["thread"], (0, 0))
        total = tuple(a+b for a, b in zip(previous, actual))
        if counts(data["thread_token_usage"]) != total:
            raise ValueError("Thread accounting changed across requests")
        self.thread_totals[record["thread"]] = total
        record["thread_totals"] = list(total)
        record["service_tier"], configured = self.settings[role]
        if configured and configured != record["thread"]:
            raise ValueError("Settings attributed to a different role thread")

    def scan(self, index, role, stream, final=False):
        """Consume complete appended lines exactly once, including resume."""
        files = list((self.root / role / "sessions").glob("**/rollout-*.jsonl"))
        if not files:
            return
        if len(files) != 1 or files[0].is_symlink():
            raise ValueError("Expected one private Codex rollout per role")
        path = files[0]
        with path.open("rb") as source:
            previous, position = self.cursors.get(role, (path, 0))
            if path != previous or path.stat().st_size < position:
                raise ValueError("Rollout replaced or truncated")
            source.seek(position)
            while True:
                raw = source.readline(32 << 20)
                if not raw.endswith(b"\n"):
                    if len(raw) >= 32 << 20 or (final and raw):
                        raise ValueError("Torn or oversized rollout record")
                    break
                if stream.write(raw) != len(raw):
                    raise OSError("Short write to protected Codex rollout")
                self.cursors[role] = (path, source.tell())
                item = json.loads(raw, object_pairs_hook=unique)
                with self.lock:
                    self.consume(index, role, item)
            stream.flush()

    @contextlib.contextmanager
    def watch(self, index, role, child):
        """Track the entire turn. Only an integrity or I/O error aborts peers."""
        check_role(index, role)
        with self.lock:
            self.processes[index] = child
            if self.fault:
                self.stop(self.fault)
        done = threading.Event()

        def follow():
            try:
                path = self.output / f"{index}.rollout"
                fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
                with os.fdopen(fd, "wb") as raw:
                    while not done.wait(0.2):
                        self.scan(index, role, raw)
                    self.scan(index, role, raw, final=True)
                    os.fsync(raw.fileno())
            except Exception as exc:
                self.stop(exc)

        watcher = threading.Thread(target=follow, daemon=True)
        watcher.start()
        try:
            yield
        finally:
            done.set()
            watcher.join()
            with self.lock:
                self.processes.pop(index, None)
                if self.fault:
                    raise self.fault

    def reconcile(self, index, record):
        with self.lock:
            actual = self.turns.get(index, {})
            if (actual.get("thread") != record["thread"] or not actual.get("responses")
                    or counts(record) not in (counts(actual), tuple(actual["thread_totals"]))):
                raise ValueError("CLI, thread and turn accounting disagree")
            record["turn_id"] = actual["turn_id"]
            record["cli_totals"] = list(counts(record))
            for k in FIELDS:
                record[k] = actual[k]

    def finish(self):
        with self.lock:
            return dict(trial=self.trial, closed=not self.processes, tokens=self.tokens,
                        raw_sha256=tree_hash(self.output),
                        turns=[self.turns[i] for i in sorted(self.turns)
                               if self.turns[i]["responses"]])
