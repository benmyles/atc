"""Exercise ATC through the Codex command sandbox, entirely offline.

The host mounts images and runs the CLI without sign-in or model access.
The command permission profile can add reserved empty mount points that
are absent from the outer team filesystem. Test the actual editing path.
"""

import json
import os
from pathlib import Path
import shlex
import tempfile
import time
import unittest

from fixtures import CASES, prepare
from study_host import Host, Trial
from codex_team import submit
from test_study_linux import SMOKE


@unittest.skipUnless(all(os.environ.get(name) for name in
                         ("ATC_JUDGE_DIR", "STUDY_ATC", "STUDY_CACHE")),
                     "supply the offline toolchain images, archives and ATC executable")
class SandboxTests(unittest.TestCase):
    def setUp(self):
        self.host = Host(Path(os.environ["STUDY_ATC"]).resolve(strict=True))
        self.cache = Path(os.environ["STUDY_CACHE"])

    def fixture(self, name, cls=Trial, arm="atc"):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        prepare(name, self.cache, root / "input")
        trial = cls(self.host, root, arm, "offline", "", time.monotonic() + 180, name)
        trial.bootstrap()
        return trial

    def command(self, trial, *args, role="lead", expected=0):
        argv = ["sandbox", "-P", "trial", "--", "sh", "-c",
                '"$@" 2>&1; printf "\\n%d" "$?"', "sandbox", *args]
        output, code = trial.client(argv, role=role).rsplit("\n", 1)
        self.assertEqual(int(code), expected, f"{args[0]} failed: {output[:1200]}")
        return output

    def test_actual_claim_boundary(self):
        from continuation_host import Trial as ContinuationTrial
        self.assertIs(Trial, ContinuationTrial)
        for name in CASES:
            with self.subTest(app=name):
                trial = self.fixture(name)
                self.command(trial, "atc", "init", "--trust")
                self.command(trial, "atc", "task", "add", "work", "--owner", "W1")
                self.command(trial, "atc", "--as", "W1", "start", "1", role="W1")
                prefix = ["atc", "--as", "W1", "claim"]
                self.command(trial, *prefix, "port/file", "port/dir/source", role="W1")
                self.command(trial, "sh", "-ec",
                             "mkdir -p port/dir; echo test >port/file; echo code >port/dir/source",
                             role="W1")
                self.command(trial, "atc", "--as", "W1", "checkpoint", "-m", "edit", role="W1")
                # A real administrative path and an ordinary nested .git
                # directory must both remain unavailable to the worker.
                self.command(trial, *prefix, "port/.git/config", role="W1", expected=2)
                self.command(trial, "mkdir", "-p", "port/unrelated/.git", role="W1")
                self.command(trial, *prefix, "port/unrelated/config", role="W1", expected=2)
                self.assertEqual(trial.coordination()["checkpoints"], 1)

    def test_all_native_profiles_through_codex(self):
        for name in CASES:
            with self.subTest(app=name):
                trial = self.fixture(name)
                self.command(trial, "atc", "init", "--trust")
                self.command(trial, "atc", "task", "add", "work", "--owner", "W1")

                def worker(*args):
                    return self.command(trial, "atc", "--as", "W1", *args, role="W1")

                worker("start", "1")
                files = dict(SMOKE[name])
                paths = list(files)
                install = None
                if name == "gojq":
                    paths.append("Cargo.lock")
                    install = "cargo generate-lockfile --offline"
                if name == "credo":
                    paths.append("package-lock.json")
                    install = "npm install --offline --ignore-scripts --no-audit --no-fund"
                worker("claim", *("port/" + p for p in paths))
                script = ["cd port"]
                for path, data in files.items():
                    script.append("mkdir -p " + shlex.quote(str(Path(path).parent)))
                    script.append(f"printf %s {shlex.quote(data)} > {shlex.quote(path)}")
                if install:
                    script.append(install)
                self.command(trial, "sh", "-ec", "\n".join(script), role="W1")
                worker("quick")
                worker("checkpoint", "-m", "Native inputs")
                worker("done")
                for target in [["--task", "1"], ["--workspace", "--final"]]:
                    raw = self.command(trial, "atc", "check", "all", *target, "--wait", "--json")
                    self.assertTrue(json.loads(raw)["requests"][0]["receipt"]["result"]["valid"])
                output = trial.root / "submission"
                output.mkdir()
                self.assertTrue(trial.package(submit, trial.root / "input/port", output, name))
                self.assertTrue(all(not (output / p).exists() for p in
                                    (".agents", ".aws", ".codex", ".git")))
                audit = trial.coordination()
                self.assertTrue(audit["clean"])
                self.assertTrue(audit["workspace_checked"])
                self.assertEqual(audit["tasks_checked"], 1)

    def test_elixir_offline_build_roots_match_across_arms(self):
        for arm in ("control", "atc"):
            trial = self.fixture("commitlint", arm=arm)
            (trial.root / "audit").mkdir()
            for role in ("lead", "W1", "W2", "W3", "W4", "audit"):
                value = self.command(trial, "elixir", "-e",
                                     'IO.puts(System.fetch_env!("MIX_OS_CONCURRENCY_LOCK")'
                                     ' <> " " <> System.fetch_env!("MIX_BUILD_ROOT"))',
                                     role=role)
                expected = "lead" if role == "audit" else role
                self.assertEqual(value.strip(), "0 _build/" + expected)

    def test_same_offline_development_tools_on_both_arms(self):
        shell = r"""
            if command -v rg || command -v jq; then exit 1; fi
            printf 'first 2\nsecond 5\n' | grep '^second' | awk '{print $2}'
            printf 'same\nsame\n' | uniq | nl -ba
            for d in /workspace/port /home /work; do
                for path in .git .agents .aws .codex; do
                    test -d "$d/$path"
                    if touch "$d/$path/collision" 2>/dev/null; then exit 2; fi
                done
            done
            if test -e /session/auth.json; then exit 3; fi
        """
        for name in CASES:
            answers = []
            for arm in ("control", "atc"):
                with self.subTest(app=name, arm=arm):
                    trial = self.fixture(name, arm=arm)
                    value = self.command(trial, "sh", "-ec", shell, role="W3")
                    self.assertEqual(value.split(), ["5", "1", "same"])
                    answers.append(value)
            self.assertEqual(answers[0], answers[1])


if __name__ == "__main__":
    unittest.main()
