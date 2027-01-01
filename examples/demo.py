"""Walk through the two-task example in a disposable repository."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def demo(atc, root):
    work = root / "live"
    work.mkdir()
    env = dict(PATH=os.environ["PATH"], HOME=str(root), ATC_STATE_DIR=str(root / "state"),
               GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1",
               GIT_AUTHOR_NAME="ATC demo", GIT_AUTHOR_EMAIL="demo@example.invalid",
               GIT_COMMITTER_NAME="ATC demo", GIT_COMMITTER_EMAIL="demo@example.invalid")

    def run(*args, code=0, echo=True):
        result = subprocess.run(args, cwd=work, env=env, text=True, capture_output=True,
                                stdin=subprocess.DEVNULL, timeout=90)
        if result.returncode != code:
            raise RuntimeError(f"{args} exited {result.returncode}: {result.stderr}{result.stdout}")
        if echo:
            print(result.stdout, end="")
        return result.stdout

    def worker(who, *args):
        return run(atc, "--as", who, *args, echo=False)

    run("git", "init", "-q", "-b", "main")
    for path, body in {
        "auth": "old\n",
        "dashboard": "exit 0\n",
        "notes": "original\n",
        "search": "base\n",
        "atc.toml": '[quick]\ncommand=["sh","-n","dashboard"]\n'
                    '[checks.all]\ncommand=["sh","dashboard"]\n',
    }.items():
        (work / path).write_text(body)
    run("git", "add", ".")
    run("git", "commit", "-qm", "Demo project")
    (work / "notes").write_text("staged by human\n")
    run("git", "add", "notes")
    (work / "notes").write_text("another human edit\n")
    index = (work / ".git/index").read_bytes()
    head = run("git", "rev-parse", "HEAD", echo=False)
    refs = run("git", "show-ref", echo=False)

    run(atc, "init", "--trust", echo=False)
    for i, name in enumerate(("auth", "dashboard", "search"), 1):
        run(atc, "task", "add", name, "--owner", f"W{i}")
        worker(f"W{i}", "start", str(i))
    worker("W3", "claim", "search")
    (work / "search").write_text("unfinished search\n")
    for worker_id, file, new in (
        ("W1", "auth", "validateSession\n"),
        ("W2", "dashboard",
         "grep -qx validateSession auth && grep -qx original notes && grep -qx base search\n"),
    ):
        worker(worker_id, "claim", file)
        (work / file).write_text(new)
        worker(worker_id, "quick")
        plan = json.loads(worker(worker_id, "checkpoint", "--json", "--preview"))
        worker(worker_id, "checkpoint", "--apply", plan["plan"], "-m", f"Implement {file}")
        worker(worker_id, "done")

    print("\nThe workspace passes. Task 2 alone lacks validateSession.")
    run(atc, "check", "all", "--workspace", "--wait")
    run(atc, "check", "all", "--task", "1", "--wait")
    run(atc, "check", "all", "--task", "2", "--wait", code=1)
    run(atc, "status")

    # In an interactive session, inspect the plan before approving it.
    plan = json.loads(run(atc, "--json", "depends", "2", "1", "--preview", echo=False))
    if plan["review"]["paths"] != ["dashboard"] or plan["review"]["parent"] != 1:
        raise RuntimeError("unexpected restack scope")
    print("\nReview the dashboard on top of auth.")
    run(atc, "depends", "2", "1", "--apply", plan["plan"], echo=False)
    run(atc, "check", "all", "--stack", "2", "--wait")
    run(atc, "check", "all", "--workspace", "--wait")
    run(atc, "check", "all", "--workspace", "--final", code=4, echo=False)
    run(atc, "diff", "--task", "2")
    run(atc, "status")
    if not (index == (work / ".git/index").read_bytes()
            and head == run("git", "rev-parse", "HEAD", echo=False)
            and refs == run("git", "show-ref", echo=False)
            and (work / "notes").read_text() == "another human edit\n"
            and (work / "search").read_text() == "unfinished search\n"):
        raise RuntimeError("human or worker state changed")
    print("\nPASS  The stack passed, final refused the busy checkout, and live state survived.")


if __name__ == "__main__":
    executable = shutil.which(sys.argv[1] if len(sys.argv) > 1 else "atc")
    if not executable:
        sys.exit("Provide the ATC binary path or put atc on PATH.")
    with tempfile.TemporaryDirectory(prefix="atc-demo-") as folder:
        demo(Path(executable).resolve(), Path(folder).resolve())
