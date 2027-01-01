"""Expensive offline rehearsal of corpus creation, CLI preflight and invalidation.

No model, controller, private study seed, real reviewer or study result is used.
All synthetic approvals and seals exist only in a disposable directory.
"""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch

from . import freeze
from .common import APPS, HERE, judge_dir, load, save, sha256, tree_hash
from .smoke import smoke


def trial(root):
    with tempfile.TemporaryDirectory(prefix="judge-seal-test-") as tmp:
        temp = Path(tmp).resolve()
        data = temp / "fixtures"
        data.mkdir(mode=0o700)
        for name in APPS:
            (data / name).symlink_to(root / name)
        shutil.copy2(root / "policy.json", data / "policy.json")
        # Probe the bridge interface. It cannot approve any submission.
        bridge = data / "reviewer"
        bridge.write_text("#!/bin/sh\n[ \"$1\" = --preflight ] || exit 2\necho '{\"ready\":true}'\n")
        bridge.chmod(0o700)
        blocks = [dict(case=name, seed=i) for i, name in enumerate((*APPS, "ripgrep"), 1)]
        save(temp / "synthetic.json", dict(blocks=blocks))
        samples = [88339735, 88339735, 88339735, 88339735, 168923]
        started = time.monotonic()
        with patch.object(freeze.secrets, "randbits", side_effect=samples) as seeds:
            freeze.freeze(data, temp / "synthetic.json")
            if seeds.call_count != len(blocks):
                raise ValueError("Expected one independent case series per pair")
        env = dict(PATH="/usr/bin:/bin", ATC_JUDGE_DIR=str(data), LANG="C.UTF-8")

        def call(expected, *args):
            process = subprocess.run([HERE / "grade.py", *args], cwd=temp, env=env,
                                     capture_output=True, text=True, timeout=300)
            if process.returncode != expected:
                raise RuntimeError(f"Unexpected judge exit {process.returncode}: {process.stderr}")
            return process.stdout

        info = json.loads(call(0, "--preflight"))
        if info["ready"] is not True or info["cases"]["ripgrep"] != ["2", "5"]:
            raise ValueError("Bad repeated pair")
        env["ATC_JUDGE_FREEZE_SHA256"] = info["freeze_sha256"]
        for name in APPS:
            if not call(0, "--contract", name).strip():
                raise ValueError("Missing public package policy")
        (temp / "empty").mkdir()
        call(1, "gojq", "1", "empty", "rejected.json")
        grade = load(temp / "rejected.json")
        evidence = data / "evidence" / grade["evidence_id"]
        if grade["clean_build"] or not grade.get("reason") or tree_hash(evidence) != grade["evidence_sha256"]:
            raise ValueError("Rejected grade lacks evidence")
        rows = []
        for block, public_test_seed in zip(blocks, samples, strict=True):
            name = block["case"]
            file = data / "frozen" / f"{name}-{block['seed']}.json"
            record = load(file)
            rows.append(dict(case=name, rehearsal_seed=public_test_seed, groups=8,
                             reference_cases=len(record["entries"]),
                             replay_matches=sum(r["passed"] for r in record["reference_replay"]),
                             faulty_matches=sum(r["passed"] for r in record["faulty_replay"]),
                             replay_seconds=sum(r["seconds"] for r in record["reference_replay"])))
        # Drift must stop grading even when all the original controls passed.
        file.write_bytes(b"test change")
        call(2, "--preflight")
        install = load(data / "frozen/catalog.json")["installation"]
        install["files"].pop("reviewer")
        return dict(offline_rehearsal_only=True, live_teams=0, isolated_reference=rows,
                    elapsed_seconds=time.monotonic() - started,
                    synthetic_grade_rejected=True, tampered_corpus_refused=True,
                    judge_inputs=install, manifests={app: load(root / app / "build.json")
                                                   for app in APPS},
                    policy_sha256=sha256(root / "policy.json"),
                    native_smoke=[smoke(root, app) for app in APPS])


@unittest.skipUnless(os.environ.get("ATC_JUDGE_REHEARSAL_OUT"), "opt-in full corpus rehearsal")
class Rehearsal(unittest.TestCase):
    def test_evaluator(self):
        report = trial(judge_dir())
        output = Path(os.environ["ATC_JUDGE_REHEARSAL_OUT"])
        save(output, report)
        for row in report["isolated_reference"]:
            print(json.dumps(row))
