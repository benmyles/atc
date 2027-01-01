"""Offline Linux deployment rehearsal. No live inference or ledger writes."""

import contextlib
import json
import os
from pathlib import Path
import shlex
import tempfile
import time
import tomllib
import unittest

from codex_team import command, parse_events, submit
from fixtures import CASES, prepare
from judge.common import judge_dir
from judge.freeze import VERSIONS, target
from study_host import NAMES, Trial, client_tools
from study_meter import Meter


SMOKE = {
    "gojq": {
        "Cargo.toml": '[package]\nname="gojq"\nversion="0.1.0"\nedition="2021"\n',
        "src/main.rs": 'fn main() {}\n#[test] fn smoke(){ assert_eq!(2+2,4); }\n',
    },
    "ripgrep": {
        "go.mod": "module example.test/smoke\n\ngo 1.23\n",
        "cmd/rg/main.go": "package main\nfunc main() {}\n",
        "cmd/rg/main_test.go": 'package main\nimport "testing"\nfunc TestSmoke(t *testing.T) {}\n',
    },
    "credo": {
        "package.json": json.dumps(dict(name="smoke", version="1.0.0",
            scripts=dict(build="tsc --skipLibCheck --outDir dist cli.ts", test="node dist/cli.js"),
            devDependencies=dict(typescript="5.8.3"))),
        "cli.ts": "const success: boolean = true; if (!success) throw Error('smoke');\n",
    },
    "commitlint": {
        "mix.exs": """
defmodule Smoke.MixProject do
  use Mix.Project
  def project, do: [app: :commitlint, version: "0.1.0", escript: [main_module: Smoke]]
end
""",
        "lib/smoke.ex": "defmodule Smoke do\n  def main(_), do: :ok\nend\n",
        "test/test_helper.exs": "ExUnit.start()\n",
        "test/smoke_test.exs": """
defmodule SmokeTest do
  use ExUnit.Case
  test "smoke", do: assert(Smoke.main([]) == :ok)
end
""",
    },
}


def write_smoke(trial):
    port = trial.root / "input/port"
    for name, data in SMOKE[trial.app].items():
        file = port / name
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(data)
    setup = {"gojq": "cargo generate-lockfile --offline",
             "credo": "npm install --offline --ignore-scripts --no-audit --no-fund"}
    if trial.app in setup:
        trial.exec(["sh", "-ec", "cd port\n" + setup[trial.app]])


@unittest.skipUnless(os.environ.get("ATC_JUDGE_DIR") and os.environ.get("STUDY_CACHE"),
                     "provide ATC_JUDGE_DIR target images and pinned STUDY_CACHE")
class DeploymentTests(unittest.TestCase):
    def setUp(self):
        context = contextlib.ExitStack()
        self.addCleanup(context.close)
        self.workspace = Path(context.enter_context(tempfile.TemporaryDirectory()))
        self.clients = client_tools()
        self.targets = {app: target(judge_dir(), app) for app in CASES}

    def trial(self, app, arm="control"):
        root = self.workspace / app / arm
        root.mkdir(parents=True)
        prepare(app, Path(os.environ["STUDY_CACHE"]), root / "input")
        trial = Trial(self, root, arm, "offline", "", time.monotonic() + 120, app)
        trial.bootstrap()
        return trial

    def test_all_workloads_have_matching_read_only_sources_and_offline_caches(self):
        for app in CASES:
            with self.subTest(app=app):
                trial = self.trial(app)
                self.assertEqual(trial.exec(["git", "status", "--porcelain"]), "")
                self.assertEqual(trial.exec(["git", "ls-files"]).splitlines(),
                                 [".gitignore", "TASK.md", "atc.toml"])
                for command in VERSIONS[app]:
                    self.assertTrue(trial.exec(command).strip())
                trial.exec(["sh", "-ec", """
                    if command -v atc; then exit 1; fi
                    test -z "$ATC_STATE_DIR"
                    test ! -e /state
                    if touch reference/change; then exit 1; fi
                    if touch TASK.md; then exit 1; fi
                    touch port/example
                    git add port/example
                    git commit -qm example
                    test ! -e /session
                    test -n "$(ls /work)"
                """])
                trial.exec(["sh", "-ec", "test ! -e /session; test -f port/example"], role="W1")
                trial.probe_access()

    def test_airgapped_cli_and_resumed_metering(self):
        trial = self.trial("ripgrep")
        (trial.root / "lead/probe").write_text("private")
        trial.meter = Meter(trial.root, trial.root / "traces", "fixture", "control",
                            provider="fixture")
        source = trial.root / "input/port/probe.py"
        source.write_bytes(Path(__file__).with_name("offline_codex.py").read_bytes())
        thread = None
        for index in (0, 5, 10, 15):
            args = command("lead", "/workspace", thread)
            lines = trial.events(["python3", "-IB", "/workspace/port/probe.py", *args[2:]],
                                 client=True, index=index)
            with contextlib.closing(lines):
                message, record = parse_events(lines, "lead", thread)
            self.assertEqual(message, "fixture")
            trial.meter.reconcile(index, record)
            thread = record["thread"]
            self.assertEqual([record["input_tokens"], record["output_tokens"]], [240, 60])
        self.assertEqual(trial.meter.finish()["tokens"], 1200)
        self.assertTrue((trial.root / "input/port/tested").exists())

    def test_public_recipes_offline_with_native_smoke_programs(self):
        for app in CASES:
            with self.subTest(app=app):
                trial = self.trial(app)
                source = trial.root / "input"
                write_smoke(trial)
                config = tomllib.loads((source / "atc.toml").read_text())
                trial.exec(["sh", "-ec", "cd port\n" + shlex.join(config["quick"]["command"])])
                for step in config.get("prepare", {}).values():
                    trial.exec(step["command"])
                trial.exec(config["checks"]["all"]["command"])
                output = trial.root / "sanitized"
                output.mkdir()
                self.assertTrue(trial.package(submit, source / "port", output, app))
                self.assertFalse(set(NAMES).intersection(p.name for p in output.iterdir()))
                names = {p.relative_to(output).as_posix() for p in output.rglob("*") if p.is_file()}
                expected = set(SMOKE[app])
                if app == "gojq":
                    expected.add("Cargo.lock")
                if app == "credo":
                    expected.add("package-lock.json")
                self.assertEqual(names, expected)

    @unittest.skipUnless(os.environ.get("STUDY_ATC"), "supply STUDY_ATC for the real build")
    def test_matching_initial_commits_and_real_atc(self):
        self.atc = Path(os.environ["STUDY_ATC"]).resolve(strict=True)
        for app in CASES:
            with self.subTest(app=app):
                control = self.trial(app)
                treatment = self.trial(app, "atc")
                self.assertEqual(control.exec(["git", "rev-parse", "HEAD"]),
                                 treatment.exec(["git", "rev-parse", "HEAD"]))
                treatment.exec(["atc", "init", "--trust"])
                treatment.exec(["atc", "doctor", "--json"])
                treatment.exec(["atc", "task", "add", "test", "--owner", "W1",
                                "--goal", "offline rehearsal"])
                treatment.exec(["atc", "--as", "W1", "start", "1"], role="W1")
                treatment.exec(["atc", "--as", "W1", "claim", "port/example"], role="W1")
                treatment.exec(["sh", "-ec", "echo hello > port/example"], role="W1")
                treatment.exec(["atc", "--as", "W1", "checkpoint", "-m", "offline"], role="W1")
                treatment.exec(["atc", "status", "--json"])

    @unittest.skipUnless(os.environ.get("STUDY_ATC"), "supply STUDY_ATC for the real build")
    def test_real_task_and_workspace_profiles(self):
        self.atc = Path(os.environ["STUDY_ATC"]).resolve(strict=True)
        for app in CASES:
            with self.subTest(app=app):
                trial = self.trial(app, "atc")
                trial.exec(["atc", "init", "--trust"])
                trial.exec(["atc", "task", "add", "smoke", "--owner", "W1",
                            "--goal", "Exercise the public recipes"])

                def worker(*args):
                    return trial.exec(["atc", "--as", "W1", *args], role="W1")

                worker("start", "1")
                paths = list(SMOKE[app])
                if app == "gojq":
                    paths.append("Cargo.lock")
                if app == "credo":
                    paths.append("package-lock.json")
                worker("claim", *("port/" + path for path in paths))
                write_smoke(trial)
                worker("quick")
                worker("checkpoint", "-m", "Native profile inputs")
                worker("done")
                # Compare receipts in the environment that actually made
                # them, including the Codex command PATH and Mix settings.
                for flags in (["--task", "1"], ["--workspace", "--final"]):
                    report = trial.client(["sandbox", "-P", "trial", "--", "atc", "check",
                                           "all", *flags, "--wait", "--json"])
                    self.assertTrue(json.loads(report)["requests"][0]["receipt"]["result"]["valid"])
                audit = trial.coordination()
                self.assertTrue(audit["clean"])
                self.assertTrue(audit["workspace_checked"])
                self.assertEqual(audit["tasks_checked"], 1)


if __name__ == "__main__":
    unittest.main()
