#!/usr/bin/env python3
"""Offline ATC profiling. The separate fetch subcommand downloads TypeScript."""

import argparse
import base64
import collections
import datetime
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import statistics
import subprocess
import tempfile
import threading
import tomllib
from urllib.request import urlopen

from measure import measure

HERE = Path(__file__).resolve().parent
PROJECTS = HERE / "projects"
TSC = "typescript-5.9.3.tgz"
TOOLS = {
    "go": ["go"],
    "rust": ["cargo", "rustc", "jato"],
    "elixir": ["erl", "elixir", "mix", "node", "npm"],
    "typescript": ["node", "npm"],
}
EDITS = {
    "go": ("cmd/transfers/main.go", "}: 10}", "}: 12}"),
    "rust": ("order/src/main.rs", "line.split_once", "line.trim().split_once"),
    "elixir": ("lib/orders.ex", "[:usd, :cad]", "[:usd, :cad, :aud]"),
    "typescript": ("src/line.ts", "{ sku, cents, units };", "{ sku: sku.trim(), cents, units };"),
}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def isolated(path):
    path = path.resolve()
    for parent in (path, *path.parents):
        require(not (parent / ".git").exists(), f"choose a directory outside {parent}")
    return path


def verify_compiler(data):
    lock = json.loads((PROJECTS / "typescript/package-lock.json").read_bytes())
    integrity = lock["packages"]["node_modules/typescript"]["integrity"]
    digest = base64.b64encode(hashlib.sha512(data).digest()).decode()
    require(integrity == "sha512-" + digest, "wrong TypeScript archive digest")


def fetch(cache):
    cache = isolated(cache)
    cache.mkdir(mode=0o700, parents=True, exist_ok=True)
    dest = cache / TSC
    if dest.exists():
        verify_compiler(dest.read_bytes())
    else:
        with urlopen(f"https://registry.npmjs.org/typescript/-/{TSC}", timeout=60) as response:
            data = response.read(8 << 20)
        verify_compiler(data)
        with dest.open("xb") as file:
            file.write(data)
    print(f"Verified {dest}")


def toolchain(names):
    # Resolve shims once before replacing HOME. Never install missing tools.
    tools = sorted(set(tool for name in names for tool in TOOLS[name]) | {"git", "python3"})
    paths = []
    env = dict(os.environ, MISE_OFFLINE="true", MISE_AUTO_INSTALL="false",
               GOTOOLCHAIN="local", RUSTUP_AUTO_INSTALL="0", ERL_FLAGS="+S 2:2")

    def query(*argv):
        return subprocess.check_output(argv, env=env, text=True, timeout=20,
                                       stderr=subprocess.STDOUT).strip()

    if "go" in names:
        paths.append(str(Path(query("go", "env", "GOROOT")) / "bin"))
    if "rust" in names and shutil.which("rustup"):
        paths.append(str(Path(query("rustup", "which", "cargo")).parent))
    for name in tools:
        tool = shutil.which(name)
        require(tool, f"missing {name} for {names}")
        paths.append(str(Path(tool).parent.resolve()))
    env["PATH"] = os.pathsep.join(dict.fromkeys([*paths, "/usr/bin", "/bin"]))
    versions = {}
    for tool in tools:
        flag = {"go": "version", "erl": "-version"}.get(tool, "--version")
        versions[tool] = query(tool, flag)
    return env["PATH"], versions


def snapshot(path, dest):
    require(path.is_file() and os.access(path, os.X_OK), f"not executable: {path}")
    with path.open("rb") as source, dest.open("xb") as copy:
        shutil.copyfileobj(source, copy)
    dest.chmod(0o500)
    return hashlib.sha256(dest.read_bytes()).hexdigest()


def environment(root, path):
    home = root / "home"
    temp = home / "tmp"
    temp.mkdir(mode=0o700, parents=True)
    return dict(PATH=path, HOME=str(home), TMPDIR=str(temp), LANG="C.UTF-8", LC_ALL="C.UTF-8",
                TZ="UTC", GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                GIT_ALLOW_PROTOCOL="file", GIT_TERMINAL_PROMPT="0", GOPROXY="off",
                GOTOOLCHAIN="local", GOMAXPROCS="2", GOCACHE=str(root / "go-cache"),
                CARGO_BUILD_JOBS="2", JATO_CACHE_DIR=str(root / "jato-cache"),
                JATO_SUBVOLUME="0", JATO_LOG="debug", ERL_FLAGS="+S 2:2")


def checkout(project, dest, cache):
    shutil.copytree(PROJECTS / project, dest, ignore=shutil.ignore_patterns(
        "node_modules", "dist", "_build", "__pycache__", "target", ".git"))
    if project == "typescript":
        compiler = (cache / TSC).read_bytes()
        verify_compiler(compiler)
        (dest / TSC).write_bytes(compiler)
    (dest / ".gitignore").write_text("/node_modules/\n/dist/\n/_build/\n/target/\n")


def commit(root, env):
    git_env = dict(env, GIT_AUTHOR_DATE="2026-01-01T00:00:00Z",
                   GIT_COMMITTER_DATE="2026-01-01T00:00:00Z")
    for argv in (["init", "-q", "-b", "main"], ["add", "."],
                 ["-c", "user.name=Profile", "-c", "user.email=profile@example.invalid",
                  "commit", "-qm", "Fixture"]):
        subprocess.run(["git", *argv], cwd=root, env=git_env, check=True, timeout=60)
    return subprocess.check_output(["git", "rev-parse", "HEAD^{tree}"],
                                   cwd=root, env=git_env, text=True, timeout=10).strip()


def disk(root):
    # Logical regular-file bytes. Avoid counting hard links twice or chasing
    # symlink targets. Reflinks can share physical blocks on disk.
    total = 0
    links = set()
    for directory, _, files in root.walk():
        for name in files:
            file = directory / name
            info = file.lstat()
            if not stat.S_ISREG(info.st_mode):
                continue
            if info.st_nlink > 1:
                key = (info.st_dev, info.st_ino)
                if key in links:
                    continue
                links.add(key)
            total += info.st_size
    return total


def git_identity(root):
    return {str(path.relative_to(root)): hashlib.sha256(path.read_bytes()).hexdigest()
            for path in [root / ".git/HEAD", root / ".git/index", *(root / ".git/refs").rglob("*")]
            if path.is_file()}


def compiler_stats(log):
    return dict(
        compiler_hits=len(re.findall(rb"jato \[(?:pricing|order|cli)\] hit", log)),
        test_skips=log.count(b"(previously passed)"),
        fallback=b"plain Cargo" in log or b"file cloning" in log,
    )


def distribution(values):
    ordered = sorted(values)
    return dict(n=len(ordered), median=round(statistics.median(ordered), 3),
                p95=round(ordered[math.ceil(0.95 * len(ordered)) - 1], 3),
                maximum=round(ordered[-1], 3))


def receipt_return_ms(row, receipt):
    """From the runner's finish stamp through durable receipt, checks and CLI exit."""
    elapsed = row["returned_at_ms"] - receipt["finished"]
    # Go truncates finish timestamps to whole milliseconds. Never silently
    # factor clock jumps or a receipt from another run into this measurement.
    require(0 <= elapsed <= row["ms"] + 1, "Receipt finish outside the measured command")
    return elapsed


def summarize(rows):
    groups = collections.defaultdict(list)
    for row in rows:
        groups[f"{row['project']}.{row['mode']}.{row['label']}"].append(row)
    result = {}
    for label, group in sorted(groups.items()):
        entry = {key: distribution(row[key] for row in group)
                 for key in ("ms", "cpu_ms", "largest_rss_kib", "drain_ms")}
        for field, target in (("timings", "phases_ms"), ("pressure_pct", "pressure_pct")):
            phases = collections.defaultdict(list)
            for row in group:
                for key, value in row.get(field, {}).items():
                    phases[key].append(value)
            entry[target] = {k: distribution(v) for k, v in phases.items()}
        for key in ("runner_cpu_ms", "runner_peak_kib"):
            if any(key in row for row in group):
                entry[key] = distribution(row[key] for row in group if key in row)
        for key in ("prepared", "reused", "test_skips", "compiler_hits", "executed", "fallback"):
            if any(key in row for row in group):
                entry[key] = sum(row.get(key, 0) for row in group)
        result[label] = entry
    return result


class Journal:
    def __init__(self, out):
        self.out = out
        self.lock = threading.Lock()
        self.rows = []

    def add(self, row):
        with self.lock, (self.out / "samples.jsonl").open("a") as stream:
            self.rows.append(row)
            stream.write(json.dumps(row, sort_keys=True) + "\n")


class Project:
    def __init__(self, run, name, mode, large=False):
        self.name, self.mode = name, mode
        self.native = mode in {"native", "native-concurrent"}
        self.journal = run.journal
        self.atc = run.atc
        self.root = run.work / f"{name}-{mode}"
        self.root.mkdir()
        self.state = self.root / "state"
        self.state.mkdir(mode=0o700)
        self.live = self.root / "live"
        self.live_env = environment(self.root / "development", run.path)
        self.env = environment(self.root / "verification", run.path)
        if not self.native:
            self.live_env["ATC_STATE_DIR"] = self.env["ATC_STATE_DIR"] = str(self.state)
        checkout(name, self.live, run.cache)
        self.policy = tomllib.loads((self.live / "atc.toml").read_text())
        self.markers = set()
        self.results = dict(disk_bytes={})
        if large:
            from stress import expand
            expand(self.live, run.files)
        self.results["base_tree"] = commit(self.live, self.env)
        self.initial_git = git_identity(self.live)
        self.verification = self.live
        if large and self.native:
            self.verification = self.root / "private"
            shutil.copytree(self.live, self.verification, ignore=shutil.ignore_patterns(".git"))
            require(commit(self.verification, self.env) == self.results["base_tree"],
                    "direct contention fixture mismatch")
        self.results["policy"] = self.policy
        self.space("initial")
        if not self.native:
            self.cli("init", "init", "--trust")

    def unchanged(self):
        require(git_identity(self.live) == self.initial_git, "live Git state was altered")

    def space(self, label):
        self.results["disk_bytes"][label] = disk(self.root)

    def invoke(self, label, argv, *, live=False, fail=False, json_reply=False,
               env=None, details=None, data=None, cwd=None):
        metrics, output, errors = measure(argv, cwd or self.live,
                                          env or (self.live_env if live else self.env), data)
        recorded = ["atc" if arg == str(self.atc) else arg for arg in argv]
        row = dict(project=self.name, mode=self.mode, label=label, argv=recorded, **metrics)
        try:
            if (metrics["exit"] != 0) != fail:
                diagnostic = (errors or output).decode(errors="replace")[-1600:]
                raise RuntimeError(f"{recorded} exited {metrics['exit']}: {diagnostic}")
            reply = json.loads(output) if json_reply else None
            if json_reply:
                require(reply["version"] == 1 and reply["ok"] is not fail,
                        f"unexpected protocol response from {recorded}")
            if details is not None:
                details(row, reply, output + errors)
            return reply
        finally:
            self.journal.add(row)

    def cli(self, label, *args, worker=None, **options):
        prefix = ["--as", worker] if worker else []
        return self.invoke(label, [str(self.atc), *prefix, *args, "--json"],
                           json_reply=True, **options)

    def hook(self, label, event):
        def inspect(row, reply, log):
            answer = json.loads(log)
            require(answer.get("hookSpecificOutput", {}).get("permissionDecision") != "deny",
                    f"unexpected hook denial during {label}: {answer}")

        self.invoke(label, [str(self.atc), "hook", "codex"], details=inspect,
                    data=json.dumps(event).encode())

    def start(self, worker, label):
        task = self.cli("add", "task", "add", label, "--owner", worker)["id"]
        self.cli("start", "start", str(task), worker=worker)
        return str(task)

    def checkpoint(self, worker, label="checkpoint"):
        plan = self.cli("preview", "checkpoint", "--preview", worker=worker)["plan"]

        def details(row, reply, log):
            row.update({k: reply[k] for k in ("commit", "generation", "integration", "timings")})

        return self.cli(label, "checkpoint", "--apply", plan, "-m", "Revise order rules",
                        worker=worker, details=details)

    def prepare(self, live):
        for name in self.policy["checks"]["all"].get("prepare", []):
            self.invoke("live.prepare" if live else "verify.prepare",
                        self.policy["prepare"][name]["command"], live=live)

    def quick(self, label, worker="W1"):
        argv = self.policy["quick"]["command"] if self.native else [
            str(self.atc), "--as", worker, "quick"]

        def details(row, reply, log):
            if self.name == "rust":
                row.update(compiler_stats(log))
                require(not row["fallback"], "Jato fell back to Cargo; use clone-capable storage")

        self.invoke(label, argv, live=True, details=details)

    def check(self, label, *target, profile="all", fail=False, env=None):
        def details(row, reply, log):
            if reply is not None:
                request, = reply["requests"]
                receipt = request["receipt"]
                result = receipt["result"]
                require(not receipt.get("stale") and result["valid"]
                        and result["outcome"] == ("failed" if fail else "passed"),
                        f"unexpected evidence from {label}: {result}")
                require(receipt["input"]["recipe"]["profile"] == profile, "wrong check profile")
                row.update(job=request["job"], request=request["id"],
                           receipt_finished_ms=receipt["finished"],
                           timings={**result["timings_ms"], "queue": receipt["queue_ms"],
                                    "receipt_return": receipt_return_ms(row, receipt)},
                           commit=receipt["input"]["commit"], tree=receipt["input"]["tree"],
                           runner_cpu_ms=result["cpu_ms"], runner_peak_kib=result["peak_kb"],
                           prepared=len(result.get("prepared") or []),
                           reused=len(result.get("reused") or []))
                if self.name == "rust":
                    path = Path(result["log"]).resolve(strict=True)
                    require(path.is_relative_to(self.state), "unexpected Rust log location")
                    log = path.read_bytes()
            if self.name == "rust":
                row.update(compiler_stats(log))
                require(not row["fallback"], "Jato fell back to Cargo; use clone-capable storage")
                markers = re.findall(rb"order-tested-(\d+)", log)
                require(len(markers) == 1 and markers[0] not in self.markers,
                        "Rust integration test did not execute freshly")
                self.markers.add(markers[0])
                row["executed"] = 1

        if self.native:
            return self.invoke(label, self.policy["checks"][profile]["command"], details=details,
                               env=env, cwd=self.verification)
        return self.cli(label, "check", profile, *(target or ["--workspace"]), "--wait",
                        fail=fail, env=env, details=details)

    def tools(self, samples):
        file, old, new = EDITS[self.name]
        source = self.live / file
        if not self.native:
            task = self.start("W1", "orders")
            self.cli("claim", "claim", file, worker="W1")
        text = source.read_text()
        require(text.count(old) == 1, f"edit drift in {source}")
        source.write_text(text.replace(old, new))
        self.results["edit_sha256"] = hashlib.sha256(source.read_bytes()).hexdigest()
        if not self.native:
            self.checkpoint("W1")
        else:
            self.prepare(live=False)
        self.check("verify.cold")
        self.space("cold")
        yield "verify.cold"
        for _ in range(samples):
            self.check("verify.warm")
            yield "verify.warm"
        self.space("warm")

        if self.native:
            # The direct check has the same output layout. Use a separate
            # source copy for live compilation so target/ and _build/ start cold.
            self.live = self.root / "quick"
            checkout(self.name, self.live, self.root / "live")
            (self.live / file).write_bytes(source.read_bytes())
            commit(self.live, self.live_env)
        self.prepare(live=True)
        self.quick("quick.cold")
        yield "quick.cold"
        for _ in range(samples):
            self.quick("quick.warm")
            yield "quick.warm"
        if not self.native:
            self.cli("done", "done", worker="W1")
            self.check("verify.task", "--task", task)
            self.check("verify.final", "--workspace", "--final")
            if self.name == "elixir":
                from stress import refresh
                refresh(self)
            self.unchanged()
        self.space("end")


def alternate(streams, reverse=False):
    """Pair matching phases, reversing the first mover on each repetition."""
    streams = list(streams)
    if reverse:
        streams.reverse()
    while True:
        phases = [next(stream, None) for stream in streams]
        require(len(set(phases)) == 1, "unmatched direct and managed phases")
        if phases[0] is None:
            break
        streams.reverse()


def compare(args, name, index, large=False):
    modes = ["native-concurrent", "coordination"] if large else ["native", "atc"]
    if args.native_only:
        modes = modes[:1]
    groups = [[mode] for mode in modes] if args.order == "sequential" else [modes]
    results = {}
    for group in groups:
        print(f"Running {name} {', '.join(group)}", flush=True)
        fixtures = [Project(args, name, mode, large=large) for mode in group]
        if large:
            from stress import coordinate
            alternate(coordinate(p, args.iterations) for p in fixtures)
        else:
            alternate((p.tools(args.samples) for p in fixtures), reverse=index % 2)
        for p in fixtures:
            if large:
                p.unchanged()
            results[f"{name}.{p.mode}"] = p.results
    for field in ("base_tree", "edit_sha256"):
        require(len({row.get(field) for row in results.values()}) == 1,
                "mismatched native and managed sources")
    return results


def run(args):
    args.out = isolated(args.out)
    args.out.mkdir(mode=0o700, parents=True, exist_ok=False)
    if args.atc:
        args.atc = args.atc.resolve(strict=True)
    args.path, versions = toolchain(args.projects)
    args.journal = Journal(args.out)
    args.work = Path(tempfile.mkdtemp(dir=args.out, prefix="scratch-"))
    frozen = args.work / "bin"
    frozen.mkdir()
    builds = {}
    if args.atc:
        builds["atc"] = snapshot(args.atc, frozen / "atc")
        args.atc = frozen / "atc"
    if "rust" in args.projects:
        # Jato retains a hard link to its own executable per HOME. Keep
        # those links (and the associated inode changes) in scratch space.
        builds["jato"] = snapshot(Path(shutil.which("jato", path=args.path)), frozen / "jato")
    args.path = str(frozen) + os.pathsep + args.path
    metadata = dict(
        utc=datetime.datetime.now(datetime.UTC).isoformat(), kernel=platform.release(),
        arch=platform.machine(), cpus=len(os.sched_getaffinity(0)), versions=versions,
        cpu_model=next((line.split(":", 1)[1].strip()
                        for line in Path("/proc/cpuinfo").read_text().splitlines()
                        if line.startswith("model name")), "unreported"),
        source_sha256={name: hashlib.sha256((HERE / name).read_bytes()).hexdigest()
                       for name in ("bench.py", "measure.py", "stress.py")},
        samples=args.samples, files=args.files, iterations=args.iterations, order=args.order,
        builds=builds,
        fixtures={},
    )
    for index, name in enumerate(args.projects):
        metadata["fixtures"].update(compare(args, name, index))
    if "go" in args.projects and not args.skip_stress:
        metadata["fixtures"].update(compare(args, "go", 0, large=True))
    metadata["summary"] = summarize(args.journal.rows)
    with (args.out / "report.json").open("x") as report:
        json.dump(metadata, report, indent=2, sort_keys=True)
    # Each measurement reaped its entire process tree. Keep failed runs
    # intact for diagnosis. Never clear a caller-supplied working directory.
    shutil.rmtree(args.work)
    print(args.out / "report.json")


def positive(text):
    value = int(text)
    if value < 1:
        raise argparse.ArgumentTypeError("must be positive")
    return value


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    sub.add_parser("fetch").add_argument("cache", type=Path)
    launch = sub.add_parser("run")
    launch.add_argument("--out", required=True, type=Path)
    launch.add_argument("--projects", choices=TOOLS, nargs="+", default=list(TOOLS))
    launch.add_argument("--cache", type=Path, help="directory containing the TypeScript archive")
    launch.add_argument("--order", choices=["interleaved", "sequential"], default="interleaved")
    launch.add_argument("--samples", type=positive, default=5)
    launch.add_argument("--iterations", type=positive, default=5)
    launch.add_argument("--files", type=positive, default=4096)
    launch.add_argument("--skip-stress", action="store_true")
    binary = launch.add_mutually_exclusive_group(required=True)
    binary.add_argument("--atc", type=Path)
    binary.add_argument("--native-only", action="store_true")
    options = parser.parse_args()
    if options.action == "fetch":
        fetch(options.cache)
    else:
        if "typescript" in options.projects and options.cache is None:
            parser.error("supply --cache after fetching TypeScript")
        run(options)
