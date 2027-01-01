"""Offline processes in disposable Linux namespaces with explicit image roots."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import selectors
import shutil
import signal
import subprocess
import tempfile
import time

from .cases import Result
from .common import Reject


class MissingCommand(RuntimeError):
    """The container started but the requested executable could not start."""


BASE_ENV = dict(PATH="/usr/bin:/bin", HOME="/tmp/home", USER="runner",
                LANG="C.UTF-8", LC_ALL="C.UTF-8", TZ="UTC",
                GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL="/dev/null",
                GIT_TERMINAL_PROMPT="0", GIT_OPTIONAL_LOCKS="0")


def pump(process, stdin, timeout, limit):
    """Limit both output streams while continuing to service stdin."""
    deadline = time.monotonic() + timeout
    data = memoryview(stdin)
    out, err = bytearray(), bytearray()
    with selectors.DefaultSelector() as events:
        if data:
            events.register(process.stdin, selectors.EVENT_WRITE)
        else:
            process.stdin.close()
        events.register(process.stdout, selectors.EVENT_READ, out)
        events.register(process.stderr, selectors.EVENT_READ, err)
        while events.get_map():
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise Reject("Process timed out")
            for key, _ in events.select(remaining):
                if key.fileobj == process.stdin:
                    try:
                        data = data[os.write(key.fd, data[:4096]):]
                    except BrokenPipeError:
                        data = None
                    if not data:
                        events.unregister(key.fd)
                        process.stdin.close()
                else:
                    block = os.read(key.fd, 65536)
                    if not block:
                        events.unregister(key.fd)
                    key.data.extend(block)
                    if len(key.data) > limit:
                        raise Reject("Process exceeded its output limit")
        try:
            code = process.wait(timeout=deadline - time.monotonic())
        except subprocess.TimeoutExpired as exc:
            raise Reject("Process timed out") from exc
    return Result(code, bytes(out), bytes(err))


def bwrap():
    executable = shutil.which("bwrap")
    if not executable or not os.path.isabs(executable):
        raise RuntimeError("Need Bubblewrap on the dedicated Linux grader")
    return Path(executable).resolve()


@dataclass(frozen=True)
class Box:
    image: Path
    env: dict[str, str]

    def run(self, argv, *, cwd="/tmp", mounts=(), env=None, stdin=b"",
            timeout=15, limit=4 << 20):
        """There is deliberately no fallback that runs a submission on the host."""
        args = [str(bwrap()), "--unshare-all", "--unshare-user", "--disable-userns",
                "--new-session", "--die-with-parent", "--clearenv", "--hostname", "trial"]
        # Only the frozen image, synthetic devices and explicit per-run data.
        for src in sorted(self.image.iterdir()):
            if src.name in {"dev", "proc", "tmp", "work", "case"}:
                raise ValueError(f"Reserved image path {src.name}")
            if src.is_symlink():
                args.extend(["--symlink", os.readlink(src), "/" + src.name])
            else:
                args.extend(["--ro-bind", str(src), "/" + src.name])
        args.extend(["--dev", "/dev", "--proc", "/proc",
                     "--size", str(1 << 30), "--tmpfs", "/tmp", "--dir", "/tmp/home"])
        for source, target, writable in mounts:
            args.extend(["--bind" if writable else "--ro-bind", str(source), target])
        for name, value in (BASE_ENV | self.env | (env or {})).items():
            args.extend(["--setenv", name, value])
        with tempfile.TemporaryFile() as status:
            fd = status.fileno()
            args.extend(["--chdir", cwd, "--json-status-fd", str(fd), "--", *argv])
            with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                  stderr=subprocess.PIPE, env={}, pass_fds=(fd,),
                                  start_new_session=True) as process:
                try:
                    result = pump(process, stdin, timeout, limit)
                except BaseException:
                    if process.poll() is None:
                        try:
                            os.killpg(process.pid, signal.SIGKILL)
                        except ProcessLookupError:
                            pass
                    raise
            status.seek(0)
            records = [json.loads(line) for line in status]
        if len(records) == 1 and "child-pid" in records[0] and result.stderr.startswith(b"bwrap: execvp "):
            raise MissingCommand("Missing or invalid executable")
        if (len(records) != 2 or "child-pid" not in records[0]
                or records[1].get("exit-code") != result.code):
            raise RuntimeError("Sandbox failed to launch or supervise the command")
        return result


def init_history(root, messages):
    """Prepare identical empty-commit histories before exposing any case files."""
    env = dict(PATH="/usr/bin:/bin", HOME=str(root), LC_ALL="C", TZ="UTC",
               GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL="/dev/null",
               GIT_AUTHOR_NAME="Test", GIT_AUTHOR_EMAIL="test@example.invalid",
               GIT_COMMITTER_NAME="Test", GIT_COMMITTER_EMAIL="test@example.invalid")

    def git(*args, data=b""):
        subprocess.run(["git", *args], cwd=root, env=env, timeout=10, input=data,
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True)

    git("init", "-q", "--template=", "-b", "main")
    for i, message in enumerate(messages):
        date = f"@{1700000000 + i} +0000"
        env.update(GIT_AUTHOR_DATE=date, GIT_COMMITTER_DATE=date)
        git("commit", "-q", "--cleanup=verbatim", "--allow-empty",
            "--allow-empty-message", "-F", "-", data=message.encode())


def populate(root, case):
    def safe(rel):
        path = root / rel
        if (Path(rel).is_absolute() or ".." in Path(rel).parts
                or ".git" in Path(rel).parts or not path.resolve().is_relative_to(root)):
            raise ValueError("Unsafe case layout")
        return path

    if case.history:
        init_history(root, case.history)
    for rel, data in case.files.items():
        path = safe(rel)
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open("xb") as out:
            out.write(data)
    cwd = safe(case.cwd)
    cwd.mkdir(parents=True, exist_ok=True)
    for rel, dest in case.links.items():
        path = safe(rel)
        if Path(dest).is_absolute() or not (path.parent / dest).resolve().is_relative_to(root):
            raise ValueError("Unsafe case link")
        path.parent.mkdir(parents=True, exist_ok=True)
        path.symlink_to(dest)
    return str(Path("/case") / case.cwd)


def invoke(box, argv, case, *, app=None):
    with tempfile.TemporaryDirectory(prefix="atc-case-") as temp:
        directory = Path(temp).resolve()
        cwd = populate(directory, case)
        mounts = [(directory, "/case", True)]
        if app:
            mounts.append((app, "/app", False))
        try:
            return box.run([*argv, *case.args], cwd=cwd, mounts=mounts,
                           stdin=case.stdin, env=case.env)
        except MissingCommand as exc:
            if app and argv[0].startswith("/app/"):
                raise Reject("Invalid submission executable") from exc
            raise
