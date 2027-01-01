"""Durable trial admission, evidence binding and replay for study.py."""

import json
import math
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time
import uuid

import codex_team as team
from fixtures import CASES, HERE, prepare
from judge.common import judge_dir, load, save, sha256, tree_hash, unique
import study_ledger as ledger
from study_ledger import digest, private
from study_host import Host, Trial, is_hash


def ordered(plan):
    for block in plan["blocks"]:
        for arm in block["order"]:
            yield dict(case=block["case"], pair=block["pair"], arm=arm, seed=str(block["seed"]))


def judge_env(expected=None):
    env = dict(ATC_JUDGE_DIR=str(judge_dir()), PATH="/usr/bin:/bin", LC_ALL="C.UTF-8",
               PYTHONDONTWRITEBYTECODE="1", TZ="UTC")
    if expected:
        env["ATC_JUDGE_FREEZE_SHA256"] = expected
    return env


def inspect_judge(judge, plan):
    if not judge.is_file() or not os.access(judge, os.X_OK):
        raise ValueError("Need an executable, independent judge")
    if judge.samefile(HERE / "codex_team.py"):
        raise ValueError("The controller cannot also judge a submission")
    with tempfile.TemporaryDirectory(prefix="judge-probe-") as root:
        def read(*args):
            proc = subprocess.run([judge, *args], stdin=subprocess.DEVNULL, capture_output=True,
                                  cwd=root, env=judge_env(), timeout=600)
            if proc.returncode:
                raise ValueError("Judge preflight refused. Inspect the private judge configuration.")
            return proc.stdout.decode()

        checks = json.loads(read("--preflight"), object_pairs_hook=unique)
        if (checks.get("ready") is not True or not is_hash(checks.get("freeze_sha256"))
                or any(t["seed"] not in checks["cases"][t["case"]] for t in ordered(plan))):
            raise ValueError("Missing independent builds or rehearsed paired cases")
        policies = {name: read("--contract", name) for name in CASES}
        if not all(p.strip() for p in policies.values()):
            raise ValueError("Missing public dependency policy")
    return dict(executable=sha256(judge), freeze_sha256=checks["freeze_sha256"],
                target_sha256=checks["target_sha256"],
                contracts=policies)


def preflight(folder, plan, cache, judge, config_path, *, prefix=0):
    """Check every independent prerequisite before reserving even one run."""
    private(folder, directory=True)
    if folder.is_relative_to(HERE.parents[1]):
        raise ValueError("Keep the study artifacts outside the ATC checkout")
    blockers = []
    used = ledger.budget()
    if plan.get("format") != 3 or "seconds" in plan or "token_limit" in plan:
        raise ValueError("Legacy bounded plans are read-only. No launch.")
    if plan["runs"] - prefix > used["remaining"]:
        blockers.append("Plan exceeds cumulative remaining allowance")
    if any(not r["result"] for r in used["attempts"]):
        blockers.append("Unresolved launch in cumulative ledger")
    spent = used["spent"] - prefix
    focused = plan.get("scope") == "diagnostic"
    if (plan["seed"] != 71 or spent < 0
            or focused and (plan["runs"] != 1 or len(list(ordered(plan))) != 1)
            or not focused and (plan.get("scope") != "paired"
                                or plan["runs"] != (8 if spent else 10))):
        blockers.append("Live protocol requires seed 71 and the preregistered remaining pairs")
    if any(r["plan"] == digest(plan) for r in used["attempts"][:spent]):
        blockers.append("The requested plan was already charged")
    unavailable = (ValueError, RuntimeError, OSError, KeyError, TypeError, subprocess.TimeoutExpired)
    try:
        grading = inspect_judge(judge, plan)
    except unavailable as exc:
        grading = None
        blockers.append(f"judge: {exc}")
    inputs = {}
    with tempfile.TemporaryDirectory(prefix="inputs-probe-") as temp:
        for name in CASES:
            try:
                dest = Path(temp) / name
                prepare(name, cache, dest, policy=grading["contracts"][name] if grading else "")
                inputs[name] = tree_hash(dest)
            except unavailable as exc:
                blockers.append(f"{name} input: {exc}")
    if not config_path:
        blockers.append("host: supply the ATC executable via --atc")
    else:
        try:
            host = Host(config_path)
            identity = host.preflight(plan, spent, grading, inputs)
            if "token_limit" in identity:
                blockers.append("Unexpected bounded host configuration")
        except unavailable as exc:
            blockers.append(f"host: {exc}")
    if blockers:
        raise ValueError("No launch. " + " | ".join(blockers))
    frozen = dict(plan=digest(plan), spent=spent, inputs=inputs,
                  judge=grading, host=identity)
    if focused:
        frozen["prior_charges"] = digest(used["attempts"][:spent])
    return frozen, host


def grade(judge, frozen, job, output, row, accepted):
    """Run the reviewer from a fresh path without exposing the arm or team."""
    if sha256(judge) != frozen["executable"]:
        raise ValueError("Judge executable changed")
    with tempfile.TemporaryDirectory(prefix="evaluation-") as temp:
        root = Path(temp)
        candidate, result = root / "submission", root / "grade.json"
        shutil.copytree(output, candidate, symlinks=True)
        if tree_hash(candidate) != row["submission_sha256"]:
            raise ValueError("Submission changed before grading")
        with (job / "judge.log").open("xb") as stream:
            args = [judge, row["case"], row["seed"], candidate, result]
            process = subprocess.Popen(args, cwd=root, env=judge_env(frozen["freeze_sha256"]),
                                       stdin=subprocess.DEVNULL, stdout=stream,
                                       stderr=stream, start_new_session=True)
            try:
                code = process.wait()
            except BaseException:
                try:
                    os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                process.wait()
                raise
        if code not in (0, 1) or not result.is_file() or result.is_symlink():
            raise ValueError("Judge fault. Retain the launch and withhold a verdict.")
        evaluation = load(result)
        save(job / "grade.json", evaluation)
        seconds = evaluation.get("review_seconds")
        if (type(seconds) not in (int, float) or not math.isfinite(seconds) or seconds < 0
                or not is_hash(evaluation.get("evidence_sha256"))
                or evaluation.get("freeze_sha256") != frozen["freeze_sha256"]
                or (("submission_sha256" in evaluation or code == 0)
                    and evaluation.get("submission_sha256") != row["submission_sha256"])
                or accepted(evaluation) != (code == 0)):
            raise ValueError("Contradictory or incomplete judge evidence")
        if judge == HERE / "judge/grade.py":
            name = evaluation["evidence_id"]
            if len(name) != 32 or not name.isalnum() or (
                    tree_hash(judge_dir() / "evidence" / name) != evaluation["evidence_sha256"]):
                raise ValueError("Mismatched private judge evidence")
        row.update(grade=evaluation, review_seconds=seconds)
        return "ok" if code == 0 else "failed"


def metered(row, pins):
    usage, receipt = row["usage"], row["receipt"]
    if (any(usage.get(k) != row[k] for k in ("case", "seed", "arm", "trial"))
            or usage.get("team") != team.TEAM
            or usage.get("codex_version") != pins["versions"]["codex"]):
        raise ValueError("Missing or mismatched trial identity")
    total = team.attest(usage, receipt, row["trial"], pins, interrupted=row["result"] == "timeout")
    if row["result"] != "timeout":
        turns = usage["turns"]
        for i in range(1, len(turns), 5):
            workers = turns[i:i+4]
            if (any(type(t[k]) is not int for t in turns for k in ("started_ns", "finished_ns"))
                    or any(t["finished_ns"] <= t["started_ns"] for t in turns)
                    or max(t["started_ns"] for t in workers) >= min(t["finished_ns"] for t in workers)
                    or turns[i-1]["finished_ns"] > min(t["started_ns"] for t in workers)
                    or turns[i+4]["started_ns"] < max(t["finished_ns"] for t in workers)):
                raise ValueError("Worker turns were not simultaneous")
    return total


def no_session_reuse(receipt, sessions):
    seen = {turn["thread"] for turn in receipt["turns"]}
    if not sessions.isdisjoint(seen):
        raise ValueError("Repeated session across trial boundaries")
    sessions.update(seen)


def safe_receipt(reply):
    """Record accounting fields separately from access-controlled raw rollouts."""
    keys = ("trial", "closed", "raw_sha256", "tokens")
    receipt = {k: reply[k] for k in keys if k in reply}
    turn_keys = ("index", "role", "thread", "model", "effort", "turn_id", "responses", "service_tier",
                 "input_tokens", "output_tokens")
    receipt["turns"] = [{k: t[k] for k in turn_keys if k in t} for t in reply.get("turns", [])]
    return receipt


def launch(host, frozen, root, job, row):
    """Measure until submission or a genuine fault. Preserve partial usage."""
    pins = frozen["host"]
    started = time.monotonic()
    trial = Trial(host, root, row["arm"], row["trial"], pins["versions"]["codex"], None,
                  row["case"], job)

    def collect():
        row["seconds"] = time.monotonic() - started
        try:
            receipt = safe_receipt(trial.meter.finish())
            save(job / "receipt.json", receipt)
            row["receipt"] = receipt
            if type(receipt.get("tokens")) is int:
                row["metered_tokens"] = receipt["tokens"]
            row["cost_microusd"] = None
        finally:
            if (job / "usage.json").is_file():
                row["usage"] = usage = load(job / "usage.json")
                row["reported_tokens"] = usage["tokens"]
                turns = usage["turns"]
                row["setup_seconds"] = (turns[0]["started_ns"] / 1e9 - started) if turns else None
                row["contention_signals"] = sum(t["contention_signals"] for t in turns)

    try:
        code = team.run(row["arm"], row["case"], row["seed"], root / "input",
                        job / "submission", job / "usage.json", host=trial)
    except BaseException:
        # Never let incomplete-team validation or cleanup mask the fault.
        try:
            collect()
        except Exception as accounting:
            row["accounting_fault"] = type(accounting).__name__
        raise
    row["result"] = "failed" if code else "submitted"
    collect()
    row["tokens"] = metered(row, pins)
    counts = {name: sum(t["vcs_signals"][name] for t in row["usage"]["turns"])
              for name in ("git", "atc")}
    coordination = dict(command_signals=counts)
    if row["result"] == "submitted" and row["arm"] == "atc":
        coordination.update(trial.coordination())
        coordination["review_required"] = not (
            counts["atc"] and not counts["git"] and coordination.get("clean")
            and coordination.get("checkpoints") and coordination.get("tasks_checked")
            and coordination.get("workspace_checked"))
    row["coordination"] = coordination


def record(con, results, job, row):
    # Any interrupted write leaves a charged ledger entry. The operator can
    # compare the per-job record with the stream and private Codex rollouts.
    save(job / "result.json", row)
    results.write(json.dumps(row, allow_nan=False) + "\n")
    results.flush()
    os.fsync(results.fileno())
    ledger.finish(con, row)
    print(row["case"], row["pair"], row["arm"], row["result"], flush=True)


def run_one(con, results, host, folder, plan, frozen, cache, judge, identity, sessions, accepted):
    job = folder / "{case}-{pair}-{arm}".format(**identity)
    job.mkdir(mode=0o700, exist_ok=True)
    private(job, directory=True)
    if any(job.iterdir()):
        raise ValueError("Uncharged job directory contains unexpected data")
    row = dict(identity, trial=uuid.uuid4().hex, freeze=digest(frozen), result="invalid",
               grade=None, judge_seconds=0, review_seconds=0)
    with tempfile.TemporaryDirectory(prefix="team-") as temp:
        root = Path(temp)
        start = time.monotonic()
        case = row["case"]
        prepare(case, cache, root / "input", policy=frozen["judge"]["contracts"][case])
        row["fixture_seconds"] = time.monotonic() - start
        row["input_sha256"] = tree_hash(root / "input")
        if row["input_sha256"] != frozen["inputs"][case]:
            raise ValueError("Fixture changed after preflight")
        row["ordinal"] = ledger.start(con, row["trial"], frozen["plan"],
                                      case, row["pair"], row["arm"])
        print("Starting", row["ordinal"], case, row["pair"], row["arm"], flush=True)
        try:
            launch(host, frozen, root, job, row)
            no_session_reuse(row["receipt"], sessions)
            output = job / "submission"
            if output.exists():
                row["submission_sha256"] = tree_hash(output)
            if row["result"] == "submitted":
                start = time.monotonic()
                try:
                    row["result"] = grade(judge, frozen["judge"], job, output, row, accepted)
                finally:
                    row["judge_seconds"] = time.monotonic() - start
        except BaseException as exc:
            row.update(result="invalid", fault=type(exc).__name__)
            raise
        finally:
            record(con, results, job, row)
    return row["result"]


def resume(con, folder, frozen, plan, sessions):
    """Verify the ledger prefix under lock. Never hand an issued trial to a model again."""
    start = load(folder / "started.json")
    if start["freeze"] != digest(frozen) or frozen["plan"] != digest(plan):
        raise ValueError("Started study or immutable plan changed")
    events = ledger.attempts(con)[frozen["spent"]:]
    stream = folder / "results.jsonl"
    if stream.exists() and events and not events[-1]["result"]:
        private(stream)
        data = stream.read_bytes()
        if data and not data.endswith(b"\n") and data.count(b"\n") == len(events)-1:
            # Only the uncommitted tail of the final charge may be torn.
            # Archive those bytes before appending an explicit invalid row.
            position = data.rfind(b"\n") + 1
            sidecar = folder / f"partial-{events[-1]['trial']}.jsonl"
            if not sidecar.exists():
                with sidecar.open("xb") as saved:
                    saved.write(data[position:])
                    saved.flush()
                    os.fsync(saved.fileno())
            if sidecar.read_bytes() != data[position:]:
                raise ValueError("Conflicting interrupted journal data")
            with stream.open("r+b") as journal:
                journal.truncate(position)
                os.fsync(journal.fileno())
    records = list(rows(folder)) if stream.exists() else []
    if len(records) > len(events) or len(events) > plan["runs"]:
        raise ValueError("Unmatched ledger prefix")
    for i, charge in enumerate(events):
        identity = list(ordered(plan))[i]
        job = folder / "{case}-{pair}-{arm}".format(**identity)
        if (charge["plan"] != frozen["plan"] or charge["app"] != identity["case"]
                or charge["pair"] != identity["pair"] or charge["arm"] != identity["arm"]):
            raise ValueError("Prior launches do not belong to this frozen schedule")
        if i < len(records):
            row = records[i]
            if (not identity.items() <= row.items() or row["trial"] != charge["trial"]
                    or row["freeze"] != digest(frozen) or row["ordinal"] != charge["n"]
                    or row != load(job / "result.json")):
                raise ValueError("Prior row or launch changed")
            if charge["result"]:
                if charge["row_digest"] != digest(row):
                    raise ValueError("Prior ledger receipt changed")
            else:
                # The row was saved and synced before the controller died.
                ledger.finish(con, row)
        elif charge["result"] or i != len(events) - 1:
            raise ValueError("Missing finalized launch evidence")
        else:
            # A crash after the durable debit is always charged. Preserve
            # partial evidence separately and make no claim about its outcome.
            job.mkdir(mode=0o700, exist_ok=True)
            incomplete = job / "result.json"
            if incomplete.exists():
                incomplete.rename(job / ("unfinished-" + uuid.uuid4().hex + ".json"))
            row = dict(identity, trial=charge["trial"], ordinal=charge["n"],
                       result="invalid", fault="interrupted", freeze=digest(frozen))
            for path, key in (("usage", "reported_tokens"), ("receipt", "metered_tokens")):
                try:
                    amount = load(job / (path + ".json"))["tokens"]
                    if type(amount) is int:
                        row[key] = amount
                except (OSError, ValueError, KeyError, TypeError):
                    pass
            with stream.open("a") as out:
                record(con, out, job, row)
        if row["result"] != "invalid":
            if (load(job / "usage.json") != row["usage"]
                    or load(job / "receipt.json") != row["receipt"]
                    or tree_hash(job / "telemetry") != row["receipt"]["raw_sha256"]
                    or row.get("grade") is not None and load(job / "grade.json") != row["grade"]
                    or row.get("submission_sha256")
                    and tree_hash(job / "submission") != row["submission_sha256"]):
                raise ValueError("Prior attempt artifacts changed")
            no_session_reuse(row["receipt"], sessions)
    return len(events)


def execute(action, folder, plan, cache, judge, config_path, fingerprint, accepted, *, ordinal=None):
    manifest = folder / "freeze.json"
    started = folder / "started.json"
    if action == "preflight":
        if started.exists():
            raise ValueError("This study already started. Use run to resume the unspent suffix.")
        frozen, _ = preflight(folder, plan, cache, judge, config_path)
        if not manifest.exists():
            save(manifest, frozen)
        elif load(manifest) != frozen:
            raise ValueError("Preflight changed. Keep this freeze and create a fresh plan.")
        print("Preflight complete. No teams launched. Freeze", digest(frozen))
        return
    if action != "run" or not manifest.is_file():
        raise ValueError("Run preflight before launching a study")
    if plan.get("format") != 3:
        raise ValueError("Legacy plans are read-only")
    existing = load(manifest)
    charges = ledger.budget()
    spent = charges["spent"]
    prefix = spent - existing["spent"] if started.exists() else 0
    if (not 0 <= prefix <= plan["runs"]
            or prefix == plan["runs"] and charges["attempts"][-1]["result"]):
        raise ValueError("No chargeable suffix remains. Use audit or score.")
    recovering = bool(prefix and not charges["attempts"][-1]["result"])
    expected = spent if recovering else spent + 1
    if type(ordinal) is not int or ordinal != expected:
        raise ValueError(f"Expected global ordinal {expected}. No teams launched.")
    with ledger.exclusive(plan["runs"] - prefix, recover_plan=digest(plan)) as con:
        if ledger.attempts(con) != charges["attempts"]:
            raise ValueError("Cumulative ledger changed. No teams launched.")
        sessions = set()
        if started.exists() and resume(con, folder, existing, plan, sessions) != prefix:
            raise ValueError("Launch prefix changed since admission")
        if recovering:
            print("Ledger entry reconciled. No additional trials.")
            return ledger.attempts(con)[-1]["result"]
        frozen, host = preflight(folder, plan, cache, judge, config_path, prefix=prefix)
        if existing != frozen:
            raise ValueError("Preflight changed. No teams launched.")
        if not started.exists():
            save(started, dict(freeze=digest(frozen), at_ns=time.time_ns()))
        with (folder / "results.jsonl").open("a") as results:
            os.fchmod(results.fileno(), 0o600)
            identity = list(ordered(plan))[prefix]
            if (plan["files"] != fingerprint() or load(folder / "plan.json") != plan
                    or sha256(judge) != frozen["judge"]["executable"]
                    or any(frozen["host"][k] != v for k, v in host.pins().items())):
                raise ValueError("Inputs changed during the study. No further teams launched.")
            return run_one(con, results, host, folder, plan, frozen, cache, judge, identity,
                           sessions, accepted)


def rows(folder):
    with (folder / "results.jsonl").open() as results:
        for line in results:
            yield json.loads(line, object_pairs_hook=unique)


def audit(folder):
    """Incomplete accounting remains inspectable and never produces a win."""
    plan = load(folder / "plan.json")
    attempts = [record for record in ledger.budget()["attempts"] if record["plan"] == digest(plan)]
    summary = dict(scope="audit_only", attempts=attempts, planned=plan["runs"], results=[],
                   state="incomplete")
    if not attempts and not (folder / "started.json").exists():
        summary["state"] = "unstarted"
        return summary
    try:
        for row in rows(folder):
            brief = {k: row[k] for k in ("trial", "case", "pair", "arm", "result", "fault",
                     "seconds", "tokens", "cost_microusd", "review_seconds",
                     "metered_tokens", "reported_tokens", "contention_signals") if k in row}
            brief["matches_ledger"] = any(record["trial"] == row["trial"]
                                          and record["row_digest"] == digest(row)
                                          for record in attempts)
            summary["results"].append(brief)
        if len(summary["results"]) == plan["runs"]:
            summary["state"] = "all_attempts_recorded"
    except (OSError, ValueError, TypeError) as exc:
        summary["incomplete"] = type(exc).__name__
    return summary


def verified(folder, plan, accepted):
    """Bind every scored row to the original charge, artifacts and freeze."""
    frozen = load(folder / "freeze.json")
    start = load(folder / "started.json")
    if frozen["plan"] != digest(plan) or start["freeze"] != digest(frozen):
        raise ValueError("Freeze does not match the plan or launch")
    launches = ledger.budget()["attempts"]
    if plan.get("scope") == "diagnostic" and (
            frozen.get("prior_charges") != digest(launches[:frozen["spent"]])):
        raise ValueError("Prior charges changed since the diagnostic freeze")
    records = list(rows(folder))
    if len(records) != plan["runs"] or any(r.get("result") == "invalid" for r in records):
        raise ValueError("Incomplete study. Use audit to inspect all attempts.")
    sessions = set()
    for i, (identity, row) in enumerate(zip(ordered(plan), records, strict=True)):
        job = folder / "{case}-{pair}-{arm}".format(**identity)
        index = frozen["spent"] + i
        if (not identity.items() <= row.items() or row["ordinal"] != index + 1
                or index >= len(launches) or launches[index]["row_digest"] != digest(row)
                or launches[index]["plan"] != digest(plan) or launches[index]["result"] != row["result"]
                or launches[index]["app"] != row["case"] or launches[index]["arm"] != row["arm"]
                or launches[index]["pair"] != row["pair"]
                or launches[index]["trial"] != row["trial"] or row["freeze"] != digest(frozen)
                or row["input_sha256"] != frozen["inputs"][row["case"]]
                or load(job / "result.json") != row):
            raise ValueError("Unmatched launch or altered study evidence")
        if (row["tokens"] != metered(row, frozen["host"])
                or load(job / "usage.json") != row["usage"]
                or load(job / "receipt.json") != row["receipt"]
                or tree_hash(job / "telemetry") != row["receipt"]["raw_sha256"]):
            raise ValueError("Missing or inconsistent accounting")
        no_session_reuse(row["receipt"], sessions)
        if row.get("submission_sha256") and tree_hash(job / "submission") != row["submission_sha256"]:
            raise ValueError("Retained submission changed")
        if row["result"] == "ok" and row["grade"] is None:
            raise ValueError("A successful row needs an independent grade")
        if row["grade"] is not None:
            if (load(job / "grade.json") != row["grade"]
                    or row["grade"].get("freeze_sha256") != frozen["judge"]["freeze_sha256"]
                    or (row["result"] == "ok"
                        and row["grade"].get("submission_sha256") != row.get("submission_sha256"))
                    or accepted(row["grade"]) != (row["result"] == "ok")):
                raise ValueError("Changed or contradictory grading evidence")
    return records
