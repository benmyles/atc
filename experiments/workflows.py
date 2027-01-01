#!/usr/bin/env python3
"""Check a local ATC binary with file, Git drift, move, stack, client and queue models.

Use only synthetic repositories. Each action checks the human index and refs,
claim generations, drafts, task histories, and exact private Git tree entries.
A failed assertion stops immediately and prints the retained checkout path.
"""

import argparse
import hashlib
import json
import os
import random
import re
import shutil
import subprocess
import sys
import tempfile
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from pathlib import Path
from threading import Barrier, Lock


@dataclass(frozen=True)
class File:
    data: bytes
    executable: bool = False

    def entry(self, object_format):
        raw = b"blob " + str(len(self.data)).encode() + b"\0" + self.data
        return (
            "100755" if self.executable else "100644",
            hashlib.new(object_format, raw).hexdigest(),
        )


@dataclass
class Task:
    number: int
    worker: str
    saved: dict[str, File | None]
    live: dict[str, File | None] = field(default_factory=dict)
    claims: dict[str, int] = field(default_factory=dict)
    drafts: set[str] = field(default_factory=set)
    revisions: list[tuple[str, dict]] = field(default_factory=list)
    done: bool = False

    def changed(self):
        return {name for name in self.live if self.live[name] != self.saved[name]}


class Exercise:
    """One owner per task, with separate saved and live file maps."""

    policy = b'[quick]\ncommand=["true"]\n[checks.all]\ncommand=["true"]\n'

    def __init__(self, exe, lab, seed, count, object_format):
        self.object_format = object_format
        self.exe, self.lab = exe, lab
        self.root = lab / "work tree"
        self.root.mkdir()
        executable = shutil.which("git")
        if executable is None:
            raise RuntimeError("Git is required")
        path = os.pathsep.join((str(Path(executable).resolve().parent), os.defpath))
        self.env = dict(
            PATH=path,
            HOME=str(lab),
            ATC_STATE_DIR=str(lab / "private"),
            GIT_CONFIG_NOSYSTEM="1",
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_ALLOW_PROTOCOL="file",
            GIT_TERMINAL_PROMPT="0",
            LANG="C.UTF-8",
            GOMAXPROCS="2",
        )
        self.random = random.Random(seed)
        self.seed, self.step, self.generation = seed, 0, 0
        self.actions = Counter()
        self.calls = 0
        self.count_lock = Lock()
        self.tasks = []
        self.git("init", "-q", "-b", "main", "--object-format=" + object_format)
        self.base = {
            "human": File(b"initial\n"),
            "atc.toml": File(self.policy),
        }
        for name, f in self.base.items():
            self.put(name, f)
        for i in range(1, 1 + count):
            names = [
                f"pkg-{i}/a",
                f"pkg-{i}/space here",
                f"pkg-{i}/line\nbreak",
                f"-flag-{i}",
                f"pkg-{i}/[x]*.txt",
                f"pkg-{i}/café/路径",
                f"pkg-{i}/tab\tname",
            ]
            files = {
                name: File((name + " base\n").encode(), j == 1) if j < 3 else None
                for j, name in enumerate(names)
            }
            for name, f in files.items():
                self.put(name, f)
            self.tasks.append(Task(i, f"W{i}a", files, dict(files)))
        self.base_tree = {t.number: dict(t.saved) for t in self.tasks}
        self.git("add", "--", ".")
        self.git(
            "-c",
            "user.name=Test",
            "-c",
            "user.email=test@example.invalid",
            "commit",
            "-qm",
            "base",
        )
        self.put("human", File(b"staged\n"))
        self.git("add", "human")
        self.put("human", File(b"also unstaged\n"))
        self.put("untracked", File(b"unrelated\n"))
        self.metadata = self.git_snapshot()
        self.store = Path(self.call(None, "init", "--trust")["state"]) / "objects.git"
        for task in self.tasks:
            self.call(
                None, "task", "add", f"work-{task.number}", "--owner", task.worker
            )
            self.start(task)
        self.verify()

    def git(self, *args):
        return subprocess.check_output(["git", *args], env=self.env, cwd=self.root)

    def git_snapshot(self):
        return (
            self.git("show-ref"),
            (self.root / ".git/HEAD").read_bytes(),
            (self.root / ".git/index").read_bytes(),
            (self.root / "human").read_bytes(),
            (self.root / "untracked").read_bytes(),
        )

    def put(self, name, f):
        path = self.root / name
        if f is None:
            path.unlink(missing_ok=True)
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(f.data)
            path.chmod(0o755 if f.executable else 0o644)

    def call(self, task, *args, code=0, extra=None):
        argv = [str(self.exe), "--json"]
        if task is not None:
            argv.extend(["--as", task.worker])
        result = subprocess.run(
            [*argv, *args],
            cwd=self.root,
            env=self.env | (extra or {}),
            capture_output=True,
        )
        with self.count_lock:
            self.calls += 1
        try:
            body = json.loads(result.stdout)
        except ValueError as exc:
            raise RuntimeError(
                "Invalid CLI output", args, result.returncode, result.stderr[:300]
            ) from exc
        expected = (code,) if isinstance(code, int) else code
        assert (
            body["version"] == 1
            and body["ok"] == (result.returncode == 0)
            and result.returncode in expected
        ), (args, code, result.returncode, body.get("error"))
        return body

    def start(self, t):
        started = self.call(t, "start", str(t.number))
        assert set(started["active_claims"]) == t.claims.keys()
        assert {d["path"] for d in started["drafts"]} == t.drafts
        t.done = False

    def claim(self, t, names):
        if not names:
            return
        for name in sorted(names):
            # Explicit reads avoid making assumptions about old observations.
            self.call(t, "read", "--", name)
        reply = self.call(t, "claim", "--review", "--", *sorted(names))
        assert {r["path"] for r in reply["claims"]} == names
        for c in reply["claims"]:
            path = c["path"]
            assert t.claims.get(path, c["generation"]) == c["generation"]
            t.claims[path] = c["generation"]
            t.drafts.discard(path)
        t.done = False

    def change(self, t, name):
        assert name in t.claims
        old = t.live[name]
        kind = self.random.choice(["write", "new", "remove", "mode", "undo"])
        if kind == "undo":
            f = t.saved[name]
        elif kind == "remove" and old:
            f = None
        elif kind == "mode" and old:
            f = File(old.data, not old.executable)
        else:
            suffix = "\0payload\n" if self.random.randrange(7) == 0 else "\n"
            f = File(
                f"{name} {self.seed} {self.step}{suffix}".encode(),
                self.random.choice([True, False]),
            )
        t.live[name] = f
        self.put(name, f)

    def release(self, t, names, stop=False):
        if stop:
            assert names == set(t.claims)
            self.call(t, "stop")
        elif names:
            self.call(t, "release", "--", *sorted(names))
        for name in names:
            del t.claims[name]
            if t.saved[name] != t.live[name]:
                t.drafts.add(name)

    def inspect(self, t):
        stat = self.call(t, "diff", "--mine", "--stat")["stat"]
        actual = {f["path"] for f in stat["files"]}
        assert actual == t.changed(), ("stat", actual, t.changed())
        state = self.call(t, "status", "--mine")
        assert set(state["claims"]) == set(t.claims)
        assert set(state["drafts"]) == t.drafts
        assert len(state["tasks"]) == 1

    def save(self, t):
        self.claim(t, set(t.drafts))
        changes = t.changed()
        if not changes:
            self.call(t, "checkpoint", "--preview", code=4)
            return
        review = self.call(t, "checkpoint", "--preview")
        assert set(review["review"]["paths"]) == changes
        cmd = (
            "checkpoint",
            "-m",
            f"step {self.step}",
            "--apply",
            review["plan"],
            "--request-id",
            f"s-{self.step}",
        )
        saved = self.call(t, *cmd)
        assert self.call(t, *cmd) == saved
        assert set(saved["released"]) == changes
        for path in changes:
            del t.claims[path]
        assert set(saved["remaining_claims"]) == set(t.claims)
        self.advance(t, saved, t.live)

    def advance(self, t, receipt, files):
        self.generation += 1
        assert receipt["generation"] == self.generation
        t.saved = dict(files)
        t.revisions.append((receipt["commit"], dict(files)))
        t.done = False
        assert receipt["checkpoint"] == f"{t.number}.{len(t.revisions)}"
        self.tree(receipt["commit"], t)

    def restore(self, t):
        candidates = [i for i, (_, v) in enumerate(t.revisions) if v != t.saved]
        assert candidates and not (t.claims or t.drafts)
        i = self.random.choice(candidates)
        cmd = ("restore", f"{t.number}.{i + 1}")
        preview = self.call(None, *cmd, "--preview")
        receipt = self.call(None, *cmd, "--apply", preview["plan"])
        t.live = dict(t.revisions[i][1])
        self.advance(t, receipt, t.live)

    def tree(self, oid, only=None):
        expected = dict(self.base)
        for t in self.tasks:
            expected.update(
                t.saved if only is None or only is t else self.base_tree[t.number]
            )
        self.verify_tree(oid, expected)

    def verify_tree(self, oid, expected):
        expected = {
            name: f.entry(self.object_format) for name, f in expected.items() if f
        }
        actual = {}
        for record in self.git(
            "--git-dir", str(self.store), "ls-tree", "-rz", oid
        ).split(b"\0"):
            if record:
                meta, path = record.split(b"\t", 1)
                mode, kind, blob = meta.decode().split()
                assert kind == "blob"
                actual[path.decode()] = mode, blob
        assert actual == expected, (
            "tree mismatch",
            oid,
            sorted(actual.items() ^ expected.items()),
        )

    def verify(self):
        state = self.call(None, "status")
        assert (
            state["generation"] == self.generation
            and not state["pending"]
            and not state["drift"]
        )
        assert self.metadata == self.git_snapshot(), (
            "human work or Git metadata changed"
        )
        assert set(state["claims"]) == {name for t in self.tasks for name in t.claims}
        assert set(state["drafts"]) == {name for t in self.tasks for name in t.drafts}
        assert {row["path"] for row in state["changes"] if row.get("task")} == {
            name for t in self.tasks for name in t.changed() | t.drafts
        }
        assert {t["id"] for t in state["tasks"]} == {t.number for t in self.tasks}
        for t in self.tasks:
            v = next(v for v in state["tasks"] if v["id"] == t.number)
            assert (
                v["owner"] == t.worker
                and v["done"] == t.done
                and v["number"] == len(t.revisions)
            )
            assert v.get("tip", "") == (t.revisions[-1][0] if t.revisions else "")
            for path, gen in t.claims.items():
                c = state["claims"][path]
                assert (
                    c["worker"] == t.worker
                    and c["task"] == t.number
                    and c["generation"] == gen
                )
            for name, f in t.live.items():
                path = self.root / name
                if f:
                    assert (
                        path.read_bytes() == f.data
                        and bool(path.stat().st_mode & 0o100) == f.executable
                    ), name
                else:
                    assert not path.exists(), name
        self.tree(state["integration"])
        assert not state.get("broken_pins")
        return state

    def run(self, iterations):
        start = time.monotonic()
        for self.step in range(1, iterations + 1):
            t = self.random.choice(self.tasks)
            allowed = ["edit"] * 4 + [
                "claim",
                "inspect",
                "restart",
                "handoff",
                "save",
                "note",
            ]
            if t.claims:
                allowed += ["edit", "release", "renew", "save", "conflict"]
            if t.drafts:
                allowed += ["claim", "save", "conflict"]
            if t.revisions and not (t.claims or t.drafts):
                allowed += ["done", "verify"]
                if any(v != t.saved for _, v in t.revisions):
                    allowed += ["restore"] * 3
            op = self.random.choice(allowed)
            self.actions[op] += 1
            with (self.lab / "trace").open("a") as trace:
                print(self.step, t.number, op, file=trace)
            if op == "claim":
                self.claim(
                    t,
                    set(self.random.sample(sorted(t.live), self.random.randint(1, 3))),
                )
            elif op == "edit":
                name = self.random.choice(sorted(t.live))
                if name not in t.claims:
                    self.claim(t, {name})
                self.change(t, name)
            elif op == "release":
                self.release(
                    t,
                    set(
                        self.random.sample(
                            sorted(t.claims), self.random.randint(1, len(t.claims))
                        )
                    ),
                )
            elif op == "renew":
                path = self.random.choice(sorted(t.claims))
                self.call(t, "renew", "--generation", str(t.claims[path]), "--", path)
            elif op == "conflict":
                name = self.random.choice(sorted(set(t.claims) | t.drafts))
                other = self.random.choice([p for p in self.tasks if p != t])
                self.call(other, "claim", "--", name, "disjoint", code=4)
            elif op == "restart":
                self.release(t, set(t.claims), stop=True)
                self.start(t)
            elif op == "handoff":
                self.release(t, set(t.claims))
                worker = t.worker[:-1] + ("b" if t.worker.endswith("a") else "a")
                self.call(
                    t,
                    "handoff",
                    str(t.number),
                    "--to",
                    worker,
                    "--note",
                    f"resume step {self.step}",
                )
                t.worker = worker
                self.start(t)
            elif op == "inspect":
                self.inspect(t)
            elif op == "save":
                self.save(t)
            elif op == "restore":
                self.restore(t)
            elif op == "done":
                self.call(t, "done")
                t.done = True
            elif op == "note":
                self.call(
                    t, "task", "note", str(t.number), "status update", "--to", "lead"
                )
            elif op == "verify":
                self.call(None, "check", "all", "--task", str(t.number), "--wait")
            self.verify()
            if self.step % 100 == 0 or self.step == iterations:
                self.report(start)

    def report(self, start):
        print(
            json.dumps(
                dict(
                    seed=self.seed,
                    steps=self.step,
                    tasks=len(self.tasks),
                    object_format=self.object_format,
                    seconds=round(time.monotonic() - start, 3),
                    calls=self.calls,
                    generations=self.generation,
                    actions=self.actions,
                )
            ),
            flush=True,
        )


class Discovery(Exercise):
    """Compare full discovery with known bytes and exact file selections.

    Only this synthetic developer changes the live branch and index. ATC
    owns the original private integration for the entire inspection phase.
    """

    def run(self, iterations):
        start = time.monotonic()
        # Make the private integration distinct from the original branch.
        for self.step, task in enumerate(self.tasks, 1):
            name = next(iter(task.saved))
            self.claim(task, {name})
            task.live[name] = File(f"checkpoint {self.step}\n".encode())
            self.put(name, task.live[name])
            self.save(task)
        self.verify()
        saved = {name: f for t in self.tasks for name, f in t.saved.items()}
        names = list(saved)
        saved.update(human=self.base["human"], untracked=None)
        live = saved | {
            "human": File(b"also unstaged\n"),
            "untracked": File(b"unrelated\n"),
        }
        self.git("config", "user.name", "Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("config", "core.fileMode", "false")
        self.git("config", "core.trustCTime", "false")
        (self.root / ".git/info/exclude").write_text(".gitattributes\n")
        for self.step in range(1, iterations + 1):
            name = self.random.choice(names)
            old = live[name]
            action = self.random.choice(
                ["write", "mode", "remove", "binary", "undo", "crlf"]
            )
            if self.step == 1:
                name, action = names[1], "write"
            if action == "remove":
                updated = None
            elif action == "undo":
                updated = saved[name]
            elif action == "mode" and old:
                updated = File(old.data, not old.executable)
            elif action == "binary":
                updated = File(b"\0" + self.random.randbytes(12))
            elif action == "crlf" and saved[name]:
                original = saved[name]
                updated = File(
                    original.data.replace(b"\n", b"\r\n"), original.executable
                )
            else:
                action = "write"
                updated = File(f"developer {self.step}\n".encode())
            self.actions[action] += 1
            self.put(name, updated)
            live[name] = updated
            # Disable conversion while preparing ordinary developer commits.
            self.put(".gitattributes", None)
            if self.step % 19 == 1:
                self.git("switch", "-qc", f"developer-{self.step}")
                self.actions["branch_changes"] += 1
            if self.step % 7 == 1:
                self.git("add", "-A", "--", ".")
                self.git("commit", "-q", "--allow-empty", "-m", f"external {self.step}")
                self.actions["external_commits"] += 1
            elif self.step % 3 == 0:
                self.git("add", "-A", "--", ".")
                self.actions["staged"] += 1
            if self.step % 2 == 0:
                self.put(".gitattributes", File(b"* text eol=lf\n"))
                self.actions["conversion"] += 1
            self.check_changes(saved, live)
            if self.step % 50 == 0 or self.step == iterations:
                self.report(start)

    def check_changes(self, saved, live):
        metadata = self.git_snapshot()
        expected = {name for name in live if saved[name] != live[name]}
        status = self.call(None, "status")
        assert status["generation"] == self.generation and "HEAD" in status["drift"]
        found = {c["path"]: c for c in status["changes"]}
        assert found.keys() == expected, (self.step, "status", expected ^ found.keys())
        for name, change in found.items():
            for key, model in (("expected", saved), ("current", live)):
                entry = change[key]
                file = model[name]
                want = file.entry(self.object_format) if file else ("", "")
                assert (entry["mode"], entry["oid"]) == want, (self.step, name, key)
        diff = self.call(None, "diff", "--stat")["stat"]
        assert {c["path"] for c in diff["files"]} == expected, (self.step, "diff")
        assert diff == self.call(None, "diff", "--stat", "--", *sorted(live))["stat"]
        assert metadata == self.git_snapshot(), (self.step, "live checkout changed")
        for name, file in live.items():
            path = self.root / name
            if file:
                assert path.read_bytes() == file.data
                assert bool(path.stat().st_mode & 0o100) == file.executable
            else:
                assert not path.exists()


class Moves(Exercise):
    """Exercise moves whose original path is restored to its baseline.

    The source may be absent from both trees. Two matching new files
    require explicit review, even when the originating worker has stopped.
    """

    def move(self, t):
        src, dst, peer = self.random.sample(list(t.live), 3)
        duplicate = bool(self.random.randrange(2))
        stop = bool(self.random.randrange(2))
        transfer = bool(self.random.randrange(2))
        grouped = duplicate and stop
        edit = "none" if grouped else self.random.choice(["before", "after", "none"])
        with (self.lab / "trace").open("a") as log:
            print(
                self.step,
                t.worker,
                repr((src, dst, peer)),
                duplicate,
                stop,
                transfer,
                edit,
                file=log,
            )
        self.actions["identical" if duplicate else "distinct"] += 1
        self.actions["edit_" + edit] += 1
        names = {src, dst, peer}
        self.claim(t, names)
        data = File(f"move {self.step}\n".encode(), bool(self.step % 2))
        self.put(src, data)
        self.call(t, "read", "--", src)
        (self.root / dst).parent.mkdir(parents=True, exist_ok=True)
        (self.root / src).replace(self.root / dst)
        self.put(src, t.saved[src])
        t.live[dst] = data
        t.live[peer] = data if duplicate else File(f"other {self.step}\n".encode())
        self.put(peer, t.live[peer])
        if stop:
            self.actions["stop"] += 1
            self.release(t, names, stop=True)
        else:
            if duplicate:
                self.call(t, "release", code=4)
                self.verify()
            self.release(t, {src, dst})
            self.release(t, {peer})
        t.drafts.add(src)
        if transfer:
            self.actions["handoff"] += 1
            t.worker = f"W{t.number}-step-{self.step}"
            self.call(None, "task", "assign", str(t.number), "--to", t.worker)
        self.start(t)
        state = self.verify()
        drafts = state["drafts"]
        if grouped:
            self.actions["joint_review"] += 1
            assert len({drafts[n]["move_group"] for n in names}) == 1
            assert all("move" not in drafts[n] for n in names)
        else:
            assert "move" not in drafts[peer]
            move = drafts[src]["move"]
            assert (
                move == drafts[dst]["move"]
                and move["from"] == src
                and move["to"] == dst
            )
        for p in (src, dst):
            self.call(t, "read", "--", p)
            self.call(t, "claim", "--review", "--", p, code=4)
        if grouped:
            self.call(t, "claim", "--review", "--", src, dst, code=4)
        if edit == "before":
            t.live[dst] = File(data.data + b"fresh read needed\n")
            self.put(dst, t.live[dst])
            self.call(t, "claim", "--review", "--", src, dst, code=4)
        self.claim(t, names)
        if edit == "after":
            t.live[dst] = File(data.data + b"new edit\n")
            self.put(dst, t.live[dst])
        self.call(t, "checkpoint", "--preview", "--", dst, code=4)
        preview = self.call(t, "checkpoint", "--preview", "--", src, dst)
        review = preview["review"]
        assert review["paths"] == [dst] and set(review["move_sources"]) == {src}
        assert review["leases"] == {p: t.claims[p] for p in (src, dst)}
        cmd = (
            "checkpoint",
            "--apply",
            preview["plan"],
            "--request-id",
            f"move-{self.step}",
            "-m",
            "reviewed pair",
            "--",
            src,
            dst,
        )
        saved = self.call(t, *cmd)
        assert self.call(t, *cmd) == saved
        assert set(saved["released"]) == {src, dst} and saved["remaining_claims"] == [
            peer
        ]
        for p in (src, dst):
            del t.claims[p]
        self.advance(t, saved, t.saved | {dst: t.live[dst]})
        self.verify()
        self.save(t)
        self.verify()

    def run(self, iterations):
        start = time.monotonic()
        for self.step in range(1, iterations + 1):
            t = self.random.choice(self.tasks)
            self.move(t)
            if self.step % 40 == 0 or self.step == iterations:
                self.call(t, "check", "all", "--task", str(t.number), "--wait")
                self.call(None, "check", "all", "--workspace", "--wait")
                self.call(None, "recover", "--preview")
                self.verify()
            if self.step == 1 or self.step % 10 == 0 or self.step == iterations:
                self.report(start)


class Stack(Exercise):
    """Vary the code parent while checking each frozen ancestor map.

    The model stores the full contribution at each task revision. It derives
    expected Git trees from those snapshots, independent of merge order.
    A suggestion must itself pass preview before the model accepts the step.
    """

    def __init__(self, exe, lab, seed, count, object_format):
        super().__init__(exe, lab, seed, count, object_format)
        self.parent = {}
        self.parent_tip = {}
        self.tip = {}
        self.members = {}
        self.by_id = {t.number: t for t in self.tasks}
        self.history = {}
        self.head = self.call(None, "status")["integration"]
        for t in self.tasks:
            self.edit(t.number)

    def chain(self, i):
        result = []
        while i:
            assert i not in result, result
            result.append(i)
            i = self.parent.get(i)
        return list(reversed(result))

    def valid(self, i):
        return all(
            self.parent_tip.get(num) == self.tip.get(self.parent.get(num))
            for num in self.chain(i)
        )

    def edit(self, i):
        self.actions["edit"] += 1
        assert self.valid(i)
        t = self.by_id[i]
        name = next(iter(t.live))
        self.claim(t, {name})
        t.live[name] = File(f"{name} seq={self.step}\n".encode())
        self.put(name, t.live[name])
        preview = self.preview(t, ("checkpoint",))
        receipt = self.call(
            t, "checkpoint", "--apply", preview["plan"], "-m", f"sequence {self.step}"
        )
        t.claims.clear()
        self.saved(t, receipt, t.live)

    def preview(self, worker, cmd, *, suggested=False):
        """Only accept concrete advice that immediately passes its own preview."""
        tried = set()
        while True:
            plan = self.call(worker, *cmd, "--preview", code=0 if suggested else (0, 4))
            if plan["ok"]:
                return plan
            message = plan["error"]["message"]
            steps = re.findall(
                r"atc depends (\d+) (\d+) (?:--via (\d+\.\d+) )?--preview", message
            )
            groups = re.findall(r"atc restack (\d+(?: \d+)*) --preview", message)
            assert len(steps) + len(groups) == 1, plan["error"]
            if groups:
                anchors = tuple(map(int, groups[0].split()))
                key = ("branch", tuple((i, self.tip[i]) for i in anchors))
                assert key not in tried, ("repeated group", key)
                tried.add(key)
                self.restacks(anchors)
                if cmd[0] == "depends":
                    i, j = map(int, cmd[1:3])
                    if self.parent.get(i) == j and self.parent_tip[i] == self.tip[j]:
                        return None
            else:
                upper, lower = map(int, steps[0][:2])
                assert (
                    self.parent[upper] == lower
                    and self.parent_tip[upper] != self.tip[lower]
                )
                via = steps[0][2] or None
                key = (upper, lower, via or self.tip[lower])
                assert key not in tried, ("repeated suggestion", key)
                tried.add(key)
                self.check()
                self.actions[
                    "sibling_restack" if worker is None else "reviewed_restack"
                ] += 1
                self.link(upper, lower, via=via, suggested=True)

    def link(self, i, j, *, via=None, suggested=False):
        self.actions["link"] += 1
        assert i not in self.chain(j) and (
            self.valid(j)
            or self.parent.get(i) == j
            and self.parent_tip[i] != self.tip[j]
        )
        cmd = ("depends", str(i), str(j))
        if via:
            assert self.parent[i] == j and self.parent_tip[i] != self.tip[j]
            lower, n = map(int, via.split("."))
            assert lower == j
            target = self.by_id[j].revisions[n - 1][0]
            assert target != self.tip[j] and target != self.parent_tip[i]
            assert any(
                self.parent_tip[k] == target
                for k in self.parent
                if k != i and self.parent[k] == j
            )
            assert self.parent_tip[i] in [
                oid for oid, _ in self.by_id[j].revisions[: n - 1]
            ]
            cmd = (*cmd, "--via", via)
            self.actions["via"] += 1
        plan = self.preview(None, cmd, suggested=suggested)
        if plan is None:
            return
        if not via:
            target = self.tip[j]
        assert (
            plan["review"]["parent_tip"] == target and plan["review"].get("via") == via
        )
        if via or not self.valid(j):
            assert plan["review"]["pinned_ancestors"] == self.members[target], plan[
                "review"
            ]
            assert "atc depends" in plan["review"]["follow_up"], plan["review"]
        receipt = self.call(None, *cmd, "--apply", plan["plan"])
        self.parent[i] = j
        self.parent_tip[i] = target
        t = self.by_id[i]
        self.saved(t, receipt, t.live)

    def restacks(self, anchors):
        assert anchors and list(anchors) == sorted(set(anchors))
        expected = set()
        for anchor in anchors:
            assert self.valid(anchor)
            assert set(anchors).intersection(self.chain(anchor)) == {anchor}
            branch = {
                i for i in self.tip if anchor in self.chain(i) and not self.valid(i)
            }
            assert branch, ("unnecessary branch replays", anchor, self.parent)
            assert expected.isdisjoint(branch)
            expected.update(branch)
        cmd = ("restack", *map(str, anchors))
        self.check()
        plan = self.call(None, *cmd, "--preview")
        assert plan["review"]["task"] == anchors[0]
        assert plan["review"].get("anchors") == (
            list(anchors) if len(anchors) > 1 else None
        )
        assert set(plan["review"]["affected"]) == expected
        members = plan["review"]["branch"]
        for step in members:
            i = step["task"]
            assert i in expected and step["source"] == self.tip[i]
            assert (
                step["parent"] == self.parent[i]
                and step["old_parent"] == self.parent_tip[i]
            )
            assert step["paths"] == [f"pkg-{i}/a"]
        result = self.call(None, *cmd, "--apply", plan["plan"])
        assert len(result["checkpoints"]) == len(members) == len(expected)
        self.actions["grouped_restack"] += 1
        if len(anchors) > 1:
            self.actions["multi_root_restack"] += 1
        self.generation += 1
        for step, cp in zip(members, result["checkpoints"], strict=True):
            i = cp["task"]
            assert (
                i == step["task"]
                and cp["tree"] == step["tree"]
                and cp["source"] == self.tip[i]
            )
            assert self.parent[i] not in expected
            self.parent_tip[i] = self.tip[self.parent[i]]
            task = self.by_id[i]
            receipt = dict(
                generation=result["generation"],
                checkpoint=f"{i}.{cp['number']}",
                commit=cp["commit"],
            )
            self.saved(task, receipt, task.saved, grouped=True)
            expected.remove(i)
        self.check()

    def saved(self, t, receipt, files, grouped=False):
        if not grouped:
            self.generation += 1
        i = t.number
        assert receipt["generation"] == self.generation
        t.saved = dict(files)
        oid = receipt["commit"]
        self.history[oid] = dict(files)
        self.tip[i] = oid
        inherited = self.members[self.parent_tip[i]] if i in self.parent_tip else {}
        assert str(i) not in inherited, ("self inheritance", i, inherited)
        self.members[oid] = {**inherited, str(i): oid}
        t.revisions.append((oid, dict(files)))
        label = f"{i}.{len(t.revisions)}"
        assert receipt["checkpoint"] == label
        cp = self.call(None, "show", label, "--stat")["checkpoint"]
        assert cp["members"] == self.members[oid], (cp["members"], self.members[oid])
        assert cp["parent_tip"] == self.parent_tip.get(i, self.head)
        expected = dict(self.base)
        for task in self.tasks:
            owner = self.members[oid].get(str(task.number))
            expected.update(
                self.history[owner] if owner else self.base_tree[task.number]
            )
        self.verify_tree(oid, expected)
        if not grouped:
            self.check()

    def check(self):
        status = self.verify()
        assert status["membership"] == {str(n): oid for n, oid in self.tip.items()}
        for view in status["tasks"]:
            num = view["id"]
            if num not in self.tip:
                continue
            assert view.get("parent") == self.parent.get(num), view
            assert (not view.get("blocker")) == self.valid(num), view

    def verify_stack(self, i):
        self.actions["stack"] += 1
        reply = self.call(
            None,
            "check",
            "all",
            "--stack",
            str(i),
            "--wait",
            code=0 if self.valid(i) else 4,
        )
        if not self.valid(i):
            return
        assert self.chain(i) == [x["task"] for x in reply["requests"]]
        for r in reply["requests"]:
            assert r["applicable"] is True
            actual = r["receipt"]["input"]
            assert self.members[self.tip[r["task"]]] == actual["members"]
            assert self.tip[r["task"]] == actual["commit"]

    def run(self, iterations):
        started = time.monotonic()
        for self.step in range(1, iterations + 1):
            active = [n for n in self.by_id if self.valid(n)]
            links = [
                (n, j)
                for n in self.by_id
                for j in active
                if n not in self.chain(j)
                and (self.parent.get(n) != j or self.parent_tip[n] != self.tip[j])
            ]
            roll = self.random.randrange(10)
            if roll < 5 and links:
                op = self.link
                args = self.random.choice(links)
            elif roll < 9:
                op = self.edit
                args = (self.random.choice(active),)
            else:
                op = self.verify_stack
                args = (self.random.choice(list(self.by_id)),)
            with (self.lab / "trace").open("a") as f:
                print(
                    self.step,
                    op.__name__,
                    args,
                    "parents",
                    self.parent,
                    "active",
                    active,
                    file=f,
                )
            op(*args)
            if self.step % 25 == 0 or self.step == iterations:
                self.report(started)


class Concurrent(Exercise):
    """Simultaneous writers, retrying clients, readers, and requesters."""

    def wave(self, action):
        # Each task receives its own process, all launched together. Only
        # the controlling thread updates the independent generation model.
        order = self.random.sample(self.tasks, len(self.tasks))
        gate = Barrier(len(order))

        def launch(task):
            gate.wait()
            return task, action(task)

        with ThreadPoolExecutor(max_workers=len(order)) as pool:
            return list(pool.map(launch, order))

    def compete(self):
        name = f"shared-{self.step}"
        results = self.wave(lambda t: self.call(t, "claim", name, code=(0, 4)))
        winners = [(t, reply) for t, reply in results if reply["ok"]]
        assert len(winners) == 1, results
        worker, reply = winners[0]
        for t, res in results:
            if t != worker:
                assert worker.worker in res["error"]["message"], res
        gen = str(reply["claims"][0]["generation"])
        self.call(worker, "release", name, "--generation", gen)

        def available(t):
            messages = self.call(t, "inbox")["events"]
            notices = [
                e
                for e in messages
                if e["action"] == "available" and e["detail"] == f"{name} released"
            ]
            assert len(notices) == int(t is not worker), (t.number, name, messages[-5:])
            for event in messages:
                self.call(t, "inbox", "--ack", str(event["seq"]))

        self.wave(available)
        self.actions["losing_claims"] += len(results) - 1
        self.actions["winning_claims"] += 1

    def run(self, iterations):
        start = time.monotonic()
        for i in range(1, iterations + 1):
            self.step = i
            if i == 1 or i % 3 == 0:
                self.compete()
            names = {
                t.number: sorted(t.live)[(i + t.number) % len(t.live)]
                for t in self.tasks
            }

            def prepare(t):
                name = names[t.number]
                self.claim(t, {name})
                f = File(
                    f"task {t.number} round {i}\n".encode(), (i + t.number) % 4 == 0
                )
                self.put(name, f)
                t.live[name] = f
                return self.call(t, "renew", "--generation", str(t.claims[name]))

            self.wave(prepare)
            self.verify()

            def save(t):
                return self.call(
                    t,
                    "checkpoint",
                    "-m",
                    f"save {i}",
                    "--request-id",
                    f"round-{i}-{t.number}",
                )

            completed = self.wave(save)
            retried = {t.number: r for t, r in self.wave(save)}
            for t, receipt in sorted(completed, key=lambda pair: pair[1]["generation"]):
                name = names[t.number]
                assert receipt == retried[t.number], (
                    t.number,
                    receipt,
                    retried[t.number],
                )
                assert receipt["released"] == [name] and not receipt["remaining_claims"]
                del t.claims[name]
                self.advance(t, receipt, t.live)
                self.actions["published"] += 1
                self.actions["retried"] += 1
            state = self.verify()
            if i % 4 == 0 or i == iterations:

                def check(t):
                    req = self.call(t, "check", "all", "--workspace", "--wait")[
                        "requests"
                    ][0]
                    receipt = req["receipt"]
                    assert req["applicable"] and receipt["worker"] == t.worker
                    assert receipt["input"]["commit"] == state["integration"]
                    assert (
                        receipt["result"]["valid"]
                        and receipt["result"]["outcome"] == "passed"
                    )
                    assert self.call(t, "receipt", str(req["id"]))["receipt"] == receipt
                    return req

                results = self.wave(check)
                assert len({r["id"] for t, r in results}) == len(self.tasks)
                self.actions["requests"] += len(results)
                self.actions["executions"] += len({r["job"] for t, r in results})
            self.wave(lambda t: self.call(t, "done"))
            for t in self.tasks:
                t.done = True
            self.verify()
            if i % 5 == 0 or i == 1 or i == iterations:
                self.report(start)


@dataclass
class Ticket:
    owner: Task
    rid: int
    job: int
    profile: str
    shade: str
    scope: str
    commit: str
    text: str
    canceled: bool = False

    def key(self):
        return self.profile, self.shade, self.scope, self.commit


class CheckQueue(Concurrent):
    """Block one execution while real requesters share and withdraw work."""

    policy = b"""
[checks.gate]
command=["sh","-ec",'touch "$GATE/started"; while test ! -e "$GATE/go"; do sleep .02; done']
env=["GATE"]
[checks.observe]
command=["sh","-ec",'cat pkg-1/a; echo "$SHADE"']
env=["SHADE"]
[checks.reject]
command=["sh","-ec",'cat pkg-1/a; echo "$SHADE"; exit 19']
env=["SHADE"]
"""

    def edit(self, t):
        name = f"pkg-{t.number}/a"
        self.claim(t, {name})
        t.live[name] = File(f"step {self.step}\n".encode())
        self.put(name, t.live[name])
        self.save(t)
        return self.verify()["integration"]

    def hold(self):
        self.env["GATE"] = str(self.lab)
        (self.lab / "go").unlink(missing_ok=True)
        started = self.lab / "started"
        started.unlink(missing_ok=True)
        gate = self.call(None, "check", "gate", "--workspace")["requests"][0]
        while not started.exists():
            reply = self.call(None, "receipt", str(gate["id"]), code=(0, 3))
            assert "receipt" not in reply, ("gate ended early", reply)
            time.sleep(0.025)
        return gate

    def request(self, t, choice, integration):
        profile, shade, scope = choice
        target = ["--workspace"] if scope == "workspace" else ["--task", "1"]
        expected = (
            integration if scope == "workspace" else self.tasks[0].revisions[-1][0]
        )
        r = self.call(t, "check", profile, *target, extra={"SHADE": shade})["requests"][
            0
        ]
        assert (
            r["status"] == "queued"
            and r["commit"] == expected
            and r["worker"] == t.worker
        ), r
        text = self.tasks[0].saved["pkg-1/a"].data.decode() + shade + "\n"
        return Ticket(t, r["id"], r["job"], profile, shade, scope, expected, text)

    def submit(self, choices, integration, tickets):
        active = {r.key(): r.job for r in tickets if not r.canceled}
        jobs = {r.job for r in tickets}
        wave = self.wave(lambda t: self.request(t, choices[t.number], integration))
        for _, r in wave:
            if r.key() in active:
                assert active[r.key()] == r.job, (
                    "missed share",
                    r.rid,
                    active[r.key()],
                    r.job,
                )
            else:
                assert r.job not in jobs, ("unrelated or canceled job", r.rid, r.job)
                active[r.key()] = r.job
                jobs.add(r.job)
            tickets.append(r)

    def withdraw(self, tickets):
        chosen = [
            r for r in tickets if not r.canceled and self.random.randrange(3) == 0
        ]
        if not chosen:
            return

        def cancel(r):
            reply = self.call(r.owner, "cancel", str(r.rid))
            assert reply["canceled"] == r.rid

        with ThreadPoolExecutor(max_workers=len(self.tasks)) as pool:
            list(pool.map(cancel, chosen))
        for r in chosen:
            r.canceled = True

    def inspect_queue(self, gate, tickets, finished):
        jobs = {}
        after = gate["job"] - 1
        while True:
            page = self.call(None, "jobs", "--after", str(after), "--limit", "3")
            for row in page["jobs"]:
                assert row["id"] > after
                jobs[row["id"]] = row
                after = row["id"]
            if not page["more"]:
                break
            assert page["after"] == after and page["jobs"]
        lead = jobs.pop(gate["job"])
        assert lead["status"] == ("finished" if finished else "running")
        assert jobs.keys() == {r.job for r in tickets}
        for jid, row in jobs.items():
            group = [r for r in tickets if r.job == jid]
            assert set(row["requests"]) == {r.rid for r in group}
            live = [r.rid for r in group if not r.canceled]
            want = ("finished" if finished else "queued") if live else "canceled"
            assert row["status"] == want, (jid, row, want)
            assert row["attempts"] == int(finished and bool(live)), row
            handle = min(live) if live and not finished else None
            assert row.get("wait_request") == handle, row
        return len(jobs)

    def verify_ticket(self, r, current):
        rid = str(r.rid)
        opts = {"SHADE": r.shade}
        code = 8 if r.canceled else int(r.profile == "reject")
        waited = self.call(r.owner, "wait", rid, code=code, extra=opts)["requests"][0]
        saved = self.call(r.owner, "receipt", rid, extra=opts)
        rec = saved["receipt"]
        assert rec == waited["receipt"]
        assert (rec["request"], rec["job"], rec["worker"]) == (
            r.rid,
            r.job,
            r.owner.worker,
        )
        assert rec["input"]["commit"] == r.commit
        assert rec["input"]["selector"] == r.scope
        assert rec["input"]["recipe"]["profile"] == r.profile
        result = rec["result"]
        if r.canceled:
            assert result["outcome"] == "canceled" and not result["valid"]
            return
        assert saved["applicable"] == (r.commit == current[r.scope])
        assert result["valid"] and result["outcome"] == (
            "passed" if code == 0 else "failed"
        )
        assert result["exit_code"] == (0 if code == 0 else 19)
        log = self.call(r.owner, "logs", rid)
        assert (
            log["log"] == r.text
            and log["request"] == r.rid
            and log["job"] == r.job
            and not log["canceled"]
        )
        assert rec["queue_ms"] == max(0, rec["started"] - rec["submitted"])
        assert rec["attempt"] == 1

    def canceled_log(self, r, executed):
        if r.job in executed:
            log = self.call(r.owner, "logs", str(r.rid))
            assert log["canceled"] and log["request"] == r.rid and log["job"] == r.job
            assert log["log"] == r.text
        else:
            failed = self.call(r.owner, "logs", str(r.rid), code=3)
            assert "canceled" in failed["error"]["message"] and "log" not in failed

    def check_notices(self, after, tickets, current):
        # Every uncanceled requester gets a receipt. A task owner gets
        # one extra alert per current failed job only if not among them.
        alive = {r.rid: r for r in tickets if not r.canceled}
        owner = self.tasks[0].worker
        receipts, alerts = [], []
        while True:
            page = self.call(None, "events", "--after", str(after))
            for e in page["events"]:
                if (
                    e["action"] not in ("receipt", "check-failure")
                    or e["recipient"] == "lead"
                ):
                    continue
                rid = int(e["detail"].split()[1])
                r = alive[rid]
                if e["action"] == "check-failure":
                    assert e["recipient"] == owner
                    alerts.append(r.job)
                else:
                    assert e["recipient"] == r.owner.worker
                    assert ("(historical)" in e["detail"]) == (
                        r.commit != current[r.scope]
                    )
                    receipts.append(rid)
            if not page["more"]:
                break
            after = page["after"]
        assert sorted(receipts) == sorted(alive)
        failed = {
            r.job
            for r in alive.values()
            if r.profile == "reject"
            and r.scope == "task"
            and r.commit == current["task"]
        }
        direct = {r.job for r in alive.values() if r.owner.worker == owner}
        assert sorted(alerts) == sorted(failed - direct)
        self.actions["owner_alerts"] += len(alerts)

    def run(self, iterations):
        start = time.monotonic()
        first = self.tasks[0]
        integration = self.edit(first)
        options = [
            (profile, shade, scope)
            for profile in ("observe", "reject")
            for shade in ("amber", "violet")
            for scope in ("workspace", "task")
        ]
        seen = set()
        for i in range(1, iterations + 1):
            self.step = i
            favorite = self.random.choice(options)
            choices = {
                t.number: self.random.choice(options)
                if self.random.randrange(3) == 0
                else favorite
                for t in self.tasks
            }
            before = self.call(None, "status")["sequence"]
            tickets = []
            try:
                gate = self.hold()
                self.submit(choices, integration, tickets)
                self.withdraw(tickets)
                integration = self.edit(
                    first
                    if self.random.randrange(3) == 0
                    else self.random.choice(self.tasks[1:])
                )
                self.submit(choices, integration, tickets)
                self.withdraw(tickets)
                jobs = self.inspect_queue(gate, tickets, False)
            finally:
                (self.lab / "go").touch()
            current = {"workspace": integration, "task": first.revisions[-1][0]}
            self.call(None, "wait", str(gate["id"]))
            with ThreadPoolExecutor(max_workers=len(self.tasks)) as pool:
                list(pool.map(lambda r: self.verify_ticket(r, current), tickets))
                executed = {r.job for r in tickets if not r.canceled}
                list(
                    pool.map(
                        lambda r: self.canceled_log(r, executed),
                        [r for r in tickets if r.canceled],
                    )
                )
            self.inspect_queue(gate, tickets, True)
            self.check_notices(before, tickets, current)
            for r in tickets:
                assert r.rid not in seen
                seen.add(r.rid)
                self.actions["canceled" if r.canceled else "completed"] += 1
                if not r.canceled and r.commit != current[r.scope]:
                    self.actions["historical"] += 1
            self.actions["jobs"] += jobs
            self.actions["joined"] += len(tickets) - jobs
            self.verify()
            if i == 1 or i % 5 == 0 or i == iterations:
                self.report(start)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("atc", type=Path, help="path to a trusted local ATC executable")
    cases = {
        "files": Exercise,
        "drift": Discovery,
        "moves": Moves,
        "stacks": Stack,
        "clients": Concurrent,
        "queue": CheckQueue,
    }
    parser.add_argument("--case", choices=cases, default="files")
    parser.add_argument("--seed", type=int, default=71)
    parser.add_argument("--steps", type=int, default=100)
    parser.add_argument("--tasks", type=int, default=4)
    parser.add_argument("--object-format", choices=("sha1", "sha256"), default="sha1")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Assertions must be enabled")
    if args.tasks < 2 or args.steps < 1:
        parser.error("Choose two or more tasks and at least one step")
    binary = args.atc.resolve(strict=True)
    os.umask(0o077)
    parent = Path(tempfile.gettempdir()).resolve()
    if parent.is_relative_to(Path(__file__).resolve().parents[1]):
        parent = Path("/var/tmp")
    lab = Path(tempfile.mkdtemp(prefix="atc-workflows-", dir=parent))
    try:
        model = cases[args.case]
        model(binary, lab, args.seed, args.tasks, args.object_format).run(args.steps)
    except BaseException:
        print(f"Reproduction at {lab}", file=sys.stderr)
        raise
    else:
        shutil.rmtree(lab)


if __name__ == "__main__":
    main()
