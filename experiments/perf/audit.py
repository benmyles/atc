"""Recompute a full four-toolchain interleaved profile from its journal.

This is a read-only check for the managed and direct comparison with the
large Go coordination fixture enabled. It never runs a measured binary.
"""

import argparse
from collections import Counter, defaultdict
import hashlib
import json
import math
from pathlib import Path
from statistics import median
import sys


def check(condition, message):
    if not condition:
        raise ValueError(message)


def distribution(values):
    ordered = sorted(values)
    check(ordered and all(type(v) in (float, int) and math.isfinite(v) for v in ordered),
          "Empty or invalid latency sample")
    return dict(n=len(ordered), median=round(median(ordered), 3), maximum=round(ordered[-1], 3),
                p95=round(ordered[(95 * len(ordered) + 99) // 100 - 1], 3))


def paired(rows, n):
    check(len(rows) == 2 * n, "Missing warm samples")
    deltas = []
    for index in range(0, len(rows), 2):
        a, b = rows[index:index+2]
        check({a["mode"], b["mode"]} == {"atc", "native"}, "Incomplete pair")
        if index:
            check(a["mode"] != rows[index-2]["mode"], "Unbalanced run order")
        values = {row["mode"]: row["ms"] for row in (a, b)}
        deltas.append(values["atc"] - values["native"])
    return distribution(deltas)


def edit_latencies(rows, n):
    reviews = []
    for i, row in enumerate(rows):
        if row["label"] != "edit.checkpoint":
            continue
        check(i >= 2 and [r["label"] for r in rows[i-2:i]] == ["edit.claim", "preview"],
              "Missing paired claim or preview")
        reviews.append((rows[i-2]["ms"], rows[i-1]["ms"], row["ms"]))
    check(len(reviews) == n, "Missing large edits")
    return {key: distribution(sum(edit[start:]) for edit in reviews)
            for key, start in (("claim_preview_apply", 0), ("preview_apply", 1), ("apply", 2))}


def audit(folder, binary):
    doc = json.loads((folder / "report.json").read_text())
    check(doc["order"] == "interleaved", "This comparison requires interleaved samples")
    with binary.open("rb") as stream:
        check(hashlib.file_digest(stream, "sha256").hexdigest() == doc["builds"]["atc"],
              "Different ATC binary")
    with (folder / "samples.jsonl").open() as stream:
        rows = [json.loads(line) for line in stream]
    expected = Counter({(4, "conflict"): 3, (1, "dependency.failure"): 1, (1, "dependency.replay"): 1})
    check(Counter((r["exit"], r["label"]) for r in rows if r["exit"]) == expected,
          "The negative controls or successful command counts changed")
    groups = defaultdict(list)
    for r in rows:
        groups[(r["project"], r["mode"], r["label"])].append(r)
    check({".".join(group) for group in groups} == set(doc["summary"]), "Unexpected sample groups")
    for group, data in groups.items():
        expected = doc["summary"][".".join(group)]
        for field in ("ms", "cpu_ms", "largest_rss_kib", "drain_ms"):
            check(distribution(r[field] for r in data) == expected[field],
                  f"Incorrect {field} distribution in {group}")
        if "receipt_return" in expected["phases_ms"] or any("receipt_finished_ms" in r for r in data):
            delays = []
            for row in data:
                delay = row["returned_at_ms"] - row["receipt_finished_ms"]
                check(0 <= delay <= row["ms"] + 1 and delay == row["timings"]["receipt_return"],
                      f"Invalid receipt delay in {group}")
                delays.append(delay)
            check(distribution(delays) == expected["phases_ms"]["receipt_return"],
                  f"Incorrect receipt return distribution in {group}")
    results = {}
    for name in ("go", "rust", "elixir", "typescript"):
        managed, direct = (doc["fixtures"][name + "." + m] for m in ("atc", "native"))
        check(all(managed[k] == direct[k] for k in ("base_tree", "edit_sha256")),
              "Different starting trees or edits")
        items = [r for r in rows if r["project"] == name]
        runs = [r for r in items if r["mode"] == "atc" and r["label"].startswith("verify.")]
        check(len(runs) == doc["samples"] + 3 and len({r["job"] for r in runs}) == len(runs)
              and len({(r["commit"], r["tree"]) for r in runs}) == 1, "Missing or reused verification")
        if name in ("elixir", "typescript"):
            check(sum(r["prepared"] for r in runs) == 2 and sum(r["reused"] for r in runs) == len(runs) - 2,
                  "Unexpected preparation reuse")
        if name == "rust":
            check(all(r["executed"] and not r["fallback"] for r in runs), "Missing Rust test execution")
        results[name] = {
            label: paired([r for r in items if r["label"] == label], doc["samples"])
            for label in ("quick.warm", "verify.warm")
        }
    work = [r for r in rows if r["mode"] == "coordination"]
    coordinator = doc["fixtures"]["go.coordination"]
    queued = [r for r in work if r["label"] == "busy.queued"]
    check(len(queued) == 2 and len({r["request"] for r in queued}) == 2
          and {r["job"] for r in queued} == {coordinator["shared_job"]}, "Lost coalesced requests")

    def commit(label):
        row, = [r for r in work if r["label"] == label]
        return row["commit"]

    check(commit("dependency.failure") == commit("dependency.replay") != commit("dependency.stacked"),
          "Historical failure was not replayed at its original revision")
    check(len(coordinator["restart_ms"]) == doc["iterations"], "Missing restarts")
    return dict(atc=doc["builds"]["atc"], commands=len(rows), groups=len(groups), paired_ms=results,
                checkpoint_ms=edit_latencies(work, doc["iterations"]),
                restart_ms=distribution(coordinator["restart_ms"]), pins=coordinator["pins"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--atc", type=Path, required=True)
    args = parser.parse_args()
    try:
        print(json.dumps(audit(args.folder, args.atc), indent=2, allow_nan=False))
    except (KeyError, TypeError, ValueError, OSError) as error:
        sys.exit(f"Cannot validate profile: {error}")
