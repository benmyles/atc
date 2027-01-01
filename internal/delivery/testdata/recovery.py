"""Exercise a built ATC binary against local Git, including real process loss."""

import json
from pathlib import Path
from shlex import quote
import shutil
import signal
import subprocess
import sys
import tempfile
import time


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def exercise(binary, root):
    real_git = str(Path(shutil.which("git")).resolve())
    live, review, remote = root / "live", root / "review", root / "origin.git"
    live.mkdir()
    tools = root / "tools"
    tools.mkdir()
    env = dict(PATH=f"{tools}:/usr/bin:/bin", HOME=str(root), XDG_CONFIG_HOME=str(root),
               ATC_STATE_DIR=str(root / "state"), LC_ALL="C", GIT_CONFIG_NOSYSTEM="1")

    def git(*args, cwd=live):
        return subprocess.check_output([real_git, *args], cwd=cwd, env=env,
                                       text=True, timeout=20).strip()

    def atc(*args, expected=0):
        result = subprocess.run([binary, "--json", *args], cwd=live, env=env, text=True,
                                stdout=subprocess.PIPE, timeout=45)
        require(result.returncode == expected, f"{args[0]} returned {result.returncode}: {result.stdout}")
        response = json.loads(result.stdout)
        require(response["ok"] == (expected == 0), "structured status disagrees with exit code")
        return response

    # Keep PATH stable for the lifetime of the verification receipt. The shim
    # runs real Git first. Only the local update's reply and push's exit code
    # are faulted. No hook or shim is installed outside this temporary directory.
    shim = tools / "git"
    shim.write_text(f"""#!/bin/sh
set -e
root={quote(str(root))}
for arg in "$@"; do
    if [ "$arg" = update-ref ] && [ "$PWD" = "$root/review" ]; then
        {quote(real_git)} "$@"
        touch "$root/attached"
        for n in $(seq 1000); do
            if test -f "$root/release"; then touch "$root/exited"; exit 0; fi
            sleep .02
        done
        exit 2
    fi
    if [ "$arg" = push ]; then
        echo attempt >> "$root/attempts"
        {quote(real_git)} "$@"
        exit 12
    fi
done
exec {quote(real_git)} "$@"
""")
    shim.chmod(0o700)
    git("init", "--bare", "--template=", "-q", remote)
    git("init", "--template=", "-b", "main", "-q")
    git("config", "user.name", "ATC trial")
    git("config", "user.email", "atc@example.invalid")
    git("remote", "add", "origin", remote)
    (live / "atc.toml").write_text(
        '[checks.all]\ncommand = ["sh", "-ec", "grep -x reviewed item && '
        'grep -x original human && ! test -e draft"]\n')
    (live / "item").write_text("base\n")
    (live / "human").write_text("original\n")
    git("add", ".")
    git("commit", "-qm", "Base")
    base = git("rev-parse", "HEAD")
    (live / "human").write_text("staged\n")
    git("add", "human")
    (live / "human").write_text("unstaged\n")
    (live / "draft").write_text("excluded\n")
    index = (live / ".git/index").read_bytes()

    atc("init", "--trust")
    atc("task", "add", "Sample", "--owner", "W1")
    atc("--as", "W1", "start", "1")
    atc("--as", "W1", "claim", "item")
    (live / "item").write_text("reviewed\n")
    atc("--as", "W1", "checkpoint", "-m", "Private change")
    atc("--as", "W1", "done")
    export = ["export", "--task", "1", "--dest", str(review)]
    approval = atc(*export, "--preview")["plan"]
    with subprocess.Popen([binary, "--json", *export, "--apply", approval], cwd=live,
                          env=env, stdout=subprocess.DEVNULL) as child:
        try:
            deadline = time.monotonic() + 30
            while not (root / "attached").exists():
                require(child.poll() is None and time.monotonic() < deadline, "no attachment barrier")
                time.sleep(.02)
            child.kill()
            require(child.wait(timeout=5) == -signal.SIGKILL, "export was not interrupted")
        finally:
            (root / "release").touch()
    deadline = time.monotonic() + 5
    while not (root / "exited").exists():
        require(time.monotonic() < deadline, "blocked test shim did not exit")
        time.sleep(.02)
    recovery = atc("recover", "--preview")
    tip = git("rev-parse", "HEAD", cwd=review)
    require(recovery["review"]["observed"]["commit"] == tip, "wrong local recovery candidate")
    export_id = atc("recover", "--apply", recovery["plan"])["export"]
    publish = ["publish", "--export", export_id, "--remote", "origin", "--branch", "review/sample"]
    atc(*publish, "--preview", expected=3)
    request, = atc("check", "all", "--export", export_id, "--wait")["requests"]
    require(request["commit"] == tip and request["applicable"], "export receipt mismatch")
    send = [*publish, "--apply", atc(*publish, "--preview")["plan"], "--request-id", "send-1"]
    atc(*send, expected=4)
    recovery = atc("recover", "--preview")
    require(recovery["review"]["observed"] == "applied", "server acceptance not detected")
    result = atc("recover", "--apply", recovery["plan"])
    require(result == atc(*send), "lost idempotent reply")
    require((root / "attempts").read_text() == "attempt\n", "unexpected second push")
    require(git("rev-parse", "refs/heads/review/sample", cwd=remote) == tip, "remote mismatch")
    require(git("rev-parse", "HEAD") == base and (live / ".git/index").read_bytes() == index
            and (live / "human").read_text() == "unstaged\n"
            and (live / "draft").read_text() == "excluded\n", "development checkout changed")
    print("PASS  Recovered attached export after SIGKILL and acknowledged a lost push reply once.")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("Pass the path to a trusted ATC build")
    with tempfile.TemporaryDirectory(prefix="atc-delivery-") as temp:
        exercise(Path(sys.argv[1]).resolve(strict=True), Path(temp).resolve())
