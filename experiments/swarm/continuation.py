#!/usr/bin/env python3
"""Continue slots 3 through 10 after an ATC build change at a pair boundary.

Use audit or score with the folder and --original. Legacy schedules are
read-only. For new v3 schedules, run requires a specific --ordinal and
can issue at most one team. Preflight issues none.
The original plan, judge and first two charges are immutable. Neither build
gets credit for the other's results. A mixed-build comparison has no overall
verdict, even if every application passes.
"""

import argparse
import json
import os
from pathlib import Path
import sqlite3
import sys
import time

import continuation_host
from fixtures import HERE
from judge.common import load, save, sha256, tree_hash
import study
import study_control as control
import study_ledger as ledger
from study_ledger import digest, private


SOURCE = Path(__file__).resolve()
HOST_SOURCE = Path(continuation_host.__file__).resolve()
FIRST = 2
REMAINING = ledger.MAX_RUNS - FIRST


def check(condition, message):
    if not condition:
        raise ValueError(message)


def first_pair(folder, launches, *, current=True):
    """Verify the original two receipts against their actual ten-slot plan."""
    private(folder, directory=True)
    plan = study.load_plan(folder, current=current)
    frozen = load(folder / "freeze.json")
    started = load(folder / "started.json")
    check(plan["runs"] == 10 and plan["seed"] == 71
          and frozen["spent"] == 0 and frozen["plan"] == digest(plan)
          and ((plan["format"] == 2 and plan["seconds"] == 7200
                and frozen["host"]["token_limit"] == 5_000_000)
               or (plan["format"] == 3 and "token_limit" not in frozen["host"]))
          and started["freeze"] == digest(frozen), "Unexpected original protocol")
    rows = list(control.rows(folder))
    check(len(rows) == FIRST and len(launches) >= FIRST, "Require two finalized original attempts")
    sessions = set()
    for i, row in enumerate(rows):
        charge = launches[i]
        identity = list(control.ordered(plan))[i]
        job = folder / "{case}-{pair}-{arm}".format(**identity)
        check(identity.items() <= row.items() and charge["n"] == row["ordinal"] == i + 1
              and charge["app"] == row["case"] == "ripgrep" and charge["pair"] == row["pair"] == 1
              and charge["arm"] == row["arm"] and charge["plan"] == digest(plan)
              and charge["trial"] == row["trial"] and charge["result"] == row["result"]
              and charge["row_digest"] == digest(row) and load(job / "result.json") == row
              and row["freeze"] == digest(frozen),
              "Original launch does not match the frozen first pair")
        check(row["result"] in ("ok", "failed", "timeout", "invalid"),
              "Unresolved original outcome")
        invalid = row["result"] == "invalid"
        if not invalid or "input_sha256" in row:
            check(row.get("input_sha256") == frozen["inputs"]["ripgrep"],
                  "Original input digest changed")
        for name in ("receipt", "usage"):
            if not invalid or name in row:
                check(load(job / (name + ".json")) == row.get(name),
                      "Original accounting evidence changed")
        receipt = row.get("receipt", {})
        if not invalid or receipt.get("raw_sha256"):
            check(tree_hash(job / "telemetry") == receipt.get("raw_sha256"),
                  "Original accounting evidence changed")
        if invalid:
            # A finalized, hash-matched forfeit counts even if no model
            # response arrived. Retain any known session identities for
            # collision checks. Never infer tokens or a grade on its behalf.
            known = {turn["thread"] for trace in (receipt, row.get("usage", {}))
                     for turn in trace.get("turns", []) if turn.get("thread")}
            check(sessions.isdisjoint(known), "Repeated original session")
            sessions.update(known)
        else:
            check(row.get("tokens") == control.metered(row, frozen["host"]),
                  "Original metering is incomplete")
            control.no_session_reuse(receipt, sessions)
        if row.get("submission_sha256"):
            check(tree_hash(job / "submission") == row["submission_sha256"],
                  "Original submission changed")
        grade = row.get("grade")
        if grade is not None:
            check(load(job / "grade.json") == grade
                  and grade["freeze_sha256"] == frozen["judge"]["freeze_sha256"]
                  and (invalid or study.accepted(grade) == (row["result"] == "ok")),
                  "Original grade changed")
        if row["result"] == "ok":
            check(grade and grade["submission_sha256"] == row["submission_sha256"],
                  "Original submission and grade are not bound")
    witness = dict(original_plan=digest(plan), original_freeze=digest(frozen),
                   original_start=digest(started), first_charges=digest(launches[:FIRST]),
                   first_results=digest(rows), original_atc=frozen["host"]["atc_sha256"])
    return plan, frozen, witness, rows, sessions


def derive(parent, binary, script, host_script):
    """Take the exact suffix. Generating schedule(8, 71) would repeat pair one."""
    original, old, witness, _, _ = parent
    check(control.is_hash(binary) and binary != witness["original_atc"]
          and control.is_hash(script) and control.is_hash(host_script),
          "A separately pinned, changed ATC build is required")
    plan = dict(original, runs=REMAINING, blocks=original["blocks"][1:],
                files={**original["files"], "continuation.py": script,
                       "continuation_host.py": host_script},
                continuation=dict(witness, replacement_atc=binary))
    check(list(control.ordered(plan)) == list(control.ordered(original))[FIRST:],
          "Continuation changed the original order")
    expected = dict(old, plan=digest(plan), spent=FIRST,
                    host=dict(old["host"], atc_sha256=binary))
    return plan, expected


def artifacts(folder, original, *, current=True):
    private(folder, directory=True)
    launches = ledger.budget()["attempts"]
    parent = first_pair(original, launches, current=current)
    plan, frozen = load(folder / "plan.json"), load(folder / "freeze.json")
    script = sha256(SOURCE) if current else plan["files"]["continuation.py"]
    host_script = sha256(HOST_SOURCE) if current else plan["files"]["continuation_host.py"]
    expected = derive(parent, frozen["host"]["atc_sha256"], script, host_script)
    check((plan, frozen) == expected, "Continuation schedule or frozen inputs changed")
    suffix = launches[FIRST:]
    if not current:
        # Later, separately frozen diagnostics don't belong to this archive.
        n = sum(row["plan"] == digest(plan) for row in suffix)
        suffix = suffix[:n]
    check(all(row["plan"] == digest(plan) for row in suffix),
          "A charge belongs to another study")
    return parent, plan, frozen


def binaries(parent, old, new):
    check(old.is_file() and sha256(old) == parent[2]["original_atc"],
          "Original ATC executable is missing or changed")
    check(new.is_file() and os.access(new, os.X_OK), "Supply an executable replacement build")
    return sha256(new)


@continuation_host.installed()
def preflight(folder, original, old, new, cache, judge):
    check(not folder.is_relative_to(original) and not original.is_relative_to(folder)
          and not folder.is_relative_to(HERE.parents[1]), "Use a separate private continuation folder")
    # The lock prevents a surviving original controller from starting slot 3.
    # Lack of a prior ledger is an error, never a reason to create an allowance.
    check(ledger.budget()["spent"] == FIRST, "Require exactly two charged attempts")
    with ledger.exclusive(REMAINING) as con:
        charges = ledger.attempts(con)
        check(len(charges) == FIRST, "Original controller continued past the first pair")
        parent = first_pair(original, charges)
        plan, frozen = derive(parent, binaries(parent, old, new), sha256(SOURCE), sha256(HOST_SOURCE))
        folder.mkdir(mode=0o700, parents=True, exist_ok=True)
        private(folder, directory=True)
        check(all(p.name in {"plan.json", "freeze.json"} and not p.is_symlink()
                  for p in folder.iterdir()), "Continuation already started or directory not empty")
        actual, _ = control.preflight(folder, plan, cache, judge, new)
        check(actual == frozen, "Changing any input besides the ATC build is forbidden")
        for name, value in (("plan.json", plan), ("freeze.json", frozen)):
            path = folder / name
            if path.exists():
                check(load(path) == value, "Prior continuation freeze changed")
            else:
                save(path, value)
    print("Verified original slots 1 and 2. Froze slots 3–10. No team launched.")
    print("Original ATC", parent[2]["original_atc"])
    print("Replacement ATC", frozen["host"]["atc_sha256"])
    print("Continuation freeze", digest(frozen))


@continuation_host.installed()
def run(folder, original, old, new, cache, judge, *, ordinal):
    parent, plan, frozen = artifacts(folder, original)
    check(binaries(parent, old, new) == frozen["host"]["atc_sha256"], "ATC build changed")
    budget = ledger.budget()
    prefix = budget["spent"] - FIRST
    started = folder / "started.json"
    check(not prefix or started.is_file(), "Missing continuation launch record")
    check(prefix < REMAINING or not budget["attempts"][-1]["result"], "No more launches authorized")
    recovering = bool(prefix and not budget["attempts"][-1]["result"])
    check(type(ordinal) is int and ordinal == budget["spent"] + (0 if recovering else 1),
          "Unexpected global ordinal. No teams launched.")
    with ledger.exclusive(REMAINING - prefix, recover_plan=digest(plan)) as con:
        check(len(ledger.attempts(con)) == FIRST + prefix, "Cumulative budget changed")
        sessions = parent[4]
        if started.exists():
            check(control.resume(con, folder, frozen, plan, sessions) == prefix,
                  "Continuation prefix changed")
        if recovering:
            print("Settled the interrupted charge. No team launched.")
            return ledger.attempts(con)[-1]["result"]
        actual, host = control.preflight(folder, plan, cache, judge, new, prefix=prefix)
        check(actual == frozen, "Controller, host, evaluator or inputs changed")
        if not started.exists():
            save(started, dict(freeze=digest(frozen), at_ns=time.time_ns()))
        with (folder / "results.jsonl").open("a") as results:
            os.fchmod(results.fileno(), 0o600)
            identity = list(control.ordered(plan))[prefix]
            check(len(ledger.attempts(con)) == FIRST + prefix,
                  "Refusing an out-of-order or duplicate launch")
            prior, current, sealed = artifacts(folder, original)
            check(current == plan and sealed == frozen
                  and binaries(prior, old, new) == frozen["host"]["atc_sha256"]
                  and sha256(judge) == frozen["judge"]["executable"]
                  and all(frozen["host"][k] == v for k, v in host.pins().items()),
                  "Frozen inputs changed before admission")
            return control.run_one(con, results, host, folder, plan, frozen, cache, judge,
                                   identity, sessions, study.accepted)


def report(folder, original, score):
    parent, plan, frozen = artifacts(folder, original, current=False)
    old_plan, old, _, prior_rows, sessions = parent
    first, rest = control.audit(original), control.audit(folder)
    output = dict(scope="mixed_build_audit", team_runs=FIRST + len(rest["attempts"]),
                  cumulative_runs=ledger.budget()["spent"],
                  overall_verdict="withheld_build_changed", all_meet_target=None,
                  original=first, continuation=rest,
                  original_atc_sha256=old["host"]["atc_sha256"],
                  replacement_atc_sha256=frozen["host"]["atc_sha256"])
    if not score:
        return output, 0
    if len(rest["results"]) != REMAINING or any(row["result"] == "invalid" for row in rest["results"]):
        return dict(output, scope="inconclusive"), 2
    rows = control.verified(folder, plan, study.accepted)
    for row in rows:
        control.no_session_reuse(row["receipt"], sessions)
    if any(row["result"] == "invalid" for row in prior_rows):
        # No first-pair ratio, no overall target and no invented missing
        # usage. Keep descriptive metrics for the fully audited suffix.
        rest.update(scope="descriptive_only", freeze_sha256=digest(frozen), workloads={})
        for block, i in zip(plan["blocks"], range(0, REMAINING, 2), strict=True):
            pair = sorted(rows[i:i+2], key=lambda r: study.ARMS.index(r["arm"]))
            metrics = study.evaluate([pair], plan.get("seconds"))
            metrics.pop("meets_target")
            rest["workloads"][block["case"]] = dict(metrics, pair=block["pair"],
                                                    first=block["order"][0])
        return dict(output, scope="inconclusive"), 2
    # Reuse the original scoring function for order, quality, charges and
    # ratios. Keep only its per-pair results, never the combined ripgrep ratio.
    scored = study.score(old_plan, prior_rows + rows)
    for key, blocks, seal in (("original", old_plan["blocks"][:1], old),
                              ("continuation", plan["blocks"], frozen)):
        side = output[key]
        side.update(freeze_sha256=digest(seal), workloads={}, scope="descriptive_only")
        for block in blocks:
            app = block["case"]
            pairs = scored["workloads"][app]["by_pair"]
            side["workloads"][app] = next(p for p in pairs if p["pair"] == block["pair"])
    return dict(output, scope="descriptive_by_build"), 1


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for name in ("preflight", "run", "audit", "score"):
        command = commands.add_parser(name)
        command.add_argument("folder", type=Path)
        command.add_argument("--original", type=Path, required=True)
        if name in ("preflight", "run"):
            for arg in ("original-atc", "atc", "cache"):
                command.add_argument("--" + arg, type=Path, required=True)
            command.add_argument("--judge", type=Path, default=HERE / "judge/grade.py")
            if name == "run":
                command.add_argument("--ordinal", type=int, required=True)
    args = parser.parse_args()
    folder, original = args.folder.resolve(), args.original.resolve()
    if args.action in ("preflight", "run"):
        operation = preflight if args.action == "preflight" else run
        opts = {"ordinal": args.ordinal} if args.action == "run" else {}
        result = operation(folder, original, args.original_atc.resolve(), args.atc.resolve(),
                           args.cache.resolve(), args.judge.resolve(), **opts)
        return 0 if result in (None, "ok") else 1
    output, status = report(folder, original, args.action == "score")
    print(json.dumps(output, indent=2, allow_nan=False))
    return status


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, ValueError, RuntimeError, KeyError, IndexError, TypeError, sqlite3.Error) as exc:
        print(f"Continuation stopped: {exc}", file=sys.stderr)
        sys.exit(2)
