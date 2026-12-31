#!/usr/bin/env python3
"""Paired ATC study. The Codex team and independent grader run separately."""

import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import random
import signal
import statistics
import subprocess
import tempfile
import time

from codex_team import TEAM, validate_usage
from fixtures import APPS, CASES, HERE, prepare, validate

ARMS = ("control", "atc")
MAX_RUNS = 10


def save(path, data):
    with path.open("x") as stream:
        json.dump(data, stream, indent=2, allow_nan=False)
        stream.write("\n")


def fingerprint():
    files = ["study.py", "fixtures.py", "apps.json", "codex_team.py"]
    return {name: hashlib.sha256((HERE / name).read_bytes()).hexdigest() for name in files}


def schedule(runs, seed):
    """Count team launches across the whole suite, including both arms."""
    if type(runs) is not int or runs not in (8, MAX_RUNS) or len(CASES) != 4:
        raise ValueError("Use 8 or 10 total team runs across the four applications")
    rng = random.Random(seed)
    cases = list(CASES)
    rng.shuffle(cases)
    orders = [ARMS, ARMS[::-1]] * 2
    rng.shuffle(orders)
    blocks = [dict(case=case, pair=1, order=list(arms), seed=rng.getrandbits(31))
              for case, arms in zip(cases, orders)]
    if runs == MAX_RUNS:
        repeat = rng.choice(blocks)
        blocks.append(dict(case=repeat["case"], pair=2, order=repeat["order"][::-1],
                           seed=rng.getrandbits(31)))
    return blocks


def new_study(folder, runs, seed, limit):
    if limit < 1:
        raise ValueError("Time budget must be positive")
    blocks = schedule(runs, seed)
    folder.mkdir(parents=True, exist_ok=False)
    save(folder / "plan.json", dict(runs=runs, seed=seed, seconds=limit,
                                    team=TEAM, files=fingerprint(), blocks=blocks))
    print(f"Planned {runs} team runs ({len(blocks)} matched pairs). No agents launched.")
    if runs == MAX_RUNS:
        print(f"Planned reverse-order repeat: {blocks[-1]['case']}")


def load_plan(folder):
    plan = json.loads((folder / "plan.json").read_text())
    if "runs" not in plan:
        raise ValueError("Old per-application plan. Create a new plan with a total run budget.")
    if (plan["blocks"] != schedule(plan["runs"], plan["seed"])
            or plan["files"] != fingerprint() or plan["team"] != TEAM):
        raise ValueError("Schedule or benchmark files changed since planning")
    return plan


def invoke(args, cwd, log, budget):
    with log.open("xb") as stream:
        child = subprocess.Popen(args, cwd=cwd, start_new_session=True,
                                 stdin=subprocess.DEVNULL, stdout=stream, stderr=stream)
        try:
            code = child.wait(timeout=budget)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            child.wait()
            return "timeout"
    if code not in (0, 1):
        raise RuntimeError(f"Adapter error {code}. See {log}")
    return "ok" if code == 0 else "failed"


def accepted(grade):
    # Counts are produced by the independent judge after excluding generated,
    # vendored, test-only and empty files. Structure also requires blind review.
    return (all(grade[k] is True for k in ("clean_build", "native_tests", "standalone",
                                            "cross_module_review", "scope_preserved"))
            and grade["implementation_files"] >= 8 and grade["subsystems"] >= 6
            and grade["integration_scenarios"] >= 3 and grade["groups_passed"] == 8
            and grade["held_out_passed"] == grade["held_out_total"] >= 100)


def run(folder, plan, cache, driver, judge):
    # A study is single-use. Never fill gaps by silently retrying a losing team.
    for name in CASES:
        validate(cache / f"{name}.tar.gz", APPS[name])
    if (not driver.is_file() or not judge.is_file() or driver.samefile(judge)
            or not os.access(driver, os.X_OK) or not os.access(judge, os.X_OK)):
        raise ValueError("Supply separate controller and evaluator executables")
    save(folder / "started.json", {str(p): hashlib.sha256(p.read_bytes()).hexdigest()
                                  for p in (driver, judge)})
    budget = plan["seconds"]
    version = None
    with (folder / "results.jsonl").open("x") as stream:
        for block in plan["blocks"]:
            case, pair = block["case"], block["pair"]
            for arm in block["order"]:
                job = folder / f"{case}-{pair}-{arm}"
                job.mkdir()
                with tempfile.TemporaryDirectory(prefix="atc-trial-") as temp:
                    root = Path(temp)
                    source, output = root / "input", root / "submission"
                    prepare(case, cache, source)
                    output.mkdir()
                    metrics = job / "usage.json"
                    command = [driver, arm, case, str(block["seed"]), source, output, metrics]
                    start = time.monotonic()
                    result = invoke(command, root, job / "driver.log", budget)
                    seconds = time.monotonic() - start
                    grade = None
                    if result == "ok":
                        grade_path = root / "grade.json"
                        result = invoke([judge, case, str(block["seed"]), output, grade_path],
                                        root, job / "judge.log", budget)
                        if result == "timeout":
                            result = "judge-timeout"
                        elif result == "ok":
                            grade = json.loads(grade_path.read_text())
                            if not accepted(grade):
                                result = "failed"
                    usage = json.loads(metrics.read_text()) if metrics.exists() else {}
                    if usage.get("case") != case or usage.get("seed") != str(block["seed"]):
                        raise ValueError("Missing or mismatched trial telemetry")
                    tokens = validate_usage(usage)
                    version = version or usage["codex_version"]
                    if usage["codex_version"] != version:
                        raise ValueError("Codex version changed during the study")
                    row = dict(case=case, pair=pair, arm=arm, result=result,
                               seconds=seconds, tokens=tokens, grade=grade, usage=usage)
                    stream.write(json.dumps(row, allow_nan=False) + "\n")
                    stream.flush()
                    print(case, pair, arm, result, flush=True)


def ratios(pairs, limit):
    # Each failure consumes the full time budget. Count all reported model usage.
    wins = [sum(row[i]["result"] == "ok" for row in pairs) for i in range(2)]
    if not all(wins):
        return None

    def cost(i, key):
        return sum(limit if key == "seconds" and row[i]["result"] != "ok"
                   else row[i][key] for row in pairs) / wins[i]
    return [cost(1, metric) / cost(0, metric) for metric in ("seconds", "tokens")]


def evaluate(pairs, limit):
    n = len(pairs)
    wins = [sum(row[i]["result"] == "ok" for row in pairs) for i in range(2)]
    summary = dict(pairs=n, accepted=dict(zip(ARMS, wins)), meets_target=False)
    for i, arm in enumerate(ARMS):
        elapsed = sorted(pair[i]["seconds"] for pair in pairs)
        charged = sum(limit if pair[i]["result"] != "ok" else pair[i]["seconds"] for pair in pairs)
        tokens = sum(pair[i]["tokens"] for pair in pairs)
        summary[arm] = dict(
            median_seconds=statistics.median(elapsed),
            charged_seconds_per_success=charged / wins[i] if wins[i] else None,
            tokens_per_success=tokens / wins[i] if wins[i] else None,
            timeouts=sum(pair[i]["result"] == "timeout" for pair in pairs),
            failures=sum(pair[i]["result"] == "failed" for pair in pairs),
        )
    if not all(wins):
        return summary
    wall, tokens = ratios(pairs, limit)
    # One or two pairs per application cannot support a confidence interval.
    summary.update(time_ratio=wall, token_ratio=tokens)
    summary["meets_target"] = wins[1] == wins[0] == n and wall <= 0.8 and tokens <= 0.85
    return summary


def score(plan, rows):
    expected = [(b["case"], b["pair"], a) for b in plan["blocks"] for a in b["order"]]
    if [(r["case"], r["pair"], r["arm"]) for r in rows] != expected:
        raise ValueError("Missing, duplicate or out-of-order runs. No verdict.")
    buckets = {case: [] for case in CASES}
    for row in rows:
        if row["result"] == "ok" and not accepted(row["grade"]):
            raise ValueError("Submission did not meet the independent quality gate")
        if row["result"] not in {"ok", "failed", "timeout"}:
            raise ValueError("Incomplete grading. No verdict.")
        if (type(row["tokens"]) is not int or row["tokens"] <= 0
                or type(row["seconds"]) not in (int, float)
                or not math.isfinite(row["seconds"]) or row["seconds"] <= 0):
            raise ValueError("Missing or invalid wall time or usage. No verdict.")
    for i in range(0, len(rows), 2):
        buckets[rows[i]["case"]].append(sorted(rows[i:i+2], key=lambda r: ARMS.index(r["arm"])))
    scores = {case: evaluate(data, plan["seconds"])
              for case, data in buckets.items()}
    return dict(scope="descriptive_only", team_runs=len(rows), workloads=scores,
                all_meet_target=all(s["meets_target"] for s in scores.values()))


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    sub = cli.add_subparsers(dest="action", required=True)
    planner = sub.add_parser("plan")
    planner.add_argument("--runs", type=int, choices=(8, MAX_RUNS), default=MAX_RUNS,
                         help="total team runs across both arms and all apps (default 10)")
    planner.add_argument("--seed", type=int, required=True)
    planner.add_argument("--seconds", type=int, required=True)
    runner = sub.add_parser("run")
    for arg in ("judge", "cache"):
        runner.add_argument("--" + arg, type=Path, required=True)
    for p in (planner, runner, sub.add_parser("score")):
        p.add_argument("folder", type=Path)
    args = cli.parse_args()
    directory = args.folder.resolve()
    if args.action == "plan":
        new_study(directory, args.runs, args.seed, args.seconds)
    else:
        plan = load_plan(directory)
        if args.action == "run":
            run(directory, plan, args.cache.resolve(), HERE / "codex_team.py", args.judge.resolve())
        else:
            with (directory / "results.jsonl").open() as results:
                rows = [json.loads(line) for line in results]
            versions, sessions = set(), set()
            for index, row in enumerate(rows):
                usage = row["usage"]
                if usage["case"] != row["case"] or usage["seed"] != str(plan["blocks"][index // 2]["seed"]):
                    raise ValueError("Usage record does not match the schedule")
                versions.add(usage["codex_version"])
                seen = {turn["thread"] for turn in usage["turns"]}
                if row["tokens"] != validate_usage(usage) or not sessions.isdisjoint(seen):
                    raise ValueError("Usage mismatch or reused agent session")
                sessions.update(seen)
            if len(versions) != 1:
                raise ValueError("Expected one pinned Codex version")
            report = score(plan, rows)
            print(json.dumps(report, indent=2, allow_nan=False))
            raise SystemExit(0 if report["all_meet_target"] else 1)
