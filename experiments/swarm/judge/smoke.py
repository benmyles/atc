"""Check the four *target* build paths with tiny offline programs, never agents."""

import argparse
import json
from pathlib import Path
import shutil
import tempfile
import time

from .candidate import build, entry
from .cases import Case, Result
from .common import APPS, judge_dir, tree_hash
from .freeze import policy, target
from .policy import CACHES, OFFLINE, check_lock
from .runtime import invoke


SOURCES = {
    "gojq": {
        "Cargo.toml": """
[package]
name = "gojq"
version = "0.1.0"
edition = "2021"
[dependencies]
regex = "=1.10.6"
serde_json = "=1.0.128"
""",
        "src/main.rs": r"""
fn sample() -> bool {
    let v: String = serde_json::from_str("\"ok\"").unwrap();
    regex::Regex::new("^ok$").unwrap().is_match(&v)
}
fn main() { assert!(sample()); println!("ok"); }
#[test]
fn integration() { assert!(sample()); }
""",
    },
    "ripgrep": {
        "go.mod": "module example.local/smoke\ngo 1.23.0\n",
        "cmd/rg/main.go": '''package main
import "fmt"
func answer() string { return "ok" }
func main() { fmt.Println(answer()) }
''',
        "cmd/rg/main_test.go": '''package main
import "testing"
func TestOutput(t *testing.T) { if answer() != "ok" { t.Fatal("unexpected") } }
''',
    },
    "credo": {
        "package.json": json.dumps(dict(name="smoke", version="1.0.0",
                                        devDependencies={"@types/node": "22.13.9",
                                                         "typescript": "5.8.3"},
                                        scripts=dict(build="tsc", test="node --test test.cjs"))),
        "tsconfig.json": json.dumps(dict(compilerOptions=dict(outDir="dist", strict=True,
                                                             target="ES2022", module="Node16"))),
        "cli.ts": 'const message: string = "ok"; console.log(message);\n',
        "test.cjs": r"""const test = require('node:test');
test('smoke', () => {
  const cli = require('node:child_process').execFileSync(process.execPath, ['dist/cli.js']);
  require('node:assert/strict').equal(cli.toString(), 'ok\n');
});
""",
    },
    "commitlint": {
        "mix.exs": '''defmodule Smoke.MixProject do
  use Mix.Project
  def project, do: [app: :commitlint, version: "0.1.0", escript: [main_module: Smoke]]
end
''',
        "lib/smoke.ex": '''defmodule Smoke do
  def answer, do: "ok"
  def main(_), do: IO.puts(answer())
end
defmodule Commitlint do
  def lint(message, %{"rules" => %{"type-enum" => [level, "always", types]}}) do
    type = String.split(message, ":", parts: 2) |> hd()
    valid = type in types
    errors = if valid do
      []
    else
      [%{level: level, name: "type-enum", valid: false,
         message: "type must be one of [#{Enum.join(types, ", ")}]"}]
    end
    %{input: message, valid: valid, errors: errors, warnings: []}
  end
end
''',
        "test/test_helper.exs": "ExUnit.start()\n",
        "test/smoke_test.exs": '''defmodule SmokeTest do
  use ExUnit.Case
  test "output", do: assert(Smoke.answer() == "ok")
end
''',
    },
}


def smoke(root, app):
    box = target(root, app)
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        source, cache, logs = work / "source", work / "seed", work / "logs"
        for filename, data in SOURCES[app].items():
            file = source / filename
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_text(data)
        if app in ("gojq", "credo"):
            for name in CACHES[app]:
                shutil.copytree(box.image / "opt/offline" / name, cache / name, symlinks=True)
            argv = (["cargo", "generate-lockfile", "--offline"] if app == "gojq" else
                    ["npm", "install", "--offline", "--package-lock-only", "--ignore-scripts",
                     "--no-audit", "--no-fund"])
            generated = box.run(argv, cwd="/app", mounts=[(source, "/app", True),
                                                          (cache, "/work", True)],
                                env=OFFLINE[app], timeout=120)
            if generated.code:
                raise RuntimeError(f"Offline lock generation failed for {app}: {generated.stderr!r}")
        locked = check_lock(source, app, policy(root, app)["packages"])
        snapshot = tree_hash(source)
        grade = {}
        started = time.monotonic()
        try:
            built = build(app, box, source, work, logs, locked, grade)
        except Exception:
            # This command runs only the trusted, tiny examples above.
            for log in logs.glob("*.stderr"):
                print(log.name, log.read_text()[-3000:])
            raise
        if (not grade["clean_build"] or not grade["native_tests"] or tree_hash(source) != snapshot
                or invoke(box, entry(app), Case("demo", 1, ()), app=built) != Result(0, b"ok\n", b"")):
            raise ValueError("Unexpected native smoke result")
        return dict(smoke_only=True, app=app, packages=len(locked),
                    seconds=time.monotonic() - started, **grade)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("--app", choices=APPS, action="append")
    args = cli.parse_args()
    for name in args.app or APPS:
        print(json.dumps(smoke(judge_dir(), name)), flush=True)
