"""Read-only per-trial observations from a two-build study and separate diagnostics.

No launch path. Public fields are allowlisted. A bad row withholds that
pair's comparison and the assignment verdict even when other pairs have
complete accounting. Never use this report to replace the official score.
"""

import argparse
import csv
import json
from pathlib import Path
import sys

import continuation
from codex_team import ROUND, role_for
from judge.common import load, tree_hash
import study
import study_control as control
import study_ledger as ledger


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def select(obj, fields):
    return {name: obj.get(name) for name in fields}


def stage_totals(row, subtotals):
    """Account for complete teams. Overlapping worker durations count once."""
    reported = row["usage"]["turns"]
    metered = row["receipt"]["turns"]
    size = len(ROUND)
    require(len(reported) == len(metered) >= size + 1
            and (len(reported) - 1) % size == 0, "Partial team cannot be timed by stage")
    result = []
    end = None
    for lo in range(len(reported)):
        offset = lo % size
        if offset > 1:
            continue
        stage = ("planning" if lo == 0 else "integration" if not offset
                 else "implementation" if lo == 1 else "repair")
        hi = lo + (size - 1 if offset else 1)
        block = reported[lo:hi]
        turns = metered[lo:hi]
        for i, (event, turn) in enumerate(zip(block, turns, strict=True), lo):
            require(event["index"] == turn["index"] == i
                    and event["role"] == turn["role"] == role_for(i)
                    and type(event["started_ns"]) is int and type(event["finished_ns"]) is int,
                    "Invalid stage identity or timestamp")
        start = min(t["started_ns"] for t in block)
        require((end is None or start >= end) and
                max(t["started_ns"] for t in block) < min(t["finished_ns"] for t in block),
                "Inconsistent stage overlap")
        end = max(t["finished_ns"] for t in block)
        result.append(dict(stage=stage, seconds=(end - start) / 1e9,
                           tokens=sum(t["input_tokens"] + t["output_tokens"] for t in turns),
                           cached_input_tokens=sum(subtotals[i] for i in range(lo, hi)),
                           output_tokens=sum(t["output_tokens"] for t in turns),
                           responses=sum(t["responses"] for t in turns),
                           commands=sum(t["commands"] for t in block)))
    require(sum(s["seconds"] for s in result) <= row["seconds"] + 1e-6,
            "Stage durations exceed total time")
    return result


def usage_detail(job, row):
    """Reconcile aggregate cache/reasoning subtotals without exporting raw events."""
    receipt = row.get("receipt", {})
    if not receipt.get("turns"):
        return {}
    cached = reasoning = total = 0
    seen = set()
    subtotals = {}
    for turn in receipt["turns"]:
        inputs = outputs = responses = 0
        index = turn["index"]
        require(type(index) is int and index >= 0 and index not in subtotals, "Invalid turn index")
        subtotals[index] = 0
        with (job / "telemetry" / f"{index}.rollout").open("rb") as stream:
            for line in stream:
                if b'"token_usage_record"' not in line:
                    continue
                event = json.loads(line)
                if event.get("type") != "token_usage_record":
                    continue
                record = event["payload"]
                require(record["turn_id"] == turn["turn_id"] and record["thread_id"] == turn["thread"]
                        and record["model"] == turn["model"] and record["response_id"] not in seen,
                        "Unexpected model route or repeated response")
                seen.add(record["response_id"])
                u = record["usage"]
                inc, out = u["input_tokens"], u["output_tokens"]
                cache, reason = u["cached_input_tokens"], u["reasoning_output_tokens"]
                require(all(type(n) is int for n in (inc, out, cache, reason))
                        and 0 <= cache <= inc and 0 <= reason <= out,
                        "Invalid cache or reasoning subtotal")
                cached += cache
                subtotals[index] += cache
                reasoning += reason
                inputs += inc
                outputs += out
                responses += 1
        require((inputs, outputs, responses) == (turn["input_tokens"], turn["output_tokens"],
                                                 turn["responses"]), "Turn totals disagree")
        total += inputs + outputs
    require(total == receipt["tokens"], "Usage does not match the retained receipt")
    detail = dict(cached_input_tokens=cached, reasoning_output_tokens=reasoning,
                  metered_responses=len(seen))
    if row["result"] in ("ok", "failed"):
        detail["stages"] = stage_totals(row, subtotals)
    return detail


def verify_submission_grade(row):
    grade = row.get("grade")
    if grade is not None:
        require(bool(row.get("submission_sha256"))
                and grade.get("submission_sha256") == row["submission_sha256"],
                "Grade is not bound to this submission")


def conditions(plan, frozen, row):
    """Summarize commitments and routing without credentials or session identifiers."""
    roles = {}
    for turn in row.get("receipt", {}).get("turns", []):
        role = turn["role"]
        require(role in plan["team"]["effort"] and turn["effort"] == plan["team"]["effort"][role]
                and turn["model"] == plan["team"]["model"] and turn["service_tier"] == "default",
                "Reported role settings changed")
        item = roles.setdefault(role, dict(effort=turn["effort"], responses=0))
        item["responses"] += turn["responses"]
    return dict(protocol=plan["format"], public_seed=row["seed"],
                input_sha256=row.get("input_sha256"), host_sha256=ledger.digest(frozen["host"]),
                files_sha256=ledger.digest(plan["files"]), evaluator=frozen["judge"]["freeze_sha256"],
                model=plan["team"]["model"] if roles else None,
                service_tier="default" if roles else None, metered_roles=roles)


def verify_suffix(folder, plan, freeze, rows, sessions, *, partial=False):
    charges = [entry for entry in ledger.budget()["attempts"][freeze["spent"]:]
               if entry["plan"] == ledger.digest(plan)]
    require(len(charges) == len(rows) <= plan["runs"]
            and (partial or len(rows) == plan["runs"]), "Unfinished or mismatched trial journal")
    require(ledger.digest(plan) == freeze["plan"] and
            load(folder / "started.json")["freeze"] == ledger.digest(freeze), "Freeze changed")
    identities = list(control.ordered(plan))[:len(rows)]
    for i, (charge, row, identity) in enumerate(zip(charges, rows, identities, strict=True)):
        job = folder / "{case}-{pair}-{arm}".format(**identity)
        require(identity.items() <= row.items() and row == load(job / "result.json")
                and row["trial"] == charge["trial"] and row["freeze"] == ledger.digest(freeze)
                and row["ordinal"] == charge["n"] == freeze["spent"] + i + 1
                and ledger.digest(row) == charge["row_digest"]
                and (charge["app"], charge["arm"], charge["pair"]) ==
                    (row["case"], row["arm"], row["pair"])
                and row["result"] == charge["result"] and charge["plan"] == ledger.digest(plan),
                "Unmatched charge, duplicate or modified trial")
        if "receipt" in row:
            receipt = row["receipt"]
            require(load(job / "receipt.json") == receipt
                    and tree_hash(job / "telemetry") == receipt["raw_sha256"],
                    "Retained telemetry changed")
            control.no_session_reuse(receipt, sessions)
        if "usage" in row:
            require(row["usage"] == load(job / "usage.json"), "Retained usage changed")
        if row.get("submission_sha256"):
            require(tree_hash(job / "submission") == row["submission_sha256"],
                    "Retained submission changed")
        verify_submission_grade(row)
        if row["result"] == "invalid":
            continue
        require(row["result"] in {"ok", "failed", "timeout"}
                and row.get("tokens") == control.metered(row, freeze["host"])
                and row["input_sha256"] == freeze["inputs"][row["case"]],
                "Mismatched settings, input or costs")
        if row.get("grade") is not None:
            grade = row["grade"]
            require(grade == load(job / "grade.json")
                    and grade["freeze_sha256"] == freeze["judge"]["freeze_sha256"]
                    and (row["result"] == "ok") == study.accepted(grade),
                    "Grading record changed")
        else:
            require(row["result"] != "ok", "Successful row has no independent grade")


def public_trial(row, budget=None):
    trial = select(row, ("ordinal", "case", "arm", "pair", "result", "seconds",
                         "fixture_seconds", "setup_seconds", "judge_seconds", "review_seconds",
                         "contention_signals", "tokens", "cost_microusd", "limit", "fault"))
    trial["observed_tokens"] = row.get("metered_tokens", row.get("tokens"))
    trial["charged_seconds"] = (None if row["result"] == "invalid" else
                                row.get("seconds") if row["result"] == "ok" or budget is None
                                else budget)
    turns = row.get("receipt", {}).get("turns", [])
    trial["metered_turns"] = len(turns)
    trial["roles_with_responses"] = sorted({r["role"] for r in turns})
    trial["input_tokens"] = sum(r["input_tokens"] for r in turns) if turns else None
    trial["output_tokens"] = sum(r["output_tokens"] for r in turns) if turns else None
    trial["command_count"] = sum(t.get("commands", 0) for t in row.get("usage", {}).get("turns", []))
    if row.get("grade") is not None:
        trial["grade"] = select(row["grade"], (
            "clean_build", "native_tests", "standalone", "cross_module_review", "scope_preserved",
            "implementation_files", "subsystems", "integration_scenarios", "groups_passed",
            "held_out_passed", "held_out_total"))
    if row.get("coordination"):
        trial["coordination"] = select(row["coordination"], (
            "checkpoints", "tasks_checked", "workspace_checked", "clean",
            "review_required", "command_signals", "unavailable"))
    return trial


def observations(rows, parent, frozen, *, partial=False):
    """Keep each pair separate, including failed and interrupted attempts."""
    expected = list(control.ordered(parent))
    require(len(expected) == 10 and 2 <= len(rows) <= 10 and (partial or len(rows) == 10) and all(
        entry.items() <= row.items() and row["ordinal"] == i
        for i, (entry, row) in enumerate(zip(expected[:len(rows)], rows, strict=True), 1)),
        "Schedule mismatch")
    pairs = []
    for offset in range(0, len(rows), 2):
        pair = rows[offset:offset + 2]
        info = dict(case=pair[0]["case"], pair=pair[0]["pair"],
                    first=pair[0]["arm"], build="initial" if offset == 0 else "continuation")
        if len(pair) < 2:
            info["status"] = "unpaired"
        elif any(row["result"] == "invalid" for row in pair):
            info["status"] = "inconclusive"
        else:
            ordered = sorted(pair, key=lambda r: study.ARMS.index(r["arm"]))
            calculated = study.evaluate([ordered], parent.get("seconds"))
            info.update(calculated)
            info["status"] = "descriptive" if all(calculated["accepted"].values()) else "no_ratio"
        pairs.append(info)
    return dict(scope="observations_by_build", overall_verdict="withheld_build_changed",
                team_runs=len(rows), seed=parent["seed"], wall_seconds=parent.get("seconds"),
                schedule_complete=len(rows) == 10,
                team=parent["team"], targets=parent["target"], builds={
                    key: dict(atc=f["host"]["atc_sha256"], freeze=ledger.digest(f),
                              evaluator=f["judge"]["freeze_sha256"],
                              codex=f["host"]["versions"]["codex"],
                              token_limit=f["host"].get("token_limit"))
                    for key, f in frozen.items()},
                trials=[public_trial(row, parent.get("seconds")) for row in rows], pairs=pairs)


def diagnostic_pairs(items):
    """Compare consecutive, identical-condition arms once. Never combine builds."""
    pairs = []
    previous = None
    for plan, frozen, row in items:
        if previous is not None:
            old_plan, old_frozen, first = previous
            if (row["ordinal"] == first["ordinal"] + 1
                    and all(first[k] == row[k] for k in ("case", "pair", "seed"))
                    and {first["arm"], row["arm"]} == set(study.ARMS)
                    and all(old_plan[k] == plan[k] for k in ("seed", "team", "files", "target"))
                    and all(old_frozen[k] == frozen[k] for k in ("host", "judge", "inputs"))):
                pair = dict(case=row["case"], ordinals=[first["ordinal"], row["ordinal"]],
                            first=first["arm"], scope="diagnostic_only")
                if any(r["result"] == "invalid" for r in (first, row)):
                    pair["status"] = "inconclusive"
                else:
                    ordered = sorted([first, row], key=lambda r: study.ARMS.index(r["arm"]))
                    summary = study.evaluate([ordered])
                    summary.pop("meets_target")
                    pair.update(summary)
                    pair["status"] = ("review_required" if summary["coordination_review_required"]
                                      else "descriptive" if all(summary["accepted"].values())
                                      else "no_ratio")
                pairs.append(pair)
                previous = None
                continue
        previous = plan, frozen, row
    return pairs


def write_csv(report, output):
    """One record per verified attempt. Leave unavailable fields empty."""
    identity = ["ordinal", "scope", "case", "pair", "arm", "result", "limit"]
    counts = ["seconds", "fixture_seconds", "setup_seconds", "judge_seconds", "review_seconds",
              "observed_tokens", "input_tokens", "cached_input_tokens", "output_tokens",
              "reasoning_output_tokens", "metered_responses", "command_count",
              "contention_signals", "cost_microusd"]
    grade = ["clean_build", "native_tests", "cross_module_review", "implementation_files",
             "subsystems", "integration_scenarios", "groups_passed", "held_out_passed",
             "held_out_total"]
    stages = ["planning", "implementation", "repair", "integration"]
    writer = csv.DictWriter(output, identity + counts + grade +
                            [f"{s}_{key}" for s in stages for key in ("seconds", "tokens")] +
                            ["atc_sha256"], lineterminator="\n")
    writer.writeheader()
    for section in ("trials", "diagnostics"):
        for record in report.get(section, []):
            scope = ("diagnostic" if section == "diagnostics" else
                     "initial" if record["ordinal"] <= 2 else "continuation")
            row = select(record, identity + counts)
            row["scope"] = scope
            if record["arm"] == "atc":
                row["atc_sha256"] = (record["atc"] if scope == "diagnostic"
                                     else report["builds"][scope]["atc"])
            row.update(select(record.get("grade", {}), grade))
            for s in stages:
                blocks = [b for b in record.get("stages", []) if b["stage"] == s]
                if blocks:
                    for key in ("seconds", "tokens"):
                        row[f"{s}_{key}"] = sum(b[key] for b in blocks)
            for name, value in row.items():
                if name.endswith("seconds") and value is not None:
                    row[name] = format(value, ".6f")
            writer.writerow(row)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("--original", type=Path, required=True)
    parser.add_argument("--diagnostic", type=Path, action="append", default=[],
                        help="one separate diagnostic folder, in launch order")
    parser.add_argument("--csv", action="store_true",
                        help="print verified per-run timings, usage and results as CSV")
    args = parser.parse_args()
    folder = args.folder.resolve()
    previous, plan, sealed = continuation.artifacts(folder, args.original.resolve(), current=False)
    original, initial, _, first, sessions = previous
    remaining = list(control.rows(folder))
    verify_suffix(folder, plan, sealed, remaining, sessions, partial=True)
    result = observations(first + remaining, original, {"initial": initial, "continuation": sealed},
                          partial=True)
    for trial, row in zip(result["trials"], first + remaining, strict=True):
        verify_submission_grade(row)
        active = (original, initial) if row["ordinal"] <= 2 else (plan, sealed)
        trial["conditions"] = conditions(*active, row)
        root = args.original.resolve() if row["ordinal"] <= 2 else folder
        job = root / "{case}-{pair}-{arm}".format(**row)
        if row["result"] != "invalid" or row.get("receipt", {}).get("turns"):
            trial.update(usage_detail(job, row))
    result["diagnostics"] = []
    diagnostics = []
    charges = ledger.budget()["attempts"]
    for path in args.diagnostic:
        path = path.resolve()
        plan = study.load_plan(path, current=False)
        frozen = load(path / "freeze.json")
        require(plan.get("scope") == "diagnostic" and frozen["spent"] == result["team_runs"]
                and frozen["prior_charges"] == ledger.digest(charges[:frozen["spent"]]),
                "Expected a separate diagnostic in ledger order")
        rows = list(control.rows(path))
        verify_suffix(path, plan, frozen, rows, sessions)
        row, = rows
        diagnostics.append((plan, frozen, row))
        job = path / "{case}-{pair}-{arm}".format(**row)
        trial = public_trial(row)
        trial.update(usage_detail(job, row), conditions=conditions(plan, frozen, row), freeze=ledger.digest(frozen),
                     atc=frozen["host"]["atc_sha256"], evaluator=frozen["judge"]["freeze_sha256"])
        result["diagnostics"].append(trial)
        result["team_runs"] += 1
    result["diagnostic_pairs"] = diagnostic_pairs(diagnostics)
    result["cumulative_launches"] = len(charges)
    result["remaining"] = ledger.MAX_RUNS - len(charges)
    if args.csv:
        write_csv(result, sys.stdout)
    else:
        print(json.dumps(result, indent=2, allow_nan=False))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError) as error:
        print(f"Cannot verify observations: {error}", file=sys.stderr)
        sys.exit(2)
