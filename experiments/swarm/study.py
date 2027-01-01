#!/usr/bin/env python3
"""Paired ATC study. The Codex team and independent grader run separately."""

import argparse
import json
import math
import os
from pathlib import Path
import random
import statistics
import sys

from codex_team import TEAM
from fixtures import CASES, HERE
from judge.common import load, sha256
import study_ledger as ledger
from study_ledger import MAX_RUNS, digest

ARMS = ("control", "atc")
TARGET = dict(time_ratio=0.8, token_ratio=0.85, all_correct=True)


def save(path, data):
    with path.open("x") as stream:
        json.dump(data, stream, indent=2, allow_nan=False)
        stream.write("\n")
        stream.flush()
        os.fsync(stream.fileno())


def fingerprint():
    files = [HERE / name for name in ("study.py", "study_control.py", "study_host.py",
             "study_ledger.py", "study_meter.py", "fixtures.py", "apps.json", "codex_team.py")]
    files.extend(p for p in (HERE / "judge").rglob("*") if p.is_file()
                 and "__pycache__" not in p.parts and not p.name.startswith("test_"))
    return {p.relative_to(HERE).as_posix(): sha256(p) for p in sorted(files)}


def schedule(runs, seed):
    """Count team launches across the whole suite, including both arms."""
    if (type(runs) is not int or runs not in (8, MAX_RUNS) or type(seed) is not int
            or set(CASES) != {"gojq", "ripgrep", "credo", "commitlint"}):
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


def diagnostic(case, arm, seed):
    """Keep the first published fixture seed. No new pair or comparative credit."""
    if case not in CASES or arm not in ARMS:
        raise ValueError("A diagnostic needs one application and one arm")
    first = next(b for b in schedule(MAX_RUNS, seed) if b["case"] == case)
    return [dict(first, order=[arm])]


def new_study(folder, runs, seed, *, case=None, arm=None):
    focused = case is not None or arm is not None
    if focused and runs is not None:
        raise ValueError("Choose a paired schedule or a single case and arm")
    runs = 1 if focused else MAX_RUNS if runs is None else runs
    blocks = diagnostic(case, arm, seed) if focused else schedule(runs, seed)
    folder.mkdir(parents=True, exist_ok=False, mode=0o700)
    save(folder / "plan.json", dict(format=3, runs=runs, seed=seed,
                                    scope="diagnostic" if focused else "paired",
                                    team=TEAM, files=fingerprint(), blocks=blocks, target=TARGET))
    if focused:
        print(f"Planned one {case} {arm} diagnostic. No agents launched.")
        return
    print(f"Planned {runs} team runs ({len(blocks)} matched pairs). No agents launched.")
    if runs == MAX_RUNS:
        print(f"Planned reverse-order repeat: {blocks[-1]['case']}")


def load_plan(folder, *, current=True):
    plan = load(folder / "plan.json")
    if plan.get("format") == 2:
        if current:
            raise ValueError("Legacy bounded plans are read-only. Use audit or score.")
        if type(plan["seconds"]) is not int or plan["seconds"] < 1:
            raise ValueError("Invalid historical plan")
        blocks = schedule(plan["runs"], plan["seed"])
    elif (plan.get("format") == 3 and type(plan["runs"]) is int and
          set(plan) == {"format", "runs", "seed", "scope", "team", "files", "blocks", "target"}):
        if plan["scope"] == "diagnostic" and plan["runs"] == 1:
            item = plan["blocks"][0]
            blocks = diagnostic(item["case"], item["order"][0], plan["seed"])
        elif plan["scope"] == "paired":
            blocks = schedule(plan["runs"], plan["seed"])
        else:
            raise ValueError("Unexpected study scope")
    else:
        raise ValueError("Expected a frozen schedule with a cumulative launch budget")
    if (plan["blocks"] != blocks
            or (current and plan["files"] != fingerprint())
            or plan["team"] != TEAM or plan["target"] != TARGET):
        raise ValueError("Schedule or benchmark files changed since planning")
    return plan


def accepted(grade):
    # Counts are produced by the independent judge after excluding generated,
    # vendored, test-only and empty files. Structure also requires blind review.
    return (isinstance(grade, dict)
            and all(grade.get(k) is True for k in ("clean_build", "native_tests", "standalone",
                                                  "cross_module_review", "scope_preserved"))
            and all(type(grade.get(k)) is int for k in ("implementation_files", "subsystems",
                    "integration_scenarios", "groups_passed", "held_out_passed", "held_out_total"))
            and grade["implementation_files"] >= 8 and grade["subsystems"] >= 6
            and grade["integration_scenarios"] >= 3 and grade["groups_passed"] == 8
            and grade["held_out_passed"] == grade["held_out_total"] >= 100)


def ratios(pairs, limit=None):
    # Historical v2 failures used their fixed allowance. Current plans charge
    # the measured duration of every attempt. Count every measured token.
    wins = [sum(row[i]["result"] == "ok" for row in pairs) for i in range(2)]
    if not all(wins):
        return None

    def cost(i, key):
        return sum(limit if limit is not None and key == "seconds" and row[i]["result"] != "ok"
                   else row[i][key] for row in pairs) / wins[i]
    return [cost(1, metric) / cost(0, metric) for metric in ("seconds", "tokens")]


def evaluate(pairs, limit=None):
    n = len(pairs)
    wins = [sum(row[i]["result"] == "ok" for row in pairs) for i in range(2)]
    summary = dict(pairs=n, accepted=dict(zip(ARMS, wins)), meets_target=False)
    summary["coordination_review_required"] = any(
        r.get("coordination", {}).get("review_required", False) for pair in pairs for r in pair)
    for i, arm in enumerate(ARMS):
        elapsed = sorted(pair[i]["seconds"] for pair in pairs)
        charged = sum(limit if limit is not None and pair[i]["result"] != "ok"
                      else pair[i]["seconds"] for pair in pairs)
        tokens = sum(pair[i]["tokens"] for pair in pairs)
        summary[arm] = dict(
            median_seconds=statistics.median(elapsed),
            total_charged_seconds=charged,
            total_tokens=tokens,
            charged_seconds_per_success=charged / wins[i] if wins[i] else None,
            tokens_per_success=tokens / wins[i] if wins[i] else None,
            timeouts=sum(pair[i]["result"] == "timeout" for pair in pairs),
            failures=sum(pair[i]["result"] == "failed" for pair in pairs),
        )
        for metric in ("fixture_seconds", "setup_seconds", "judge_seconds", "review_seconds",
                       "cost_microusd", "contention_signals"):
            if all(pair[i].get(metric) is not None for pair in pairs):
                summary[arm]["total_" + metric] = sum(pair[i][metric] for pair in pairs)
    if not all(wins):
        return summary
    wall, tokens = ratios(pairs, limit)
    # One or two pairs per application cannot support a confidence interval.
    summary.update(time_ratio=wall, token_ratio=tokens)
    summary["meets_target"] = (not summary["coordination_review_required"]
                               and wins[1] == wins[0] == n and wall <= TARGET["time_ratio"]
                               and tokens <= TARGET["token_ratio"])
    return summary


def score(plan, rows):
    focused = plan.get("scope") == "diagnostic"
    limit = plan.get("seconds")
    if (not focused and plan["blocks"] != schedule(plan["runs"], plan["seed"])
            or focused and (plan["runs"] != 1 or len(rows) != 1)
            or limit is not None and (type(limit) is not int or limit <= 0)
            or plan.get("format") == 3 and limit is not None):
        raise ValueError("Unexpected plan")
    expected = [(b["case"], b["pair"], a) for b in plan["blocks"] for a in b["order"]]
    if [(r["case"], r["pair"], r["arm"]) for r in rows] != expected:
        raise ValueError("Missing, duplicate or out-of-order runs. No verdict.")
    buckets = {case: [] for case in CASES}
    for row in rows:
        if row["result"] == "ok" and (not accepted(row["grade"])
                                      or limit is not None and row["seconds"] > limit):
            raise ValueError("Submission did not meet the independent quality gate")
        if row["result"] not in ({"ok", "failed", "timeout"} if limit else {"ok", "failed"}):
            raise ValueError("Incomplete grading. No verdict.")
        if (type(row["tokens"]) is not int or row["tokens"] <= 0
                or type(row["seconds"]) not in (int, float)
                or not math.isfinite(row["seconds"]) or row["seconds"] <= 0):
            raise ValueError("Missing or invalid wall time or usage. No verdict.")
    if focused:
        row = rows[0]
        coordination = row.get("coordination", {})
        review = row["arm"] == "atc" and coordination.get("review_required") is not False
        return dict(scope="diagnostic", team_runs=1, all_meet_target=None,
                    accepted=row["result"] == "ok",
                    coordination_review_required=review,
                    diagnostic_passed=row["result"] == "ok" and not review,
                    trial={k: row[k] for k in ("ordinal", "case", "arm", "pair", "result",
                           "seconds", "tokens", "review_seconds", "judge_seconds", "coordination")
                           if k in row})
    for i in range(0, len(rows), 2):
        buckets[rows[i]["case"]].append(sorted(rows[i:i+2], key=lambda r: ARMS.index(r["arm"])))
    scores = {case: evaluate(data, limit)
              for case, data in buckets.items()}
    for case, data in buckets.items():
        scores[case]["by_pair"] = [{
            "pair": pair[0]["pair"],
            "first": next(block["order"][0] for block in plan["blocks"]
                          if block["case"] == case and block["pair"] == pair[0]["pair"]),
            "trials": [{key: row[key] for key in (
                "arm", "result", "seconds", "tokens", "fixture_seconds", "setup_seconds",
                "judge_seconds", "review_seconds", "cost_microusd", "contention_signals",
                "coordination", "grade") if key in row} for row in pair],
            **evaluate([pair], limit),
        } for pair in data]
    return dict(scope="descriptive_only", team_runs=len(rows), workloads=scores,
                all_meet_target=all(s["meets_target"] for s in scores.values()))


def main():
    import study_control as controller
    os.umask(0o077)
    cli = argparse.ArgumentParser(description=__doc__)
    sub = cli.add_subparsers(dest="action", required=True)
    planner = sub.add_parser("plan")
    planner.add_argument("--runs", type=int, choices=(8, MAX_RUNS),
                         help="total team runs across both arms and all apps (default 10)")
    planner.add_argument("--seed", type=int, default=71)
    planner.add_argument("--case", choices=CASES, help="one unpaired diagnostic, requires --arm")
    planner.add_argument("--arm", choices=ARMS, help="requires --case")
    sub.add_parser("budget", help="read cumulative launches without starting a trial")
    for name in ("preflight", "run"):
        runner = sub.add_parser(name)
        runner.add_argument("--cache", type=Path, required=True)
        runner.add_argument("--judge", type=Path, default=HERE / "judge" / "grade.py")
        runner.add_argument("--atc", type=Path, required=True)
        if name == "run":
            runner.add_argument("--ordinal", required=True, type=int,
                                help="launch at most this one global ledger ordinal")
        runner.add_argument("folder", type=Path)
    for p in (planner, sub.add_parser("score"), sub.add_parser("audit")):
        p.add_argument("folder", type=Path)
    args = cli.parse_args()
    if args.action == "budget":
        print(json.dumps(ledger.budget(), indent=2))
        return 0
    directory = args.folder.resolve()
    if args.action == "plan":
        new_study(directory, args.runs, args.seed, case=args.case, arm=args.arm)
        return 0
    if args.action == "audit":
        print(json.dumps(controller.audit(directory), indent=2))
        return 0
    plan = load_plan(directory, current=args.action != "score")
    if args.action == "score":
        audit = controller.audit(directory)
        if (len(audit["results"]) != plan["runs"] or
                any(row["result"] == "invalid" for row in audit["results"])):
            print(json.dumps(dict(audit, scope="inconclusive"), indent=2))
            return 2
        rows = controller.verified(directory, plan, accepted)
        report = score(plan, rows)
        prior = ledger.budget()["attempts"][:rows[0]["ordinal"] - 1]
        report.update(plan_sha256=digest(plan), freeze_sha256=rows[0]["freeze"],
                      prior_attempts=prior, complete_coverage=not prior and len(rows) == MAX_RUNS,
                      billing="ChatGPT account. No per-turn price provided by the CLI.")
        print(json.dumps(report, indent=2, allow_nan=False))
        return 0 if report.get("diagnostic_passed", report["all_meet_target"]) else 1
    result = controller.execute(args.action, directory, plan, args.cache.resolve(),
                                args.judge.resolve(), args.atc.resolve(), fingerprint, accepted,
                                ordinal=getattr(args, "ordinal", None))
    return 0 if result in (None, "ok") else 1


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (ValueError, RuntimeError, OSError, KeyError, TypeError, IndexError) as exc:
        print(f"Study stopped: {exc}", file=sys.stderr)
        sys.exit(2)
