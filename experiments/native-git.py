#!/usr/bin/env python3
"""Disposable ATC experiment. Only the synthetic files below are supported."""

import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import time


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def exercise(root, db):
    live, store, slot = root / "live", root / "objects.git", root / "verification"
    env = dict(PATH=os.environ["PATH"], HOME=str(root), GIT_CONFIG_NOSYSTEM="1",
               GIT_TERMINAL_PROMPT="0", GIT_AUTHOR_NAME="ATC fixture",
               GIT_AUTHOR_EMAIL="atc@example.invalid", GIT_COMMITTER_NAME="ATC fixture",
               GIT_COMMITTER_EMAIL="atc@example.invalid", LC_ALL="C")

    def git(repo, *args, data=None, index=None):
        options = dict(env)
        if index is not None:
            options["GIT_INDEX_FILE"] = str(index)
        return subprocess.check_output(
            ["git", "-C", repo, *args], env=options, input=data, timeout=30
        ).decode().rstrip("\n")

    def private(*args, **kwargs):
        return git(store, *args, **kwargs)

    def commit(tree, message, *parents):
        flags = [arg for oid in parents for arg in ("-p", oid)]
        return private("commit-tree", tree, *flags, "-m", message)

    def integrate(first, second):
        # A conflicted merge can still print a tree. check_output rejects nonzero exits.
        tree = private("merge-tree", "--write-tree", first, second)
        return commit(tree, "Integration", first, second)

    def pin(oid):
        private("update-ref", f"refs/atc/pins/{oid}", oid)

    def publish(expected, auth, dashboard, combined):
        for oid in (auth, dashboard, combined):
            pin(oid)
        with db:
            row = db.execute(
                "INSERT INTO generations SELECT ?, ?, ?, ? "
                "WHERE ? = (SELECT coalesce(max(id), 0) FROM generations)",
                (expected + 1, auth, dashboard, combined, expected),
            )
        return row.rowcount == 1

    def entry(oid, path):
        return private("ls-tree", oid, "--", path)

    def make_candidate(parent, selection):
        # Only ordinary preselected 100644 fixture files, already captured as bytes.
        with tempfile.TemporaryDirectory(dir=root) as temp:
            index = Path(temp) / "index"
            private("read-tree", parent, index=index)
            for path, data in selection.items():
                blob = private("hash-object", "-w", "--stdin", data=data)
                private("update-index", "--add", "--cacheinfo", "100644",
                        blob, path, index=index)
            return commit(private("write-tree", index=index), "Checkpoint", parent)

    def checkpoint(tip, integrated, path, baseline, preview):
        require(entry(tip, path) == entry(integrated, path) == baseline,
                "different task baseline")
        require(git(live, "diff", "--cached", "--name-only", base, "--", path) == "",
                "protected staged edit")
        require((live / path).read_bytes() == preview, "stale preview")
        oid = make_candidate(tip, {path: preview})
        require(private("diff", "--name-only", tip, oid) == path, "wrong selection")
        return oid

    def expect_refusal(reason, *args):
        try:
            checkpoint(*args)
        except RuntimeError as error:
            require(str(error) == reason, f"unexpected refusal {error}")
        else:
            raise RuntimeError(f"expected refusal for {reason}")

    def select(oid):
        git(slot, "fetch", "--no-tags", "-q", str(store), f"refs/atc/pins/{oid}")
        git(slot, "checkout", "-q", "--detach", oid)
        require(git(slot, "rev-parse", "HEAD") == oid, "wrong job target")
        require((slot / "human").read_text() == "original\n", "human edit leaked")
        require((slot / "other").read_text() == "base\n", "draft leaked")

    def test(oid, expected):
        select(oid)
        result = subprocess.run(["sh", "dashboard"], cwd=slot, env=env, timeout=5)
        require(result.returncode == expected, f"unexpected result for {oid}")

    db.execute("CREATE TABLE generations(id INTEGER PRIMARY KEY, auth, dashboard, combined)")
    git(root, "init", "-q", "-b", "main", str(live))
    git(root, "init", "-q", "--bare", str(store))
    git(root, "init", "-q", "-b", "main", str(slot))
    lines = [f"line {n}" for n in range(30)]
    for name, value in {
        "auth": "old-api", "dashboard": "exit 0", "human": "original",
        "other": "base", "shared.txt": "\n".join(lines), ".gitignore": "node_modules/",
    }.items():
        (live / name).write_text(value + "\n")
    git(live, "add", ".")
    git(live, "commit", "-qm", "Base")
    base = git(live, "rev-parse", "HEAD")
    (live / "human").write_text("staged\n")
    git(live, "add", "human")
    (live / "human").write_text("unstaged\n")
    (live / "other").write_text("third worker's draft\n")
    before = (live / ".git/index").read_bytes()
    refs = git(live, "show-ref")
    private("fetch", "--no-tags", "-q", str(live), f"{base}:refs/atc/base")

    def edit(path, content):
        (live / path).write_bytes(content)
        return content

    # Independent task changes with a hidden runtime dependency.
    a = checkpoint(base, base, "auth", entry(base, "auth"), edit("auth", b"new-api\n"))
    b = checkpoint(base, a, "dashboard", entry(base, "dashboard"),
                   edit("dashboard", b"grep -qx new-api auth\n"))
    both = integrate(a, b)
    require(publish(0, a, b, both), "initial generation failed")
    test(both, 0)
    marker = slot / "node_modules" / "warm"
    marker.parent.mkdir()
    marker.write_text("warm")
    test(b, 1)
    print("PASS  Integration passes, but the dashboard alone fails.")

    # The integration contains exactly A and B, so its tree can be reparented on A.
    stacked = commit(private("rev-parse", f"{both}^{{tree}}"), "Dashboard on auth", a)
    require(publish(1, a, stacked, stacked), "stack update failed")
    test(stacked, 0)
    require(marker.read_text() == "warm", "cache marker lost")
    print("PASS  The explicit stack passes and retains the ignored cache marker.")

    # Start a real command and hold it at a barrier while a new generation arrives.
    command = 'touch "$HOME/started"; read -r go; sh dashboard'
    with subprocess.Popen(["sh", "-ec", command], cwd=slot, env=env,
                          stdin=subprocess.PIPE) as running:
        deadline = time.monotonic() + 5
        while not (root / "started").exists():
            require(time.monotonic() < deadline and running.poll() is None, "no barrier")
            time.sleep(0.01)
        newer = checkpoint(a, stacked, "auth", entry(a, "auth"),
                           edit("auth", b"changed-api\n"))
        # Replay B's contribution onto the new A. The test now needs fixing.
        updated = commit(private("merge-tree", "--write-tree", newer, b),
                         "Restack dashboard", newer)
        require(publish(2, newer, updated, updated), "generation update failed")
        require(not publish(2, a, b, both), "stale publication accepted")
        running.communicate(b"go\n", timeout=5)
        require(running.returncode == 0, "running job saw a newer revision")
    test(updated, 1)
    test(stacked, 0)
    print("PASS  Jobs stay pinned, stale writers lose and old results are reproducible.")

    # A separate scenario starts with two independent tasks at the original base.
    original = entry(base, "shared.txt")
    lines[0] = "A-only"
    path = "shared.txt"
    first = checkpoint(base, base, path, original, edit(path, ("\n".join(lines) + "\n").encode()))
    lines[-1] = "B-only"
    captured = edit(path, ("\n".join(lines) + "\n").encode())
    wrong = make_candidate(base, {path: captured})
    integrate(first, wrong)  # Git reports a clean merge despite the contamination.
    require("A-only" in private("show", f"{wrong}:{path}"), "missing negative control")
    current = entry(first, path)
    expect_refusal("different task baseline", base, first, path, current, captured)
    good = checkpoint(first, first, path, current, captured)
    diff = private("diff", first, good, "--", path)
    require("+B-only" in diff and "+A-only" not in diff, "contaminated diff")
    edit(path, b"external change\n")
    expect_refusal("stale preview", first, first, path, current, captured)
    print("PASS  Mixed baselines and stale previews are refused despite a clean merge.")

    # An exit status of zero alone cannot prove the original inputs passed.
    subprocess.run(["sh", "-ec", "echo rewritten > auth"], cwd=slot, env=env,
                   check=True, timeout=5)
    require(git(slot, "diff", "--name-only", "HEAD") == "auth", "mutation missed")
    print("PASS  A successful process that changes a source input is detectable.")

    expect_refusal("protected staged edit", base, base, "human", entry(base, "human"),
                   (live / "human").read_bytes())
    require(git(live, "rev-parse", "HEAD") == base, "HEAD moved")
    require(git(live, "show-ref") == refs, "live refs changed")
    require(git(live, "show", ":human") == "staged", "staged edit changed")
    require((live / ".git/index").read_bytes() == before, "index bytes changed")
    require((live / "human").read_text() == "unstaged\n", "human edit changed")
    require((live / "other").read_text() == "third worker's draft\n", "draft changed")
    print("PASS  Human staged and unstaged edits, drafts, refs and index are intact.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="atc-native-") as temp:
        directory = Path(temp).resolve()
        connection = sqlite3.connect(directory / "state.sqlite")
        try:
            exercise(directory, connection)
        finally:
            connection.close()
