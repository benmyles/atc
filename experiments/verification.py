#!/usr/bin/env python3
"""Check preparation, cache reuse and evidence in a disposable ATC checkout.

The model chooses edits and checks from a seed. Two installers consume
independent lockfiles. The second also consumes the first step's result.
Their actual outputs and the command log are checked independently of the
runner's own decisions. Fail immediately and preserve the lab on a mismatch.
"""

import argparse
import json
import os
import random
import shutil
import subprocess
import sys
import tempfile
import time
from collections import Counter
from dataclasses import dataclass
from pathlib import Path

# Keep the action order stable for seed replay.
WEIGHTS = {
    "latest": 24,
    "historical": 6,
    "final": 3,
    "corrupt-A": 4,
    "corrupt-B": 4,
    "env": 4,
    "edit-a": 6,
    "edit-b": 6,
    "edit-src": 9,
    "clean": 2,
    "fail": 3,
    "mutate": 2,
    "alter": 2,
    "switch": 4,
}
PROFILES = {"switch": "second", "fail": "failure", "alter": "alter", "mutate": "mutate"}
EDITS = {"edit-a": "a.lock", "edit-b": "b.lock", "edit-src": "source.txt"}


def policy():
    text = """[prepare.libs]
command=["sh","-ec",'mkdir -p vendor/libs; echo "$FLAVOR $(cat a.lock)" >vendor/libs/lib; echo installedA']
inputs=["a.lock"]
outputs=["vendor/libs"]
env=["FLAVOR"]

[prepare.tools]
command=["sh","-ec",'mkdir -p vendor/tools; echo "$(cat vendor/libs/lib) $(cat b.lock)" >vendor/tools/tool; echo installedB']
inputs=["b.lock"]
outputs=["vendor/tools"]
"""
    for name, ending in {
        "all": "true",
        "second": "true",
        "alter": "echo changed >>vendor/libs/lib",
        "failure": "exit 9",
        "mutate": "echo wrong >>source.txt",
    }.items():
        text += """
[checks.%s]
prepare=["libs","tools"]
caches=[".build"]
command=["sh","-ec",'''
test ! -e "$HOME/transient" && test ! -e scratch || exit 13
echo "inputs=$(cat vendor/tools/tool) $(cat source.txt)"
if test -e .build/count; then echo "cache=$(cat .build/count)"; fi
mkdir -p .build "$HOME/.cache"
n=0
if test -e .build/count; then n=$(cat .build/count); fi
echo "$((n+1))" >.build/count
if test -e "$HOME/.cache/count"; then echo warmhome; fi
echo used >"$HOME/.cache/count"
echo used >"$HOME/transient"
echo used >scratch
%s
''']
""" % (name, ending)
    return text


@dataclass(frozen=True)
class Revision:
    checkpoint: str
    commit: str
    files: dict[str, str]


@dataclass(frozen=True)
class Installed:
    libs: str
    tools: str
    profile: str
    cache: int
    slot: int


class Model:
    def __init__(self, exe, lab, seed, object_format):
        self.exe, self.lab = exe, lab
        self.rng = random.Random(seed)
        self.stats = Counter()
        self.cwd = lab / "work tree"
        self.cwd.mkdir()
        git = shutil.which("git")
        if not git:
            raise RuntimeError("Git is required")
        self.env = dict(
            PATH=os.pathsep.join((str(Path(git).resolve().parent), os.defpath)),
            HOME=str(lab),
            ATC_STATE_DIR=str(lab / "state"),
            GOMAXPROCS="2",
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_CONFIG_NOSYSTEM="1",
            GIT_ALLOW_PROTOCOL="file",
            GIT_TERMINAL_PROMPT="0",
            LANG="C.UTF-8",
            FLAVOR="blue",
        )
        self.git("init", "--quiet", "-b", "main", "--object-format=" + object_format)
        self.live = {"source.txt": "s0", "a.lock": "a0", "b.lock": "b0"}
        for name, value in self.live.items():
            (self.cwd / name).write_text(value + "\n")
        (self.cwd / "atc.toml").write_text(policy())
        (self.cwd / ".gitignore").write_text("vendor/\n.build/\n")
        self.git("add", "--", ".")
        self.git(
            "-c",
            "user.name=Test",
            "-c",
            "user.email=test@example.invalid",
            "commit",
            "-qm",
            "init",
        )
        self.stable = self.metadata()
        self.state = Path(self.atc("init", "--trust")["state"])
        assert (
            self.state.is_relative_to(lab / "state")
            and self.state.resolve() == self.state
        )
        self.atc("task", "add", "reuse", "--owner", "Operator")
        self.atc("start", "1")
        self.history = []
        self.checkpoint("source.txt", 1)
        self.last = None
        self.receipt = None

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.cwd, env=self.env)

    def metadata(self):
        return self.git("show-ref"), (self.cwd / ".git/index").read_bytes()

    def atc(self, *args, code=0):
        r = subprocess.run(
            [str(self.exe), "--as", "Operator", "--json", *args],
            cwd=self.cwd,
            env=self.env,
            capture_output=True,
        )
        result = json.loads(r.stdout)
        assert result["version"] == 1 and result["ok"] == (code == 0)
        assert r.returncode == code, (args, code, r.returncode, result.get("error"))
        return result

    def checkpoint(self, name, i):
        self.atc("claim", name)
        self.live[name] = name[0] + str(i)
        (self.cwd / name).write_text(self.live[name] + "\n")
        cp = self.atc("checkpoint", "-m", f"revision {i}")
        self.history.append(Revision(cp["checkpoint"], cp["commit"], dict(self.live)))

    def change(self, mode, i):
        if mode == "clean":
            self.atc("clean")
            self.last = None
        elif mode == "env":
            self.env["FLAVOR"] = "green" if self.env["FLAVOR"] == "blue" else "blue"
        elif mode in EDITS:
            self.checkpoint(EDITS[mode], i)
        elif mode.startswith("corrupt") and self.last:
            target = "libs/lib" if mode == "corrupt-A" else "tools/tool"
            path = self.state / "verification" / str(self.last.slot) / "vendor" / target
            assert path.is_file() and path.resolve() == path
            path.write_text("tampered\n")
            self.stats["outputs_changed"] += 1

    def expected(self, mode, profile, rev):
        a = self.env["FLAVOR"] + " " + rev.files["a.lock"]
        b = a + " " + rev.files["b.lock"]
        prior = self.last
        reuse = []
        if prior and prior.libs == a and mode not in ("final", "corrupt-A"):
            reuse.append("libs")
            if prior.tools == b and mode != "corrupt-B":
                reuse.append("tools")
        cache = prior.cache if len(reuse) == 2 and prior.profile == profile else 0
        lines = ["installedA", "installedB"][len(reuse) :]
        lines.append("inputs=" + b + " " + rev.files["source.txt"])
        if cache:
            lines.append("cache=" + str(cache))
        if prior and mode != "final":
            lines.append("warmhome")
        return a, b, reuse, cache, lines

    def verify(self, mode, i):
        self.change(mode, i)
        profile = PROFILES.get(mode, "all")
        rev = self.history[-1]
        args = ["--workspace"]
        if mode == "historical":
            rev = self.rng.choice(self.history)
            args = ["--checkpoint", rev.checkpoint]
        elif mode == "final":
            args.append("--final")
        a, b, reuse, cache, expected = self.expected(mode, profile, rev)
        with (self.lab / "trace.jsonl").open("a") as trace:
            print(
                json.dumps(
                    dict(
                        step=i,
                        mode=mode,
                        commit=rev.commit,
                        reuse=reuse,
                        expected=expected,
                    )
                ),
                file=trace,
            )

        # The previous receipt is immutable even after edits, a different
        # runtime, invalidated outputs or explicit scratch cleanup.
        if self.receipt:
            recorded = self.atc("receipt", str(self.receipt["request"]))
            assert recorded["receipt"] == self.receipt
        code = {"failure": 1, "alter": 7, "mutate": 7}.get(profile, 0)
        reply = self.atc("check", profile, *args, "--wait", code=code)
        req = reply["requests"][0]
        rec = req["receipt"]
        result = rec["result"]
        lines = self.atc("logs", str(req["id"]))["log"].splitlines()
        assert (
            rec["input"]["selector"] == args[0][2:]
            and rec["input"]["commit"] == rev.commit
        )
        assert rec["input"]["final"] == (mode == "final")
        assert result["valid"] == (code != 7)
        assert result["outcome"] == ("failed" if code == 1 else "passed")
        assert result["exit_code"] == (9 if code == 1 else 0)
        assert (result.get("reused") or []) == reuse, (i, mode, result, reuse)
        assert (result.get("prepared") or []) == ["libs", "tools"][len(reuse) :]
        assert lines == expected, (i, mode, lines, expected)
        assert req["applicable"] == (rev.commit == self.history[-1].commit)
        assert self.metadata() == self.stable
        for name, v in self.live.items():
            assert (self.cwd / name).read_text() == v + "\n", name
        assert not any((self.cwd / x).exists() for x in ["vendor", ".build", "scratch"])
        self.receipt = rec

        slot = result["slot"]
        if self.last:
            assert self.last.slot == slot
        work = self.state / "verification" / str(slot)
        if code == 7:
            self.last = None
        else:
            assert (work / "vendor/libs/lib").read_text() == a + "\n"
            assert (work / "vendor/tools/tool").read_text() == b + "\n"
            assert (work / ".build/count").read_text() == str(cache + 1) + "\n"
            self.last = Installed(a, b, profile, cache + 1, slot)
        self.stats[mode] += 1
        self.stats["steps_reused"] += len(reuse)
        self.stats["steps_prepared"] += 2 - len(reuse)

    def run(self, args):
        start = time.monotonic()
        for i in range(1, args.steps + 1):
            mode = (
                self.rng.choices(list(WEIGHTS), list(WEIGHTS.values()))[0]
                if i > 1
                else "latest"
            )
            self.verify(mode, i)
            if i == 1 or i == args.steps or i % 50 == 0:
                print(
                    json.dumps(
                        dict(
                            seed=args.seed,
                            object_format=args.object_format,
                            verified=i,
                            seconds=round(time.monotonic() - start, 3),
                            actions=self.stats,
                        )
                    ),
                    flush=True,
                )
        assert (
            self.atc("receipt", str(self.receipt["request"]))["receipt"] == self.receipt
        )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("atc", type=Path, help="path to a trusted local ATC executable")
    parser.add_argument("--steps", type=int, default=50)
    parser.add_argument("--seed", type=int, default=71)
    parser.add_argument("--object-format", choices=("sha1", "sha256"), default="sha1")
    args = parser.parse_args()
    if not __debug__ or args.steps < 1:
        parser.error("Enable assertions and select a positive step count")
    exe = args.atc.resolve(strict=True)
    os.umask(0o077)
    parent = Path(tempfile.gettempdir()).resolve()
    if parent.is_relative_to(Path(__file__).resolve().parents[1]):
        parent = Path("/var/tmp")
    lab = Path(tempfile.mkdtemp(prefix="atc-verification-", dir=parent))
    try:
        Model(exe, lab, args.seed, args.object_format).run(args)
    except BaseException:
        print(f"Reproduction at {lab}", file=sys.stderr)
        raise
    else:
        shutil.rmtree(lab)


if __name__ == "__main__":
    main()
