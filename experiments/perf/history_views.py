#!/usr/bin/env python3
"""Compare queue reads on an isolated synthetic schema 3 history.

Only two checks run. The other rows model old history solely for measuring
read latency. No workspace, receipt or log is exported from this fixture.
"""

import argparse
from contextlib import closing
from copy import deepcopy
import json
import os
from pathlib import Path
import sqlite3
import tempfile

from bench import (
    Journal,
    commit,
    distribution,
    environment,
    git_identity,
    isolated,
    require,
    snapshot,
)
from measure import measure


def populate(path, size):
    """Expand two actual results inside a fresh, temporary fixture."""
    with closing(sqlite3.connect(path.as_uri() + "?mode=rw", uri=True)) as db, db:
        db.execute("PRAGMA foreign_keys=ON")
        require(
            db.execute("PRAGMA user_version").fetchone() == (3,),
            "Expected ATC schema 3",
        )
        jobs = db.execute("SELECT id,status FROM jobs ORDER BY id").fetchall()
        require(
            jobs == [(1, "finished"), (2, "finished")],
            "Expected just the two seed jobs",
        )
        requests = db.execute("SELECT id,job FROM requests ORDER BY id").fetchall()
        require(requests == [(1, 1), (2, 2)], "Seed requests must have separate jobs")
        db.execute("CREATE TEMP TABLE ids(id INTEGER PRIMARY KEY,seed INTEGER)")
        db.executemany(
            "INSERT INTO ids VALUES (?,?)", ((i, 1 + i % 2) for i in range(3, size + 1))
        )
        # No fake log file. Only the two actual executions own output.
        db.execute("""
            INSERT INTO jobs(id,key,input,status,submitted,started,finished,attempts,priority,log,result)
            SELECT i.id,j.key,j.input,j.status,j.submitted,j.started,j.finished,j.attempts,j.priority,'',
                   json_set(j.result,'$.job',i.id,'$.result.log','')
            FROM ids i JOIN jobs j ON j.id=i.seed
        """)
        db.execute("""
            INSERT INTO requests(id,job,worker,submitted,canceled,receipt)
            SELECT i.id,i.id,r.worker,r.submitted,NULL,
                   json_set(r.receipt,'$.job',i.id,'$.request',i.id,'$.result.log','')
            FROM ids i JOIN requests r ON r.id=i.seed
        """)
        count = db.execute(
            "SELECT count(*) FROM jobs j JOIN requests r ON j.id=r.job"
        ).fetchone()[0]
        require(count == size, "Incomplete queue fixture")


def comparable(reply, size):
    """Validate additions in the newer CLI and compare every shared field."""
    data = deepcopy(reply)
    require(data["ok"] and data["version"] == 1, "Unexpected CLI response")
    ids = [job["id"] for job in data["jobs"]]
    require(ids == list(range(size, size - 12, -1)), "Unexpected job order")
    # This fixture assigns one uncanceled request per job with matching IDs.
    # Test each new handle before comparing against older schema 3 clients.
    for job in data["jobs"]:
        if "receipt_request" in job:
            require(job.pop("receipt_request") == job["id"], "Wrong receipt request")
    evidence = list(data.get("workspace", []))
    for task in data.get("tasks", []):
        evidence.extend(task["evidence"])
    for item in evidence:
        if "request" in item:
            require(item.pop("request") == item["job"], "Wrong evidence request")
    if "more" in data:
        require(
            data.pop("more") and "--after 0" in data.pop("guidance"),
            "Missing next page",
        )
    if "active_jobs" in data:
        require(
            data.pop("active_jobs") == data.pop("active_jobs_hidden") == 0,
            "Active work in fixture",
        )
        require(
            data.pop("head_ref")
            == data["project"].pop("head_ref")
            == "refs/heads/main",
            "Branch drift",
        )
    return data


def run(root, env, binary, *args):
    stats, raw, _ = measure([str(binary), "--json", "--as", "W", *args], root, env)
    require(stats["exit"] == 0, f"Unexpected exit during {args[0]}")
    return stats, json.loads(raw)


def compare(binaries, work, rows, pairs, journal):
    root = work / "project"
    root.mkdir()
    env = environment(work, "/usr/bin:/bin")
    state = work / "private"
    env["ATC_STATE_DIR"] = str(state)
    (root / "atc.toml").write_text('[checks.all]\ncommand=["true"]\n')
    (root / "file").write_text("base\n")
    commit(root, env)
    original = git_identity(root)
    new = binaries["after"]
    _, init = run(root, env, new, "init", "--trust")
    database = (Path(init["state"]) / "state.sqlite").resolve(strict=True)
    require(
        database.parent.parent == state,
        "Refusing a database outside the temporary state root",
    )
    run(root, env, new, "task", "add", "read", "--owner", "W")
    run(root, env, new, "start", "1")
    run(root, env, new, "claim", "file")
    (root / "file").write_text("changed\n")
    run(root, env, new, "checkpoint", "file", "-m", "change")
    for target in (["--task", "1"], ["--workspace"]):
        _, out = run(root, env, new, "check", "all", *target, "--wait")
        (receipt,) = out["requests"]
        require(
            receipt["status"] == "passed" and receipt["applicable"],
            "Missing seed evidence",
        )
    populate(database, rows)
    summary = {}
    for command in (
        ["jobs", "--limit", "12"],
        ["status", "--mine"],
        ["next", "--mine"],
    ):
        samples = {arm: [] for arm in binaries}
        name = " ".join(command)
        for i in range(-1, pairs):
            first = None
            for arm in list(binaries) if i % 2 == 0 else reversed(binaries):
                stats, result = run(root, env, binaries[arm], *command)
                view = comparable(result, rows)
                if first is None:
                    first = view
                require(first == view, f"Responses differ for {name}, pair {i}")
                if i >= 0:
                    journal.add(dict(command=name, pair=i, arm=arm, **stats))
                    samples[arm].append(stats["ms"])
        summary[name] = {arm: distribution(times) for arm, times in samples.items()}
    require(
        git_identity(root) == original and (root / "file").read_bytes() == b"changed\n",
        "Live inputs changed",
    )
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", required=True, type=Path)
    parser.add_argument("--after", required=True, type=Path)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--rows", type=int, default=25000)
    parser.add_argument("--pairs", type=int, default=30)
    args = parser.parse_args()
    if args.rows < 13 or args.pairs < 1:
        parser.error("Choose at least 13 rows and one measured pair")
    os.umask(0o077)
    out = isolated(args.out)
    out.mkdir(parents=True, exist_ok=False)
    journal = Journal(out)
    with tempfile.TemporaryDirectory(dir=out) as scratch:
        work = Path(scratch)
        binaries = {arm: work / arm for arm in ("before", "after")}
        builds = {
            arm: snapshot(getattr(args, arm), path) for arm, path in binaries.items()
        }
        timings = compare(binaries, work, args.rows, args.pairs, journal)
    report = dict(
        builds=builds,
        real_checks=2,
        history_rows=args.rows,
        pairs=args.pairs,
        ms=timings,
    )
    with (out / "report.json").open("x") as f:
        json.dump(report, f, indent=2)
        f.write("\n")
    print(json.dumps(report))


if __name__ == "__main__":
    main()
