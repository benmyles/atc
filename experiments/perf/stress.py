"""Concurrent worker, dependency and interruption scenarios on disposable files."""

from concurrent.futures import ThreadPoolExecutor
import json
import subprocess
import sys
import threading
import time


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def refresh(project):
    """Alternate two *real* npm installations, including a profile switch."""
    project.start("Assets", "currency")
    manifest = project.live / "package.json"
    lockfile = project.live / "package-lock.json"
    for version, profile in ((2, "all"), (1, "assets")):
        same = project.check("assets.same", profile=profile)
        require(same["requests"][0]["receipt"]["result"].get("reused") == ["assets"],
                "unchanged installation was not reused across profiles")
        project.cli("assets.claim", "claim", manifest.name, lockfile.name, worker="Assets")
        spec = json.loads(manifest.read_text())
        lock = json.loads(lockfile.read_text())
        location = f"file:assets/money-v{version}"
        spec["dependencies"]["money"] = location
        lock["packages"][""]["dependencies"]["money"] = location
        lock["packages"]["node_modules/money"].update(
            version=f"{version}.0.0", resolved=location)
        manifest.write_text(json.dumps(spec, indent=2) + "\n")
        lockfile.write_text(json.dumps(lock, indent=2) + "\n")
        project.checkpoint("Assets", "assets.checkpoint")
        changed = project.check("assets.changed", profile=profile)
        require(changed["requests"][0]["receipt"]["result"].get("prepared") == ["assets"],
                "the changed asset installation was not refreshed")
    # The JS tests also verify the installed code rather than only the marker.
    project.check("assets.return")
    project.cli("assets.done", "done", worker="Assets")


WORKERS = ("W1", "W2", "W3", "W4")


def rule(index):
    return f"warehouse/reserve{index}.go"


def reserve(index, count):
    return f"package warehouse\n\nconst Reserve{index} = {count}\n"


def expand(root, count):
    # A large tracked data set, not thousands of packages. Five separate
    # changed source files should not force repeated full output rebuilds.
    for i in range(5):
        (root / rule(i)).write_text(reserve(i, i))
    for i in range(count):
        file = root / f"orders/{i // 128:04d}/{i:06d}.json"
        file.parent.mkdir(exist_ok=True, parents=True)
        file.write_text(json.dumps([dict(sku=f"item-{i}", quantity=i % 9 + 1,
                                         **{"from": "east", "to": "west"})]) + "\n")


def conflicts(p):
    p.cli("holder", "claim", rule(0), worker="W1")

    def attempt(index):
        response = p.cli("conflict", "claim", rule(index), rule(0),
                         worker=WORKERS[index], fail=True)
        require(response["error"]["kind"] == "conflict", "unexpected group-claim rejection")

    with ThreadPoolExecutor(3) as pool:
        list(pool.map(attempt, range(1, 4)))
    # Rejecting each group must not have reserved even one disjoint member.
    p.cli("remaining", "claim", *(rule(i) for i in range(1, 4)), worker="W1")
    p.cli("holder.release", "release", worker="W1")


def hooks(p, tasks, iterations):
    """Drive the genuine hook CLI with fixture events, without starting Codex."""
    def client(index):
        owner = WORKERS[index]
        event = dict(cwd=str(p.live), session_id="perf-" + owner)
        p.hook("hook.bind", dict(event, hook_event_name="PreToolUse", tool_name="Bash",
                                 tool_input={"command": f"atc --as {owner} start {tasks[index]}"}))
        for n in range(iterations):
            edit = dict(event, tool_name="Edit", tool_use_id=f"write-{n}",
                        tool_input={"file_path": rule(index)})
            p.hook("hook.pre", dict(edit, hook_event_name="PreToolUse"))
            p.hook("hook.post", dict(edit, hook_event_name="PostToolUse"))
            released = p.cli("hook.release", "release", rule(index), worker=owner)
            require(released["released"] == [rule(index)], "hook failed to reserve the file")

    with ThreadPoolExecutor(len(WORKERS)) as pool:
        list(pool.map(client, range(len(WORKERS))))


def concurrent(p, iterations, label):
    barrier = threading.Barrier(len(WORKERS), timeout=30)

    def client(index):
        owner = WORKERS[index]
        try:
            for _ in range(iterations):
                barrier.wait()
                if not p.native:
                    response = p.cli(f"{label}.claim", "claim", rule(index), worker=owner)
                p.quick(f"{label}.quick", owner)
                if not p.native:
                    p.cli(f"{label}.release", "release", "--generation",
                          str(response["generation"]), worker=owner)
        except BaseException:
            barrier.abort()
            raise

    with ThreadPoolExecutor(len(WORKERS)) as pool:
        list(pool.map(client, range(len(WORKERS))))


def busy(p, iterations):
    gate = p.root / "gate"
    gate.mkdir()
    with ThreadPoolExecutor(3) as pool:
        background = pool.submit(p.check, "busy.runner", profile="busy",
                                 env=dict(p.env, PERF_GATE=str(gate)))
        try:
            deadline = time.monotonic() + 90
            while not (gate / "ready").exists():
                if background.done():
                    background.result()
                    raise RuntimeError("the competing Go check stopped early")
                if time.monotonic() >= deadline:
                    raise TimeoutError("competing Go check never became ready")
                time.sleep(0.02)
            # Same immutable revision and environment. With an occupied slot,
            # the two explicit requests should share a pending execution.
            if not p.native:
                one = pool.submit(p.check, "busy.queued")
                two = pool.submit(p.check, "busy.queued")
            concurrent(p, iterations, "busy")
            require(not background.done(), "lost background work during concurrent edits")
        finally:
            (gate / "stop").touch()
        background.result()
        if not p.native:
            a, b = [future.result()["requests"][0] for future in (one, two)]
            require(a["job"] == b["job"] and a["id"] != b["id"], "expected shared execution")
            p.results["queued_requests"] = [a["id"], b["id"]]
            p.results["shared_job"] = a["job"]
    p.results["busy_tests"] = int((gate / "count").read_text())


def restart(p, task, iterations):
    # Simulate a stopped editor after the write but before a release.
    # Only our disposable child is interrupted. The handler runs atc stop.
    durations = []
    for i in range(iterations):
        p.cli("restart.claim", "claim", rule(0), worker="W1")
        expected = reserve(0, i + 50)
        editor = subprocess.run(
            [sys.executable, "-I", "-c",
             "import os, pathlib, sys; pathlib.Path(sys.argv[1]).write_text(sys.argv[2]); os._exit(86)",
             rule(0), expected], cwd=p.live, env=p.live_env, timeout=10)
        require(editor.returncode == 86, "editor did not reach the interruption")
        start = time.monotonic_ns()
        p.cli("restart.stop", "stop", worker="W1")
        session = p.cli("restart.start", "start", task, worker="W1")
        draft, = session["drafts"]
        require(draft["needs_review"] and draft["path"] == rule(0), "lost the draft")
        read = p.cli("restart.read", "read", rule(0), worker="W1")
        require(read["content"] == expected, "recovered the wrong draft")
        p.cli("restart.review", "claim", "--review", rule(0), worker="W1")
        durations.append((time.monotonic_ns() - start) / 1e6)
        p.checkpoint("W1", "restart.checkpoint")
    p.results["restart_ms"] = durations


def dependency(p):
    lower = p.start("Library", "sum")
    upper = p.start("Client", "use-sum")
    changes = [
        ("Library", "warehouse/summary.go",
         """package warehouse

func (b Book) Total() int64 {
	var sum int64
	for _, n := range b {
		sum += n
	}
	return sum
}
"""),
        ("Client", "warehouse/summary_test.go",
         """package warehouse

import "testing"

func TestTotal(t *testing.T) {
	if (Book{{"item", "east"}: 2, {"item", "west"}: 1}).Total() != 3 {
		t.Fatal("wrong total")
	}
}
"""),
    ]
    for owner, file, data in changes:
        p.cli("dependency.claim", "claim", file, worker=owner)
        (p.live / file).write_text(data)
        p.checkpoint(owner, "dependency.checkpoint")
    p.check("dependency.combined")
    first = p.check("dependency.lower", "--task", lower)["requests"][0]
    before = p.check("dependency.failure", "--task", upper, fail=True)
    plan = p.cli("dependency.preview", "depends", upper, lower, "--preview")["plan"]
    p.cli("dependency.restack", "depends", upper, lower, "--apply", plan)
    after = p.check("dependency.stacked", "--task", upper)
    retained = p.cli("dependency.retained", "receipt", str(first["id"]))
    require(retained["applicable"] and retained["receipt"] == first["receipt"],
            "unmodified lower receipt lost applicability")
    ordered = p.cli("dependency.order", "check", "all", "--stack", upper, "--wait")
    require([r["task"] for r in ordered["requests"]] == [int(lower), int(upper)],
            "stack was checked in the wrong order")
    p.check("dependency.replay", "--checkpoint", f"{upper}.1", fail=True)
    p.results["branch_requests"] = [result["requests"][0]["id"] for result in (before, after)]


def pin_count(p):
    store, = p.state.glob("*/objects.git")
    refs = subprocess.check_output(
        ["git", "-C", store, "for-each-ref", "--format=%(objectname)", "refs/atc/pins/"],
        env=p.env, timeout=15)
    return len(refs.splitlines())


def coordinate(p, iterations):
    p.quick("prime.live")
    p.check("prime.check")
    p.space("primed")
    if not p.native:
        tasks = [p.start(owner, f"region-{owner}") for owner in WORKERS]
        p.results["pins"] = {"initial": pin_count(p)}
        conflicts(p)
        hooks(p, tasks, iterations)
    yield "primed"
    concurrent(p, iterations, "idle")
    yield "idle"
    busy(p, iterations)
    yield "busy"
    if p.native:
        return
    for index in range(5):
        owner = WORKERS[index % len(WORKERS)]
        p.cli("edit.claim", "claim", rule(index), worker=owner)
        (p.live / rule(index)).write_text(reserve(index, 10 + index))
        p.checkpoint(owner, "edit.checkpoint")
        p.check("edit.check")
    p.results["pins"]["edited"] = pin_count(p)
    p.space("edited")
    restart(p, tasks[0], iterations)
    p.results["pins"]["recovered"] = pin_count(p)
    p.space("recovered")
    dependency(p)
    p.results["pins"]["end"] = pin_count(p)
    p.space("end")
