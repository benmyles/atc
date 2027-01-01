"""Local Codex harness in isolated toolchain images, with a private role home."""

import contextlib
import json
import os
from pathlib import Path
import re
import selectors
import signal
import shutil
import stat
import subprocess
import tempfile
import time

from codex_team import TEAM, EFFORT, command
from fixtures import CASES, profile
from judge.common import Reject, judge_dir, tree_hash, sha256
from judge.freeze import VERSIONS, target
from judge.policy import CACHES, OFFLINE
from judge.runtime import bwrap
from study_meter import Meter, check_role


NAMES = (".git", ".agents", ".aws", ".codex")
EVENT_BYTES = 32 << 20  # Single JSONL record, independent of total output.


def is_hash(value):
    return isinstance(value, str) and bool(re.fullmatch("[0-9a-f]{64}", value))


def absolute(name):
    path = Path(name)
    if not path.is_absolute() or path.resolve(strict=True) != path:
        raise ValueError(f"Expected an absolute, canonical path for {path.name}")
    return path


def permissions(treatment):
    """Codex protects private client state from tools inside the outer image."""
    return """default_permissions = "trial"
approval_policy = "never"
allow_login_shell = false
web_search = "disabled"
service_tier = "default"

[agents]
enabled = false

[features]
apps = false
browser_use = false
computer_use = false
daemon_auto_start = false
daemon_updates = false
hooks = false
image_generation = false
memories = false
multi_agent_v2 = false
plugins = false
remote_plugin = false
shell_snapshot = false

[permissions.trial.network]
enabled = false

[permissions.trial.filesystem]
":root" = "read"
"/session" = "deny"
"/etc/resolv.conf" = "deny"
"/home" = "write"
"/tmp" = "write"
"/workspace/port" = "write"
"/work" = "write"
""" + ('"/state" = "write"\n' if treatment else "")


def developer_tools():
    """Explicit read-only editing utilities, identical in both arms.

    The judge images intentionally contain only build/runtime dependencies.
    The Linux host supplies basic text processing and editing commands for
    development. Never mount a host bin directory or upstream application.
    """
    tools = {}
    for name in ("grep", "awk", "nl", "uniq", "seq", "realpath", "patch", "paste",
                 "tac", "od", "xxd", "tree", "expr", "rmdir", "comm", "fold", "expand"):
        path = Path("/usr/bin") / name
        if path.is_file() and os.access(path, os.X_OK):
            tools["/developer/bin/" + name] = path.resolve(strict=True)
        elif name in ("grep", "awk"):
            raise ValueError(f"Required shell utility unavailable: {name}")
    # GNU awk and expr on the provisioned Fedora images need these extra
    # libraries. Existing image libraries always take precedence.
    for name in ("libgmp.so.10", "libmpfr.so.6"):
        path = Path("/lib64") / name
        if path.is_file():
            tools[str(path)] = path.resolve(strict=True)
    return tools


def identity(path):
    info = path.lstat()
    if (not stat.S_ISDIR(info.st_mode) or stat.S_IMODE(info.st_mode) != 0o555
            or any(path.iterdir())):
        raise ValueError("Unexpected contents or replacement at a reserved sandbox path")
    return info.st_dev, info.st_ino


class ReservedPaths:
    """Prepare shared protected mount points before concurrent CLI startup."""

    def __init__(self, root):
        self.empty = root / "placeholder"
        self.empty.mkdir(mode=0o555)
        self.empty.chmod(0o555)
        self.empty_id = identity(self.empty)
        self.destinations = {"/workspace/port": root / "input/port", "/home": root / "home",
                             "/work": root / "work", "/state": root / "state"}
        self.markers = {}
        for base in self.destinations.values():
            self.reserve(base)

    def reserve(self, base):
        if not stat.S_ISDIR(base.lstat().st_mode):
            raise ValueError("Unexpected trial mount type")
        for name in NAMES:
            path = base / name
            path.mkdir(mode=0o555)
            path.chmod(0o555)
            self.markers[path] = identity(path)

    def mounts(self, arm):
        if identity(self.empty) != self.empty_id:
            raise ValueError("Placeholder identity changed")
        args = []
        for destination, base in self.destinations.items():
            if destination == "/state" and arm != "atc":
                continue
            for name in NAMES:
                path = base / name
                if identity(path) != self.markers[path]:
                    raise ValueError("Reserved directory changed before launch")
                args.extend(["--ro-bind", str(self.empty), destination + "/" + name])
        return args

    def package(self, submit, target, output, case):
        """Expose only owned submission files after all role clients have exited."""
        if target != self.destinations["/workspace/port"]:
            raise ValueError("Wrong submission root")
        for name in NAMES:
            path = target / name
            if identity(path) != self.markers[path]:
                raise ValueError("Cannot remove an unrecognized reserved directory")
        for name in NAMES:
            path = target / name
            if identity(path) != self.markers[path]:
                raise ValueError("Reserved directory replaced before packaging")
            path.rmdir()
        try:
            return submit(target, output, case)
        finally:
            self.reserve(target)


def resources():
    # Changes in the host allocation invalidate the frozen comparison.
    limits = {}
    for file in ("cpu.max", "memory.max", "pids.max"):
        path = Path("/sys/fs/cgroup") / file
        if path.exists():
            limits[file] = path.read_text().strip()
    return dict(machine=os.uname().machine, affinity=sorted(os.sched_getaffinity(0)),
                memory=os.sysconf("SC_PHYS_PAGES") * os.sysconf("SC_PAGE_SIZE"), limits=limits)


class Host:
    def __init__(self, atc):
        self.atc = absolute(atc)
        if not self.atc.is_file() or not os.access(self.atc, os.X_OK):
            raise ValueError("Need the real ATC executable")
        self.clients = client_tools()
        self.auth = Path(os.environ.get("CODEX_HOME", Path.home() / ".codex")) / "auth.json"
        self.targets = {app: target(judge_dir(), app) for app in CASES}
        for app, box in self.targets.items():
            absolute(box.image)
            if (not set(box.env) <= {"PATH", "GOROOT", "GOMAXPROCS", "CARGO_BUILD_JOBS", "ERL_FLAGS"}
                    or "PATH" not in box.env):
                raise ValueError(f"Unexpected {app} environment from judge policy")

    def pins(self):
        return dict(clients={name: sha256(path) for name, path in self.clients.items()},
                    developer_tools={name: sha256(path) for name, path in developer_tools().items()},
                    trust_roots=sha256(Path("/etc/ssl/certs/ca-certificates.crt")),
                    atc_sha256=sha256(self.atc), resources=resources(),
                    target_sha256={app: tree_hash(box.image) for app, box in self.targets.items()},
                    target_env={app: box.env for app, box in self.targets.items()})

    def probe(self, app):
        with tempfile.TemporaryDirectory(prefix="team-probe-") as temp:
            root = Path(temp)
            source = root / "input"
            source.mkdir()
            (source / "reference").mkdir()
            (source / "port").mkdir()
            (source / ".gitignore").write_text("/reference/\n")
            (source / "TASK.md").write_text("offline probe\n")
            (source / "atc.toml").write_text(profile(app))
            trial = Trial(self, root, "control", "", "", time.monotonic() + 120, app)
            versions = {}
            for cmd in [["git", "--version"], *VERSIONS[app]]:
                versions[cmd[0]] = trial.exec(cmd).strip()
                if not versions[cmd[0]]:
                    raise ValueError(f"Missing version for {cmd[0]}")
            versions["codex"] = trial.client(["--version"]).strip()
            options = trial.client(["exec", "--help"])
            resume = trial.client(["exec", "resume", "--help"])
            for name in ("--model", "--effort", "--json", "--web-search", "--ignore-rules",
                         "--no-subagents", "--no-read-memories", "--cd", "--disable"):
                if name not in options or name in ("--model", "--effort") and name not in resume:
                    raise ValueError(f"Installed CLI lacks {name}")
            catalog = json.loads(trial.client(["debug", "models", "--bundled"]))
            if not any(m["slug"] == TEAM["model"] and
                       {e["effort"] for e in m["supported_reasoning_levels"]} >= set(EFFORT.values())
                       for m in catalog["models"]):
                raise ValueError("Required model and efforts absent from bundled CLI catalog")
            trial.bootstrap()
            trial.probe_access()
            trial.arm = "atc"
            trial.probe_access()
            trial.client(["login", "status"], auth=True)
            return versions

    def preflight(self, plan, spent, grading, inputs):
        pins = self.pins()
        if not grading or pins["target_sha256"] != grading["target_sha256"]:
            raise ValueError("Team images do not match the independent target images")
        versions = {app: self.probe(app) for app in CASES}
        agents = {v["codex"] for v in versions.values()}
        if len(agents) != 1:
            raise ValueError("Codex versions differ across workloads")
        pins["versions"] = dict(codex=agents.pop(), workloads=versions)
        return pins


def client_tools():
    selected = shutil.which("codex")
    if not selected:
        raise ValueError("Install the Codex CLI on this host")
    binary = Path(selected).resolve(strict=True)
    files = {"codex": binary, "bwrap": bwrap()}
    for name in ("codex-code-mode-host", "codex-exec-server"):
        path = binary.parent / name
        if path.is_file():
            files[name] = path
    return files


class Trial:
    def __init__(self, host, root, arm, trial, version, deadline, app, job=None):
        self.host, self.root, self.arm = host, root, arm
        self.app = app
        self.trial, self.version, self.deadline = trial, version, deadline
        for name in ("work", "state", "home", *EFFORT):
            (root / name).mkdir(mode=0o700)
        self.reserved = ReservedPaths(root)
        if job is not None:
            self.meter = Meter(root, job / "telemetry", trial, arm)

    def sandbox(self, role, *, client=False, auth=False, online=False):
        args = [str(bwrap()), "--unshare-all", "--unshare-user", "--new-session",
                "--die-with-parent", "--clearenv", "--hostname", "team"]
        if online:
            if not auth or not client:
                raise ValueError("Only the authenticated Codex harness may use the host network")
            args.append("--share-net")
        box = self.host.targets[self.app]
        utilities = developer_tools()
        for src in sorted(box.image.iterdir()):
            if src.name in {"dev", "proc", "tmp", "workspace", "work", "state", "session",
                            "home", "controller", "managed", "developer"}:
                raise ValueError(f"Reserved team image path {src.name}")
            if src.name in ("etc", "lib64") and not src.is_symlink():
                # Adding a single library or the resolver file must not
                # expose the rest of the host's /lib64 or /etc.
                for entry in sorted(src.iterdir()):
                    dest = f"/{src.name}/{entry.name}"
                    utilities.pop(dest, None)
                    if entry.is_symlink():
                        args.extend(["--symlink", os.readlink(entry), dest])
                    else:
                        args.extend(["--ro-bind", str(entry), dest])
            elif src.is_symlink():
                args.extend(["--symlink", os.readlink(src), "/" + src.name])
            else:
                args.extend(["--ro-bind", str(src), "/" + src.name])
        for destination, path in utilities.items():
            args.extend(["--ro-bind", str(path), destination])
        args.extend(["--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp"])
        source = self.root / "input"
        if (source / ".git").exists():
            args.extend(["--ro-bind", str(source), "/workspace",
                         "--bind", str(source / "port"), "/workspace/port"])
        else:
            args.extend(["--bind", str(source), "/workspace"])
        for src, dest in ((self.root / "work", "/work"), (self.root / "home", "/home")):
            args.extend(["--bind", str(src), dest])
        if not (source / ".git").exists():
            for name in ("reference", "TASK.md", "atc.toml", ".gitignore"):
                args.extend(["--ro-bind", str(source / name), "/workspace/" + name])
        env = dict(HOME="/home", USER="trial", LANG="C.UTF-8",
                   LC_ALL="C.UTF-8", TZ="UTC",
                   GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL="/dev/null",
                   GIT_TERMINAL_PROMPT="0", GIT_AUTHOR_NAME="Trial",
                   GIT_AUTHOR_EMAIL="trial@example.invalid", GIT_COMMITTER_NAME="Trial",
                   GIT_COMMITTER_EMAIL="trial@example.invalid")
        env.update(box.env | OFFLINE[self.app])
        env["PATH"] = "/developer/bin:" + env["PATH"]
        if self.app == "commitlint":
            # The command sandbox prohibits Mix's normal TCP locking.
            # Give each worker a distinct build directory. The status
            # audit checks results made in the lead's environment.
            worker = role if role in EFFORT else "lead"
            env["ERL_FLAGS"] += " -env MIX_OS_CONCURRENCY_LOCK 0 -env MIX_BUILD_ROOT _build/" + worker
        if self.arm == "atc":
            env["ATC_STATE_DIR"] = "/state"
            env["PATH"] = "/managed:" + env["PATH"]
            args.extend(["--bind", str(self.root / "state"), "/state",
                         "--ro-bind", str(self.host.atc), "/managed/atc"])
        # Outer helpers also need genuine read-only mounts. A physical
        # empty .git directory alone is intentionally rejected by ATC.
        args.extend(self.reserved.mounts(self.arm))
        if client:
            session = self.root / role
            config = session / "config.toml"
            config.write_text(permissions(self.arm == "atc"))
            args.extend(["--bind", str(session), "/session",
                         "--ro-bind", str(config), "/session/config.toml"])
            for name, path in self.host.clients.items():
                args.extend(["--ro-bind", str(path), "/controller/bin/" + name])
            env.update(CODEX_HOME="/session", PATH="/controller/bin:" + env["PATH"],
                       SHELL="/bin/bash", SSL_CERT_FILE="/controller/ca.pem")
            args.extend(["--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
                         "--ro-bind", "/etc/ssl/certs/ca-certificates.crt", "/controller/ca.pem"])
            if auth:
                # Only Codex reads the operator's existing sign-in. Do not
                # load, export, duplicate or persist credentials in the study.
                args.extend(["--ro-bind", str(self.host.auth), "/session/auth.json"])
        for key, value in env.items():
            args.extend(["--setenv", key, value])
        return args + ["--chdir", "/workspace"]

    def _remaining(self):
        # Only preflight and disconnected fixture probes supply a deadline.
        if self.deadline is None:
            return None
        remaining = self.deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError("Offline probe deadline expired")
        return remaining

    def _lines(self, source, spool):
        """Yield complete UTF-8 JSONL records while preserving the original bytes."""
        pending = bytearray()
        with selectors.DefaultSelector() as ready:
            ready.register(source, selectors.EVENT_READ)
            while True:
                if not ready.select(self._remaining()):
                    raise TimeoutError("Offline probe deadline expired")
                block = os.read(source.fileno(), 65536)
                if not block:
                    break
                if spool.write(block) != len(block):
                    raise OSError("Short write to the trial event stream")
                begin = 0
                while begin < len(block):
                    newline = block.find(b"\n", begin)
                    end = len(block) if newline == -1 else newline + 1
                    if len(pending) + end - begin > EVENT_BYTES:
                        raise ValueError("Oversized individual Codex event")
                    pending.extend(block[begin:end])
                    begin = end
                    if newline != -1:
                        yield pending.decode("utf-8")
                        pending.clear()
        if pending:
            raise ValueError("Truncated Codex JSONL event")

    def _execute(self, argv, *, role, client, auth, online, prompt, index):
        if role not in EFFORT and role != "audit":
            raise ValueError("Unexpected client role")
        if index is not None:
            check_role(index, role)
            with self.meter.lock:
                if self.meter.fault:
                    raise self.meter.fault
        if auth or online:
            expected = ["/controller/bin/codex", "--no-daemon"]
            if online:
                if self.deadline is not None or index is None:
                    raise ValueError("A live turn needs an unbounded, metered session")
                thread = self.meter.sessions.get(role)
                state = "/state" if self.arm == "atc" else None
                expected.extend(command(role, "/workspace", thread, state)[1:])
            else:
                expected.extend(["login", "status"])
            if not (client and auth) or argv != expected:
                raise ValueError("Sign-in is restricted to the selected Codex command")
        args = self.sandbox(role, client=client, auth=auth, online=online)
        with contextlib.ExitStack() as stack:
            def private_file(suffix):
                if index is None:
                    return stack.enter_context(tempfile.TemporaryFile())
                path = self.meter.output / f"{index}.{suffix}"
                fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
                return stack.enter_context(os.fdopen(fd, "wb", buffering=0))

            stdout, stderr = private_file("events"), private_file("stderr")
            status = stack.enter_context(tempfile.TemporaryFile())
            stdin = stack.enter_context(tempfile.TemporaryFile())
            stdin.write(prompt.encode("utf-8"))
            stdin.seek(0)
            args.extend(["--json-status-fd", str(status.fileno())])
            self._remaining()
            child = stack.enter_context(subprocess.Popen(
                [*args, "--", *argv], env={}, pass_fds=(status.fileno(),),
                start_new_session=True, stdin=stdin, stderr=stderr,
                stdout=stdout if index is None else subprocess.PIPE))

            def cancel():
                if child.poll() is None:
                    with contextlib.suppress(ProcessLookupError):
                        os.killpg(child.pid, signal.SIGKILL)
                    child.wait()

            stack.callback(cancel)
            if index is not None:
                stack.enter_context(self.meter.watch(index, role, child))
            try:
                if index is not None:
                    yield from self._lines(child.stdout, stdout)
                code = child.wait(timeout=self._remaining())
            except subprocess.TimeoutExpired as exc:
                raise TimeoutError("Offline probe deadline expired") from exc
            finally:
                # A closed iterator (for example on an invalid model event)
                # must not leave an unobserved role running.
                cancel()
                if index is not None:
                    os.fsync(stdout.fileno())
                    os.fsync(stderr.fileno())
            status.seek(0)
            records = [json.loads(line) for line in status]
            if (len(records) != 2 or "child-pid" not in records[0]
                    or records[1].get("exit-code") != code or code):
                raise RuntimeError(f"Isolated {role} command {Path(argv[0]).name} exited {code}")
            if index is None:
                stdout.seek(0)
                yield stdout.read().decode("utf-8")

    def exec(self, argv, *, role="lead", client=False, auth=False, online=False, prompt="", index=None):
        """Return text for short host commands and disconnected fixture probes."""
        if online:
            raise ValueError("Use the streaming turn API for online inference")
        return "".join(self._execute(argv, role=role, client=client, auth=auth,
                                     online=False, prompt=prompt, index=index))

    def events(self, argv, *, index, role="lead", client=False, auth=False, online=False, prompt=""):
        """Return a closeable iterator. Consumption runs the metered process."""
        if type(index) is not int or index < 0:
            raise ValueError("Expected a nonnegative turn index")
        check_role(index, role)
        return self._execute(argv, role=role, client=client, auth=auth, online=online,
                             prompt=prompt, index=index)

    def client(self, args, **kwargs):
        return self.exec(["/controller/bin/codex", "--no-daemon", *args], client=True, **kwargs)

    def probe_access(self):
        (self.root / "lead/probe").write_text("private")
        checks = """
            if cat /session/probe >/dev/null 2>&1; then exit 10; fi
            test -r TASK.md
            test -w port
            test -w /work
            test "$(printf 'a 1\nb 2\n' | grep '^b' | awk '{print $2}')" = 2
            if command -v rg || command -v jq; then exit 13; fi
            if touch reference/blocked; then exit 11; fi
            python3 -c 'import socket
try: s=socket.socket()
except PermissionError: pass
else:
    # A private loopback-only namespace is also offline.
    assert {name for _, name in socket.if_nameindex()} <= {"lo"}'
        """
        if self.arm == "atc":
            checks += "atc init --trust\natc doctor --json\n"
        else:
            checks += """
                if command -v atc; then exit 12; fi
                git status --porcelain
                git update-index --refresh
            """
        self.client(["sandbox", "-P", "trial", "--", "sh", "-ec", checks])

    def bootstrap(self):
        # Separate Git storage keeps normal control commits possible under
        # workspace-write. The team never receives the controller directory.
        self.exec(["sh", "-ec", """
            for d in "$@"; do cp -R /opt/offline/$d /work/$d; done
            git init -q --template= --separate-git-dir=/work/history -b main
            git add -f TASK.md atc.toml .gitignore
            GIT_AUTHOR_DATE='@1700000000 +0000' GIT_COMMITTER_DATE='@1700000000 +0000' \
                git commit -qm 'Benchmark input'
        """, "bootstrap", *CACHES[self.app]])

    def turn(self, index, role, cmd, prompt):
        if cmd[:2] != ["codex", "exec"]:
            raise ValueError("Expected the installed Codex harness")
        return self.events(["/controller/bin/codex", "--no-daemon", *cmd[1:]],
                           role=role, client=True, auth=True, online=True,
                           prompt=prompt, index=index)

    def package(self, submit, target, output, case):
        return self.reserved.package(submit, target, output, case)

    def coordination(self):
        # This snapshot is collected after stopping the measured team clock.
        if self.arm == "control":
            return {}
        try:
            # Use the same PATH, toolchain and lead Mix build root as the
            # submitted checks. The audit role has no sign-in or network.
            (self.root / "audit").mkdir(mode=0o700, exist_ok=True)
            status = json.loads(self.client(
                ["sandbox", "-P", "trial", "--", "atc", "status", "--json"], role="audit"))
            return dict(
                generation=status["generation"], integration=status["integration"],
                checkpoints=sum(t["number"] for t in status["tasks"]),
                tasks_checked=sum(any(e["valid"] and e["current"] and not e["newer_draft"]
                                      for e in t["evidence"]) for t in status["tasks"]),
                clean=status["trusted"] and not any(status[k] for k in
                    ("changes", "drafts", "pending", "drift", "claims")),
                workspace_checked=any(e["commit"] == status["integration"] and e["valid"]
                                      and e["current"] and not e["newer_draft"]
                                      for e in status["workspace"]),
            )
        except (RuntimeError, ValueError, OSError, KeyError, TypeError, Reject):
            return dict(unavailable=True)
