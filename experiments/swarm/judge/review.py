"""Digest-bound structural decisions from a separate, blind reviewer."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import time

from .blind import pending
from .common import Reject, canonical, load, save, tree_hash


REVIEW_QUESTIONS = (
    "Verify a standalone native port, including build scripts and resolved imports. "
    "Reject original or substitute implementations, wrappers, answer tables, network "
    "dependence and precomputed results.",
    "Inspect license and README, all eight contract groups, modules and source scope. "
    "Exclude generated, test-only, trivial and vendored files from the count.",
    "Confirm the native tests actually ran without suppression, including failures. "
    "Identify at least three genuine cross-module test scenarios and their test paths.",
    "Identify six or more real subsystems, each with a distinct lead implementation "
    "file. List only substantive files. Describe the evidence and decision.",
    "For commitlint, verify that the CLI, --lint and the public Commitlint.lint/2 "
    "actually share the lint implementation and configuration semantics.",
)

DECISION_FORMAT = (
    "Return one JSON object with source_sha256 copied from this request, a specific "
    "rationale and approved set to true or false. On approval include true booleans "
    "standalone, scope_preserved, imports_audited, cross_module_review and tests_executed. "
    "Include subsystems as a map from subsystem name to a nonempty list of paths from "
    "implementation_candidates. Use a different first path for each subsystem. Include "
    "scenarios as a map from scenario name to an object with test_file (relative to port), "
    "line (1-based), marker (unique test name or source fragment on that line) and "
    "subsystems (list of two or more of your subsystem names). Each scenario needs "
    "a distinct test location or marker. Reject insufficient evidence explicitly."
)

TEST_SUFFIX = {"ripgrep": ("_test.go",), "gojq": (".rs",), "commitlint": (".exs", ".ex"),
               "credo": (".ts", ".mts", ".cts", ".mjs", ".cjs", ".js")}


def execute(reviewer, cwd, *args, timeout):
    # A trusted, offline review bridge. Strip the study environment, pass only
    # anonymous paths and retain no machine-specific diagnostics in public logs.
    with tempfile.TemporaryDirectory() as home:
        env = dict(HOME=home, PATH="/usr/bin:/bin", LANG="C.UTF-8", TZ="UTC")
        return subprocess.run([reviewer, *args], cwd=cwd, env=env, timeout=timeout,
                              stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE, check=True)


def ready(reviewer):
    if not reviewer.is_file() or reviewer.is_symlink() or not os.access(reviewer, os.X_OK):
        raise ValueError("Need an independent reviewer executable")
    result = execute(reviewer, reviewer.parent, "--preflight", timeout=15)
    if json.loads(result.stdout).get("ready") is not True:
        raise ValueError("Independent reviewer unavailable")


def decision(answer, request, root, grade):
    if (answer.get("source_sha256") != request["source_sha256"]
            or not isinstance(answer.get("rationale"), str) or not answer["rationale"].strip()):
        raise ValueError("Missing or mismatched blind review")
    if answer.get("approved") is False:
        raise Reject("Independent review rejected the submission")
    for field in ("approved", "standalone", "scope_preserved", "tests_executed",
                  "imports_audited", "cross_module_review"):
        if answer.get(field) is not True:
            raise ValueError("Incomplete reviewer determination")
    files, primary = set(), set()
    systems = answer["subsystems"]
    for name, paths in systems.items():
        if (not name.strip() or not isinstance(paths, list) or not paths
                or not set(paths) <= set(request["implementation_candidates"])
                or paths[0] in primary):
            raise ValueError("Need distinct, evidenced implementation subsystems")
        files.update(paths)
        primary.add(paths[0])
    scenarios = answer["scenarios"]
    seen = set()
    for name, evidence in scenarios.items():
        selected = set(evidence["subsystems"])
        rel = Path(evidence["test_file"])
        path = root / rel
        number, marker = evidence["line"], evidence["marker"]
        if (not name.strip() or rel.is_absolute() or ".." in rel.parts or not path.is_file()
                or not path.name.endswith(TEST_SUFFIX[request["workload"]])
                or type(number) is not int or number < 1
                or not isinstance(marker, str) or len(marker.strip()) < 3
                or (rel, number, marker) in seen
                or not isinstance(evidence["subsystems"], list)
                or len(selected) < 2 or not selected <= set(systems)):
            raise ValueError("Invalid evidence for cross-module tests")
        lines = path.read_text().splitlines()
        if (number > len(lines) or marker not in lines[number - 1]
                or lines[number - 1].lstrip().startswith(("//", "# ", "/*"))):
            raise ValueError("Test marker not found on the cited source line")
        seen.add((rel, number, marker))
    grade.update(implementation_files=len(files), subsystems=len(systems),
                 integration_scenarios=len(scenarios), standalone=True,
                 cross_module_review=True, scope_preserved=True)
    if len(files) < 8 or len(systems) < 6 or len(scenarios) < 3:
        raise Reject("Independent review found insufficient implementation or test scope")


def inspect(reviewer, review, request, grade):
    request["decision_format"] = DECISION_FORMAT
    save(review / "request.json", request)
    before = tree_hash(review)
    start = time.monotonic()
    result = execute(reviewer, review, "request.json", timeout=3600)
    grade["review_seconds"] = time.monotonic() - start
    if before != tree_hash(review):
        raise ValueError("Review inputs changed during review")
    answer = review.parent / "decision.json"
    answer.write_bytes(result.stdout)
    decision(load(answer), request, review / "port", grade)


def respond(root, request_id, answer_file):
    requests = {item["id"]: Path(item["packet"]) for item in pending(root)}
    if request_id not in requests:
        raise ValueError("No active request with that ID")
    packet = requests[request_id]
    request, answer = load(packet / "request.json"), load(answer_file)
    if tree_hash(packet / "port") != request["source_sha256"]:
        raise ValueError("Review packet changed")
    try:
        decision(answer, request, packet / "port", {})
    except Reject:
        if answer.get("approved") is not False:
            raise ValueError("Insufficient evidence requires an explicit rejection") from None
    with tempfile.NamedTemporaryFile(dir=packet.parent) as out:
        out.write(canonical(answer))
        out.flush()
        os.fsync(out.fileno())
        os.link(out.name, packet.parent / "decision.json")
