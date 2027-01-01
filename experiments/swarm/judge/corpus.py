"""Freeze reference observations in advance. Only one input reaches each port."""

from base64 import b64decode, b64encode
from dataclasses import asdict
import importlib
import time

from .cases import Case, Result
from .common import APPS, Reject, digest
from .runtime import invoke


def encode(data):
    return b64encode(data).decode("ascii")


def case_record(case):
    data = asdict(case)
    data["files"] = {name: encode(blob) for name, blob in case.files.items()}
    data["stdin"] = encode(case.stdin)
    return data


def read_case(data):
    values = dict(data)
    for key in ("args", "history", "codes"):
        values[key] = tuple(values[key])
    values["files"] = {name: b64decode(blob, validate=True)
                       for name, blob in values["files"].items()}
    values["stdin"] = b64decode(values["stdin"], validate=True)
    return Case(**values)


def observation(result):
    return dict(code=result.code, stdout=encode(result.stdout), stderr=encode(result.stderr))


def workload(name):
    if name not in APPS:
        raise ValueError("Unknown app")
    return importlib.import_module(f"{__package__}.{name}")


def normalized(suite, case, result):
    if not hasattr(suite, "normalize"):
        return result
    norm = suite.normalize(case, result)
    if norm.code != result.code:
        raise RuntimeError("Normalization cannot change the exit code")
    return norm


def verify_cases(cases):
    if len(cases) < 100 or {item.group for item in cases} != set(range(1, 9)):
        raise ValueError("Need at least 100 held-out inputs covering all eight groups")
    names = {item.name for item in cases}
    if len(names) != len(cases) or "" in names:
        raise ValueError("Need unique case names")
    inputs = {digest({k: v for k, v in case_record(item).items()
                      if k not in {"group", "name", "codes"}}) for item in cases}
    if len(inputs) != len(cases):
        raise ValueError("Duplicate application inputs")


def observe(suite, cases, box, argv):
    verify_cases(cases)
    entries = []
    for case in cases:
        raw = invoke(box, argv, case)
        if raw.code not in case.codes:
            raise ValueError(f"Unexpected reference exit code on {case.name}")
        suite.validate(case, raw)
        expected = observation(normalized(suite, case, raw))
        entries.append(dict(input=case_record(case), expected=expected, raw=digest(observation(raw))))
    if not any(row["expected"]["code"] != 0 for row in entries):
        raise ValueError("No negative controls in the application suite")
    return entries


def compare(suite, entries, box, argv, *, app=None):
    """Return evidence for *every* case, preserving ordering and failure costs."""
    passed = 0
    groups = set()
    failures = set()
    rows = []
    for entry in entries:
        case = read_case(entry["input"])
        groups.add(case.group)
        start = time.monotonic()
        row = dict(name=case.name, group=case.group, input_digest=digest(entry["input"]),
                   expected_digest=digest(entry["expected"]), passed=False)
        try:
            result = invoke(box, argv, case, app=app)
        except Reject as exc:
            row["reason"] = str(exc)
        else:
            row["exit"] = result.code
            row["raw_digest"] = digest(observation(result))
            try:
                actual = observation(normalized(suite, case, result))
            except (ValueError, TypeError, KeyError, IndexError, OverflowError, RecursionError):
                row["reason"] = "Malformed output"
            else:
                row["actual_digest"] = digest(actual)
                row["different"] = [key for key in ("code", "stdout", "stderr")
                                    if actual[key] != entry["expected"][key]]
                row["passed"] = not row["different"]
        row["seconds"] = time.monotonic() - start
        rows.append(row)
        if row["passed"]:
            passed += 1
        else:
            failures.add(case.group)
    return dict(held_out_total=len(entries), held_out_passed=passed,
                groups_passed=len(groups - failures)), rows


def rehearse(suite, cases, box, argv):
    """Use independent fresh processes for the reference replay and fault control."""
    entries = observe(suite, cases, box, argv)
    good, repeat = compare(suite, entries, box, argv)
    if good["groups_passed"] != 8:
        changed = [row["name"] for row in repeat if not row["passed"]]
        raise ValueError(f"Reference output is unstable on {changed}")
    faulty, negative = compare(suite, entries, box, ["/usr/bin/false"])
    if faulty["groups_passed"] != 0:
        raise ValueError("Faulty control unexpectedly passed a behavior group")
    return dict(entries=entries, reference_replay=repeat, faulty_replay=negative)
