#!/usr/bin/env python3
"""Compare a local ATC build with a mixed-file Git LFS model in a disposable repo."""

import argparse
import hashlib
import json
import os
import random
import shutil
import stat
import subprocess
import sys
import tempfile
from collections import Counter
from dataclasses import dataclass
from pathlib import Path

# This runs as the check command in ATC's detached verification slot. Compute
# the expected Git bytes from the expanded files, independently of ATC.
PROBE = rb'''import hashlib
import os
from pathlib import Path
import subprocess as sp

for record in sp.check_output(["git", "ls-tree", "-rz", "HEAD"]).split(b"\0")[:-1]:
    metadata, name = record.split(b"\t", 1)
    mode, kind, oid = metadata.split()
    path = Path(os.fsdecode(name))
    data = path.read_bytes()
    assert bool(int(mode, 8) & 0o100) == bool(path.stat().st_mode & 0o100), path
    if path.suffix == ".asset" and path.parts[0] != "plain" and data:
        digest = hashlib.sha256(data).hexdigest()
        data = (f"version https://git-lfs.github.com/spec/v1\n"
                f"oid sha256:{digest}\nsize {len(data)}\n").encode()
    assert data == sp.check_output(["git", "cat-file", "blob", oid]), path
sp.run(["git", "diff", "--exit-code"], check=True)
sp.run(["git", "lfs", "fsck"], check=True)
'''

NAMES = (
    "art/é.asset",
    "art/one two.asset",
    "art/-leading.asset",
    'art/comma,quote".asset',
    "art/100%f.asset",
    "art/先.asset",
    "plain/ordinary.asset",
    "other.txt",
    "art/tab\t.asset",
    "art/blank.asset",
)
EXTRAS = ("--literal.asset", "art/line\nfeed.asset", "art/:magic.asset", "another", "art/end .asset")
SIZES = (0, 1, 127, 128, 129, 1023, 1024, 1025, 65536, 1048577)


@dataclass(frozen=True)
class File:
    data: bytes
    executable: bool = False

    def stored(self, name):
        if not self.data or not name.endswith(".asset") or name.startswith("plain/"):
            return self.data
        digest = hashlib.sha256(self.data).hexdigest()
        return (
            f"version https://git-lfs.github.com/spec/v1\n"
            f"oid sha256:{digest}\nsize {len(self.data)}\n"
        ).encode()

    def entry(self, name, object_format):
        data = self.stored(name)
        raw = b"blob " + str(len(data)).encode() + b"\0" + data
        mode = "100755" if self.executable else "100644"
        return mode, hashlib.new(object_format, raw).hexdigest()


class Exercise:
    def __init__(self, args, lab):
        self.binary = args.binary.resolve(strict=True)
        self.object_format = args.object_format
        self.random = random.Random(args.seed)
        self.calls = Counter()
        self.root = lab / "shared tree"
        self.root.mkdir()
        self.env = dict(
            HOME=str(lab),
            PATH=os.environ["PATH"],
            GIT_CONFIG_GLOBAL=os.devnull,
            GIT_ALLOW_PROTOCOL="file",
            GIT_TERMINAL_PROMPT="0",
            GIT_CONFIG_NOSYSTEM="1",
            LC_ALL="C.UTF-8",
            ATC_STATE_DIR=str(lab / "state"),
            GOMAXPROCS="2",
            GIT_AUTHOR_NAME="ATC Test",
            GIT_AUTHOR_EMAIL="test@example.invalid",
            GIT_COMMITTER_NAME="ATC Test",
            GIT_COMMITTER_EMAIL="test@example.invalid",
        )
        self.git("init", "-q", "-b", "main", "--object-format=" + self.object_format)
        self.git("lfs", "install", "--local")
        self.files = {
            ".gitattributes": File(b"*.asset filter=lfs diff=lfs merge=lfs -text\n"),
            "plain/.gitattributes": File(b"*.asset -filter -diff -merge -text\n"),
            "atc.toml": File(b'[checks.all]\ncommand=["python3","-I","probe.py"]\n'),
            "probe.py": File(PROBE),
        }
        for i, name in enumerate(NAMES):
            self.files[name] = File(self.random.randbytes(SIZES[i]), bool(i % 2))
        for name in self.files:
            self.write(name)
        self.git("add", "--", ".")
        self.git("commit", "-qm", "base")
        self.index = (self.root / ".git/index").read_bytes()
        self.head = self.git("rev-parse", "HEAD").strip().decode()
        for name in NAMES[1::2]:
            self.write(name, pointer=True)
        project = self.atc("init", "--trust")
        assert not project["project"]["preexisting"], project["project"]["preexisting"]
        self.store = Path(project["state"]) / "objects.git"
        self.verify(self.head)
        self.atc("task", "add", "mix", "--owner", "T")
        self.atc("start", "1")
        # Only the synthetic live cache. Every later restore and check must
        # work from retained content, including untouched pointer-only files.
        shutil.rmtree(self.root / ".git/lfs/objects")

    def run(self, *args, cwd=None):
        proc = subprocess.run(
            args, cwd=cwd or self.root, env=self.env, capture_output=True, timeout=120
        )
        if proc.returncode:
            raise RuntimeError((args, proc.returncode, proc.stderr[:500], proc.stdout[:800]))
        return proc.stdout

    def git(self, *args, cwd=None):
        return self.run("git", *args, cwd=cwd)

    def atc(self, *args):
        self.calls[args[0]] += 1
        return json.loads(self.run(self.binary, "--json", "--as", "T", *args))

    def write(self, name, pointer=False):
        path = self.root / name
        item = self.files[name]
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(item.stored(name) if pointer else item.data)
        path.chmod(0o755 if item.executable else 0o644)

    def verify(self, commit):
        tree = self.git("ls-tree", "-rz", commit, cwd=self.store)
        entries = {}
        for record in tree.split(b"\0")[:-1]:
            meta, path = record.split(b"\t", 1)
            mode, kind, oid = meta.split()
            assert kind == b"blob"
            entries[os.fsdecode(path)] = mode.decode(), oid.decode()
        assert entries.keys() == self.files.keys(), entries.keys() ^ self.files.keys()
        for name, item in self.files.items():
            assert entries[name] == item.entry(name, self.object_format), name
            path = self.root / name
            raw = item.stored(name)
            assert path.read_bytes() in (item.data, raw), name
            assert bool(path.stat().st_mode & stat.S_IXUSR) == item.executable, name
            if raw != item.data:
                oid = hashlib.sha256(item.data).hexdigest()
                media = self.store / "lfs/objects" / oid[:2] / oid[2:4] / oid
                assert media.read_bytes() == item.data, name
        assert (self.root / ".git/index").read_bytes() == self.index
        assert self.git("rev-parse", "HEAD").strip().decode() == self.head
        status = self.atc("status")
        for field in ("claims", "drafts", "changes", "drift"):
            assert not status[field], field
        assert status["integration"] == commit

    def edit(self, step):
        rng = self.random
        chosen = rng.sample(NAMES + EXTRAS, rng.choice((1, 1, 2, 2, 3)))
        for name in chosen:
            read = self.atc("read", "--", name)
            assert read["absent"] == (name not in self.files), name
            if name in self.files:
                assert read["entry"]["oid"] == self.files[name].entry(name, self.object_format)[1]
        self.atc("claim", "--", *chosen)
        for name in chosen:
            old = self.files.get(name)
            choice = rng.randrange(7)
            if old and choice == 0:
                (self.root / name).unlink()
                del self.files[name]
                continue
            if old and choice == 1:
                item = File(old.data, not old.executable)
            else:
                item = File(rng.randbytes(rng.choice(SIZES)), rng.choice((False, True)))
                if old == item:
                    item = File(item.data + b"!", item.executable)
            self.files[name] = item
            self.write(name)
        self.atc("diff", "--mine")
        plan = self.atc("checkpoint", "--preview")
        return self.atc("checkpoint", "--apply", plan["plan"], "-m", f"change {step}")

    def exercise(self, steps):
        history = []
        for step in range(1, steps + 1):
            if step % 11 == 0:
                options = [(n, v) for n, v in enumerate(history, 1) if v != self.files]
                n, target = self.random.choice(options)
                plan = self.atc("restore", f"1.{n}", "--preview")
                result = self.atc("restore", f"1.{n}", "--apply", plan["plan"])
                self.files = target.copy()
            else:
                result = self.edit(step)
            history.append(self.files.copy())
            assert result["checkpoint"] == f"1.{step}"
            if step % 4 == 0:
                for name in self.random.sample(list(self.files), 2):
                    if self.files[name].stored(name) != self.files[name].data:
                        self.write(name, pointer=True)
            self.verify(result["integration"])
            if step % 7 == 0:
                self.atc("check", "all", "--task", "1", "--wait")
                count = sum(f.stored(n) != f.data for n, f in self.files.items())
                assert self.atc("doctor")["git_lfs"]["integration_files"] == count
        self.atc("done")
        self.atc("check", "all", "--workspace", "--final")
        self.verify(result["integration"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("--object-format", choices=("sha1", "sha256"), default="sha1")
    parser.add_argument("--seed", type=int, default=90021)
    parser.add_argument("--steps", type=int, default=22)
    args = parser.parse_args()
    if not __debug__ or args.steps < 1:
        parser.error("enable assertions and choose a positive number of steps")
    lab = Path(tempfile.mkdtemp(prefix="atc-lfs-model-"))
    try:
        run = Exercise(args, lab)
        run.exercise(args.steps)
    except BaseException:
        print(f"Failed with seed {args.seed}. Retained {lab}", file=sys.stderr)
        raise
    shutil.rmtree(lab)
    print(json.dumps(dict(seed=args.seed, steps=args.steps, format=args.object_format, calls=run.calls)))


if __name__ == "__main__":
    main()
