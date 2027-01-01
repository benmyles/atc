#!/usr/bin/env python3
"""Compare two local ATC builds on a minimal pinned check in alternating order."""

import argparse
import json
import os
from pathlib import Path
import tempfile

from bench import (
    Journal, alternate, commit, distribution, environment, git_identity, isolated,
    receipt_return_ms, require, snapshot,
)
from measure import measure


def compare(rows, pairs):
    grouped = {arm: [] for arm in ("before", "after")}
    require(len(rows) == pairs * 2 and pairs > 0, "Missing observations")
    for i, row in enumerate(rows):
        arm = ("before", "after", "after", "before")[i % 4]
        require(row["arm"] == arm and row["pair"] == i // 2, "Unbalanced wait comparison")
        grouped[arm].append(row)
    report = {}
    for field in ("ms", "return_ms", "cpu_ms"):
        series = {arm: [row[field] for row in samples] for arm, samples in grouped.items()}
        savings = [a - b for a, b in zip(*series.values(), strict=True)]
        report[field] = dict(before=distribution(series["before"]), after=distribution(series["after"]),
                             saved=distribution(savings), lower=sum(d > 0 for d in savings))
    return report


def stream(arm, binary, base, builds, journal, pairs):
    base.mkdir()
    root = base / "work"
    root.mkdir()
    env = environment(base, "/usr/bin:/bin")
    env["ATC_STATE_DIR"] = str(base / "state")
    (root / "atc.toml").write_text('[checks.all]\ncommand = ["true"]\n')
    tree = commit(root, env)
    git = git_identity(root)
    exe = base / "atc"
    builds[arm] = dict(sha256=snapshot(binary, exe), tree=tree)
    stats, _, _ = measure([str(exe), "init", "--trust"], root, env)
    require(stats["exit"] == 0, f"Cannot initialize {arm}")
    seen = set()
    for i in range(-1, pairs):
        # Warm the slot once per build and keep each measured check independent.
        stats, data, _ = measure(
            [str(exe), "check", "all", "--workspace", "--wait", "--json"], root, env)
        require(stats["exit"] == 0, f"Check failed for {arm} at pair {i}")
        request, = json.loads(data)["requests"]
        receipt = request["receipt"]
        require(request["status"] == "passed" and request["applicable"] and receipt["result"]["valid"]
                and receipt["input"]["tree"] == tree and receipt["job"] not in seen,
                "Missing evidence, reused execution or different tree")
        seen.add(receipt["job"])
        if i >= 0:
            journal.add(dict(arm=arm, pair=i, job=receipt["job"], finished=receipt["finished"],
                             return_ms=receipt_return_ms(stats, receipt), **stats))
        yield i
    require(git == git_identity(root), "Live Git state changed")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", required=True, type=Path)
    parser.add_argument("--after", required=True, type=Path)
    parser.add_argument("--pairs", default=40, type=int)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    if args.pairs < 1:
        parser.error("Choose a positive pair count")
    os.umask(0o077)
    out = isolated(args.out)
    out.mkdir(mode=0o700, parents=True, exist_ok=False)
    journal = Journal(out)
    builds = {}
    with tempfile.TemporaryDirectory(dir=out) as work:
        arms = (("before", args.before), ("after", args.after))
        # The uncounted warmup is first, so start it in reverse order.
        alternate([stream(name, path, Path(work) / name, builds, journal, args.pairs)
                   for name, path in arms], reverse=True)
    require(builds["before"]["tree"] == builds["after"]["tree"], "Different inputs")
    report = dict(builds=builds, pairs=args.pairs, timings=compare(journal.rows, args.pairs))
    with (out / "report.json").open("x") as file:
        json.dump(report, file, indent=2, allow_nan=False)
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
