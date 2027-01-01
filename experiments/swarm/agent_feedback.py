#!/usr/bin/env python3
"""Count possible usability problems in a completed ATC team attempt.

Read only an explicitly selected job's retained CLI events. No commands,
paths, responses, worker labels or user supplied text are emitted. These
signals guide offline investigation. They do not determine acceptance.
"""

import argparse
from collections import Counter
import json
from pathlib import Path
import re
import sys

from judge.common import load, tree_hash, unique
from study_ledger import private

COMMAND = re.compile(r"(?:^|[ \t\n;&|$(\"'])atc(?:[ \t]+|$)")
FEATURES = {
    "nonblocking_note": r"task\s+note\s+\d+\b",
    "blocking_question": r"task\s+ask\s+\d+\b",
    "worker_diff": r"diff\s+--mine\b",
    "diff_stat_requested": r"diff\s+(?:(?:--mine|--live|--json|--task(?:=|\s+)\d+)\s+)*--stat\b",
    "renew_help": r"(?:help\s+renew\b|renew\s+--help\b)",
    "worker_status": r"status\s+--mine\b",
    "inbox": r"inbox\b",
    "saved_approval": r"(?:checkpoint|depends|restore|recover|reconcile|export|publish)\b"
                      r"[^;\n|]*?--apply[= ]+['\"]?@",
}
FEATURES = {name: re.compile(r"\batc\s+(?:(?:--as|--session)(?:\s+|=)\S+\s+|--json\s+)*" + pattern)
            for name, pattern in FEATURES.items()}
ERRORS = {
    "nested_repository": "nested or inaccessible Git repository",
    "question_blocks_work": "answer task ",
    "question_already_resolved": "has no open question",
    "question_already_open": "existing question cannot be replaced",
    "diff_before_checkpoint": "no checkpoint on task",
    "stale_read": "stale read of ",
    "unclaimed_edit": "unclaimed change at ",
    "protected_edit": "protected pre-existing change",
    "draft_review": "needs review",
    "stale_checkpoint_preview": "stale checkpoint preview",
    "malformed_approval": "--apply requires the full 64",
    "unknown_option": "unknown option ",
    "stat_not_supported": "unknown option --stat",
    "unexpected_option": "unexpected --",
    "unknown_command": "unknown command ",
    "worker_has_no_task": "start an assigned task",
    "claim_conflict": "held by ",
    "generation_mismatch": "stale claim generation",
}


def issues(item):
    command = item.get("command", "")
    if item.get("type") != "command_execution" or not COMMAND.search(command):
        return set()
    hits = {"commands_with_atc"}
    hits.update(name for name, pattern in FEATURES.items() if pattern.search(command))
    if re.search(r"(?:\batc\s+(?:--as\s+\S+\s+)?help\b|(?:^|\s)(?:-h|--help)\b)", command):
        hits.add("help_requested")
    output = item.get("aggregated_output", "")
    messages = []
    for line in output.splitlines():
        if line.startswith("atc: "):
            messages.append(line[5:])
        elif line.startswith("{") and '"error"' in line:
            try:
                result = json.loads(line, object_pairs_hook=unique)
            except (ValueError, RecursionError):
                continue
            if (result.get("version") == 1 and result.get("ok") is False
                    and isinstance(result.get("error"), dict)
                    and isinstance(result["error"].get("message"), str)):
                messages.append(result["error"]["message"])
    for message in messages:
        hits.add("atc_diagnostic")
        hits.update(key for key, fragment in ERRORS.items() if fragment in message)
        if "Open question " in message and "is blocked" in message:
            hits.add("question_blocks_work")
        if "must be a regular file" in message and "task add" in command and "--path" in command:
            hits.add("planning_scope_rejected")
        if "no matching active claim" in message and re.search(r"\brelease\b", command):
            hits.add("release_without_claim")
        if message.startswith("quick:"):
            hits.add("live_command_failed")
        if "--apply" in command:
            token = re.search(r"--apply(?:=|\s+)['\"]?([0-9a-f]+)\b", command)
            if token and len(token[1]) != 64:
                hits.add("malformed_approval")
    return hits


def summarize(job):
    private(job, directory=True)
    private(job / "result.json")
    row = load(job / "result.json")
    folder = job / "telemetry"
    private(folder, directory=True)
    if (row["arm"] != "atc" or type(row["ordinal"]) is not int
            or not 1 <= row["ordinal"] <= 10
            or row["receipt"]["raw_sha256"] != tree_hash(folder)
            or row["receipt"] != load(job / "receipt.json")):
        raise ValueError("Unverified ATC attempt")
    counts = Counter()
    for path in folder.glob("*.events"):
        private(path)
        with path.open("rb") as stream:
            for line in stream:
                if not line.endswith(b"\n"):
                    counts["partial_event"] += 1
                    break
                event = json.loads(line, object_pairs_hook=unique)
                if event["type"] == "item.completed":
                    counts.update(issues(event["item"]))
    return dict(ordinal=row["ordinal"], signals=dict(sorted(counts.items())))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("jobs", type=Path, nargs="+")
    args = parser.parse_args()
    reports = [summarize(job) for job in args.jobs]
    if len(set(r["ordinal"] for r in reports)) != len(reports):
        raise ValueError("Duplicate attempt")
    print(json.dumps(dict(scope="usability_signals_only", attempts=reports), indent=2))


if __name__ == "__main__":
    try:
        main()
    except (OSError, KeyError, ValueError, TypeError, AttributeError, RecursionError):
        sys.exit("Could not verify the requested ATC job records. No raw content displayed.")
