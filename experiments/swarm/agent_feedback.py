#!/usr/bin/env python3
"""Count possible usability problems in private ATC experiment records.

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

from codex_team import EFFORT, MODEL, parse_events, role_for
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
PREFIX = r"\batc\s+(?:(?:--as|--session)(?:\s+|=)\S+\s+|--json\s+)*"
FEATURES = {name: re.compile(PREFIX + pattern) for name, pattern in FEATURES.items()}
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


# Extra observations for isolated sessions only. Match flags within their
# own invocation, stopping at a literal path separator or command boundary.
INDIVIDUAL_FLAGS = {
    "restore_preview": ("restore", "preview"),
    "restore_apply": ("restore", "apply"),
    "inbox_continuation": ("inbox", "after"),
    "resource_release": ("release", "resource"),
    "historical_check": ("check", "checkpoint"),
}
INDIVIDUAL_PATTERNS = {
    name: re.compile(PREFIX + verb + r"\b(?:[ \t]+(?!--(?:\s|$))[^\s;&|]+)*"
                     + r"[ \t]+--" + flag + r"""(?=[=\s;&|'"]|$)""")
    for name, (verb, flag) in INDIVIDUAL_FLAGS.items()
}


def individual_signals(item):
    """Additional observations only for the separate single-session exercise."""
    hits = issues(item)
    if not hits:
        return hits
    command = item["command"]
    output = item.get("aggregated_output", "")
    hits.update(name for name, pattern in INDIVIDUAL_PATTERNS.items() if pattern.search(command))
    if ({"restore_preview", "restore_apply"} & hits and "atc_diagnostic" in hits
            and ("restore state and checkout must be on one mount" in output
                 or "restore requires the checkout, target and private state on one mount" in output)):
        hits.add("restore_mount_refused")
    if "atc_diagnostic" in hits and (
        "unexpected arguments for read" in output or "Read one file per call" in output
    ):
        hits.add("read_argument_count")
    if "nonblocking_note" in hits:
        if "No other assignees" in output or "No inbox received it" in output:
            hits.add("note_without_inbox")
        if "and lead have separate inboxes" in output:
            hits.add("lead_case_warning")
        for line in output.splitlines():
            if line.startswith("{") and '"recipients"' in line:
                try:
                    result = json.loads(line, object_pairs_hook=unique)
                except (ValueError, RecursionError):
                    continue
                if (result.get("ok") is True and result.get("version") == 1
                        and result.get("recipients") == []):
                    hits.add("note_without_inbox")
    if re.search(PREFIX + r"quick\b", command) and item.get("exit_code"):
        hits.add("quick_command_nonzero")
    if re.search(PREFIX + r"receipt\s+\d+\b", command):
        hits.add("receipt_requested")
    if re.search(PREFIX + r"logs\s+\d+\b", command) and item.get("exit_code") == 0 and not output:
        hits.add("empty_command_output_with_logs")
    return hits


def individual(job):
    """Read one private, closed Meter result. Never assign a study ordinal."""
    private(job, directory=True)
    private(job / "receipt.json")
    receipt = load(job / "receipt.json")
    folder = job / "telemetry"
    private(folder, directory=True)
    if receipt["closed"] is not True or len(receipt["turns"]) != 1:
        raise ValueError("Expected one completed turn")
    turn, = receipt["turns"]
    index, role = turn["index"], turn["role"]
    if (type(index) is not int or index < 0 or role_for(index) != role
            or turn["model"] != MODEL or turn["effort"] != EFFORT[role]
            or turn["service_tier"] != "default"):
        raise ValueError("Unexpected individual role or settings")
    path = folder / f"{index}.events"
    if list(folder.glob("*.events")) != [path]:
        raise ValueError("Expected one individual event stream")
    for entry in folder.iterdir():
        private(entry)
    if tree_hash(folder) != receipt["raw_sha256"]:
        raise ValueError("Individual event digest changed")
    signals = Counter()

    def lines():
        with path.open("rb") as stream:
            for line in stream:
                if not line.endswith(b"\n"):
                    raise ValueError("Incomplete individual event stream")
                event = json.loads(line, object_pairs_hook=unique)
                if event["type"] == "item.completed":
                    signals.update(individual_signals(event["item"]))
                yield line

    _, record = parse_events(lines(), role)
    if (record["thread"] != turn["thread"] or type(receipt["tokens"]) is not int
            or type(turn["responses"]) is not int or turn["responses"] < 1
            or turn["thread_totals"] != [record["input_tokens"], record["output_tokens"]]
            or any(type(turn[k]) is not int or turn[k] != record[k]
                   for k in ("input_tokens", "output_tokens"))
            or receipt["tokens"] != record["input_tokens"] + record["output_tokens"]):
        raise ValueError("Individual usage mismatch")
    return record["thread"], dict(commands=record["commands"], tokens=receipt["tokens"],
                                  signals=dict(sorted(signals.items())))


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
    parser.add_argument("--individual", action="store_true",
                        help="inspect closed one-turn usability fixtures outside the team study")
    parser.add_argument("jobs", type=Path, nargs="+")
    args = parser.parse_args()
    if args.individual:
        turns = [individual(job) for job in args.jobs]
        if len({thread for thread, _ in turns}) != len(turns):
            raise ValueError("Duplicate individual session")
        print(json.dumps(dict(scope="individual_usability_only",
                              sessions=[summary for _, summary in turns]), indent=2))
        return
    reports = [summarize(job) for job in args.jobs]
    if len(set(r["ordinal"] for r in reports)) != len(reports):
        raise ValueError("Duplicate attempt")
    print(json.dumps(dict(scope="usability_signals_only", attempts=reports), indent=2))


if __name__ == "__main__":
    try:
        main()
    except (OSError, KeyError, ValueError, TypeError, AttributeError, RuntimeError, IndexError):
        sys.exit("Could not verify the requested ATC job records. No raw content displayed.")
