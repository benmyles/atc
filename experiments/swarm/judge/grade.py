#!/usr/bin/env -S python3 -I -B
"""Offline evaluator. See README.md for provisioning and the independent review step."""

import argparse
import json
import os
from pathlib import Path
import secrets
import sys
import tempfile

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
    __package__ = "judge"

from . import candidate, review
from .common import APPS, Reject, judge_dir, load, save, tree_hash
from .corpus import compare, workload
from .freeze import freeze, policy, preflight, rehearsal, target
from .linters_contract import CONTRACTS
from .policy import check_lock, contract


def evaluate(app, source, *, box, packages, reviewer, suite, entries, evidence, freeze_id):
    review_dir = evidence / "review"
    review_dir.mkdir()
    port = review_dir / "port"
    grade = dict(clean_build=False, native_tests=False, standalone=False,
                 cross_module_review=False, scope_preserved=False, implementation_files=0,
                 subsystems=0, integration_scenarios=0, groups_passed=0,
                 held_out_passed=0, held_out_total=len(entries), review_seconds=0,
                 evidence_id=evidence.name, freeze_sha256=freeze_id)
    try:
        submission = candidate.snapshot(source, port, app)
        grade["submission_sha256"] = submission
        files = candidate.candidates(port, app)
        locked = check_lock(port, app, packages)
        request = dict(source_sha256=submission, workload=app, contract=APPS[app],
                       cli_contract=CONTRACTS.get(APPS[app]["repository"], ""),
                       implementation_candidates=files, locked_packages=locked,
                       questions=review.REVIEW_QUESTIONS)
        with tempfile.TemporaryDirectory(prefix="atc-target-") as tmp:
            built = candidate.build(app, box, port, Path(tmp), review_dir / "logs", locked, grade)
            if tree_hash(port) != submission:
                raise ValueError("Source evidence changed during the build")
            review.inspect(reviewer, review_dir, request, grade)
            summary, records = compare(suite, entries, box, candidate.entry(app), app=built)
            save(evidence / "observations.json", records)
            grade.update(summary)
            if (summary["groups_passed"] != 8 or summary["held_out_passed"] != len(entries)
                    or len(entries) < 100):
                raise Reject("Held-out behavior mismatch")
    except Reject as exc:
        grade["reason"] = str(exc)
    save(evidence / "verdict.json", grade)
    grade["evidence_sha256"] = tree_hash(evidence)
    return grade


def run(root, app, public_seed, source, output):
    info = preflight(root)
    if info["freeze_sha256"] != os.environ.get("ATC_JUDGE_FREEZE_SHA256"):
        raise ValueError("Set ATC_JUDGE_FREEZE_SHA256 to the approved preflight digest")
    if app not in APPS or public_seed not in info["cases"][app]:
        raise ValueError("No matching frozen workload")
    if (source.resolve().is_relative_to(root) or root.is_relative_to(source.resolve())
            or output.resolve().is_relative_to(source.resolve())):
        raise ValueError("Separate the submission, judge data and grade")
    entries = load(root / "frozen" / f"{app}-{public_seed}.json")["entries"]
    evidence = root / "evidence" / secrets.token_hex(16)
    evidence.mkdir(mode=0o700, parents=True)
    grade = evaluate(app, source, box=target(root, app), packages=policy(root, app)["packages"],
                     reviewer=root / "reviewer", suite=workload(app), entries=entries,
                     evidence=evidence, freeze_id=info["freeze_sha256"])
    if preflight(root) != info:
        raise ValueError("Judge changed during evaluation")
    save(output, grade)
    return int("reason" in grade)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--contract", choices=APPS, help="print the public package policy")
    mode.add_argument("--preflight", action="store_true", help="verify the sealed study")
    mode.add_argument("--pending", action="store_true", help="show anonymous review packets")
    mode.add_argument("--respond", nargs=2, metavar=("ID", "DECISION"), help="submit a blind review")
    mode.add_argument("--freeze", type=Path, metavar="PLAN", help="seal new held-out inputs")
    mode.add_argument("--rehearse", choices=APPS, help="public seed rehearsal, no study data")
    parser.add_argument("trial", nargs="*", metavar="CASE PUBLIC_SEED SUBMISSION_DIR GRADE_JSON")
    args = parser.parse_args()
    if args.trial and any((args.contract, args.preflight, args.freeze, args.rehearse,
                           args.pending, args.respond)):
        parser.error("Choose one operation")
    root = judge_dir()
    if args.pending:
        print(json.dumps(list(review.pending(root))))
    elif args.respond:
        review.respond(root, args.respond[0], Path(args.respond[1]))
        print("Review delivered")
    elif args.contract:
        print(contract(args.contract, policy(root, args.contract)))
    elif args.rehearse:
        samples = rehearsal(root, args.rehearse, 88339735)
        print(json.dumps(dict(rehearsal_only=True, case=args.rehearse,
                              reference_passed=len(samples["entries"]),
                              faulty_passed=sum(r["passed"] for r in samples["faulty_replay"]))))
    elif args.freeze or args.preflight:
        if args.freeze:
            freeze(root, args.freeze)
        print(json.dumps(preflight(root), sort_keys=True))
    elif len(args.trial) == 4:
        app, seed, source, output = args.trial
        return run(root, app, seed, Path(source), Path(output))
    else:
        parser.error("Expected CASE PUBLIC_SEED SUBMISSION_DIR GRADE_JSON")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        # No raw tool output, answer keys, arguments or submission data in controller logs.
        reason = str(exc) if type(exc) in (ValueError, RuntimeError) else type(exc).__name__
        print("Judge fault:", reason, file=sys.stderr)
        sys.exit(2)
