#!/usr/bin/env python3
"""Generate fresh inputs. Never run package managers or agents during preparation."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import tarfile
import tempfile
from urllib.request import urlopen

from judge.policy import CACHES, OUTPUTS

HERE = Path(__file__).resolve().parent
PROJECTS = json.loads((HERE / "projects.json").read_text())
APPS = json.loads((HERE / "apps.json").read_text())
CASES = tuple(APPS)
SMOKE = ("port", *PROJECTS)


def validate(path, spec):
    with path.open("rb") as stream:
        if hashlib.file_digest(stream, "sha256").hexdigest() != spec["sha256"]:
            raise ValueError(f"Unexpected archive digest for {spec['repository']}. "
                             "Check the upstream revision before changing the pin.")


def fetch(cache, projects=APPS):
    cache.mkdir(parents=True, exist_ok=True)
    for name, spec in projects.items():
        path = cache / f"{name}.tar.gz"
        if not path.exists():
            url = f"https://codeload.github.com/{spec['repository']}/tar.gz/{spec['commit']}"
            with tempfile.TemporaryDirectory(dir=cache) as tmp:
                candidate = Path(tmp) / "download"
                with urlopen(url, timeout=120) as remote, candidate.open("wb") as stream:
                    shutil.copyfileobj(remote, stream)
                validate(candidate, spec)
                candidate.rename(path)
        validate(path, spec)
        print(f"Verified {name} {spec['repository']} {spec['commit']}")


def port_task(root, spec):
    # A small example, generated parser or bulk test corpus cannot replace a port.
    files = [p for p in root.rglob("*") if p.is_file() and not p.is_symlink()
             and re.fullmatch(spec["pattern"], p.relative_to(root).as_posix())
             and p.relative_to(root).as_posix() not in spec["exclude"]
             and "_test." not in p.name and ".test." not in p.name
             and "test" not in p.relative_to(root).parts]
    size = (len(files), sum(len(p.read_bytes().splitlines()) for p in files))
    if size != (spec["files"], spec["lines"]) or size[0] < 30 or size[1] < 5000:
        raise ValueError(f"Unexpected source scope {size} for {spec['repository']}")
    if len(spec["contracts"]) != 8:
        raise ValueError("A scored app needs exactly eight behavior groups")
    tasks = "\n".join(f"- {text}" for text in spec["contracts"])
    tests = "\n".join(spec["tests"])
    extension = ("Match the pinned executable's exit status, stdout and stderr byte for "
                 "byte, including error locations and output order.")
    if spec["repository"] == APPS["ripgrep"]["repository"]:
        extension += (" For --json, object serialization and elapsed clock values may "
                      "differ. Preserve JSON Lines record order, byte offsets, all "
                      "counters and complete duration fields.")
    if spec["repository"] in (APPS["credo"]["repository"], APPS["commitlint"]["repository"]):
        from judge.linters_contract import CONTRACTS
        extension = CONTRACTS[spec["repository"]]
    return f"""# Port {spec['repository']} from {spec['source']} to {spec['target']}

{spec['goal']}

The complete upstream release {spec['release']} is in `reference/`. Read it as
the behavioral specification. Implement a new multi-file application in `port/`.
Keep the upstream source and notices intact. Submit only the contents of `port/`,
including source, license notices, a native build manifest, lockfiles where
applicable, automated tests and concise build and usage documentation.

## Required behavior

{tasks}

Support all eight groups through one executable. Organize substantial logic
across at least six subsystems and eight substantive implementation files
with explicit interfaces. Exercise at least three
cross-module scenarios and add tests for failures. Include no upstream binary,
wrapper, port of the entire application from elsewhere, or call to a substitute
implementation. Stay within the supplied offline dependency policy.

The evaluator builds the submitted project separately, without access to the
reference, and invokes `{spec['entry']}`. Its acceptance commands include

```sh
{tests}
```

{extension}
"""


def profile(name):
    """The same native acceptance commands are available to both arms."""
    tests = APPS[name]["tests"]
    # Each invocation gets a private copy of the read-only initial dependency
    # cache. A verification checkout cannot share a live writable installation.
    seed = " ".join(CACHES[name])
    setup = ("set -eu\n" +
             f"for d in {seed}; do\n"
             '  if [ ! -d "$HOME/$d" ]; then cp -R "/opt/offline/$d" "$HOME/$d"; fi\n'
             'done\n' +
             {"gojq": 'export CARGO_HOME="$HOME/cargo" CARGO_NET_OFFLINE=true',
              "ripgrep": ('export GOMODCACHE="$HOME/go" GOCACHE="$HOME/gocache" '
                          'GOPROXY=off GOSUMDB=off GOFLAGS=-mod=readonly GOTOOLCHAIN=local '
                          'GOWORK=off CGO_ENABLED=0'),
              "credo": 'export npm_config_cache="$HOME/npm" npm_config_offline=true',
              "commitlint": 'export HEX_HOME="$HOME/hex" MIX_HOME="$HOME/mix" HEX_OFFLINE=1'
              }[name] + "\ncd port\n")

    def command(lines):
        return "command = " + json.dumps(["sh", "-ec", setup + "\n".join(lines)]) + "\n"

    # Live commands share the team's writable caches. The runner sees a
    # separate HOME and reaches the same tools via a frozen PATH.
    quick = {"gojq": ["cargo", "check", "--locked"], "ripgrep": ["go", "test", "-run", "^$", "./..."],
             "credo": ["npm", "run", "build"],
             "commitlint": ["env", "MIX_ENV=test", "mix", "compile"]}[name]
    tools = {"gojq": ["cargo", "rustc", "cc"], "ripgrep": ["go"],
             "credo": ["node", "npm"], "commitlint": ["mix", "elixir", "erl"]}[name]
    env = {"gojq": ["CARGO_BUILD_JOBS"], "ripgrep": ["GOMAXPROCS", "GOROOT"],
           "credo": [], "commitlint": ["ERL_FLAGS"]}[name]
    config = ("lease_seconds = 7200\n\n[runner]\ntools = " + json.dumps(tools)
              + '\n\n[quick]\ncwd = "port"\ncommand = ' + json.dumps(quick) + "\n\n")
    if name == "credo":
        config += ("[prepare.node]\n" + command(tests[:1]) +
                   'inputs = ["port/package.json", "port/package-lock.json", "port/.npmrc"]\n'
                   'outputs = ["port/node_modules"]\n\n'
                   '[checks.all]\nprepare = ["node"]\n')
        tests = tests[1:]
    else:
        config += "[checks.all]\n"
    if name in ("gojq", "commitlint"):
        config += 'caches = ["port/' + OUTPUTS[name][0] + '"]\n'
    return config + "env = " + json.dumps(env) + "\n" + command(tests) + "timeout_seconds = 1800\n"


def prepare(name, cache, destination, pristine=False, policy=""):
    if destination.exists() or destination.is_symlink():
        raise FileExistsError(destination)
    if name == "port":
        if pristine:
            raise ValueError("The port uses the Python program as its reference.")
        shutil.copytree(HERE / "port", destination, ignore=shutil.ignore_patterns("__pycache__"))
        return
    spec = APPS[name] if name in APPS else PROJECTS[name]
    archive = cache / f"{name}.tar.gz"
    validate(archive, spec)
    destination.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=destination.parent) as tmp:
        with tarfile.open(archive, "r:gz") as bundle:
            bundle.extractall(tmp, filter="data")
        (root,) = Path(tmp).iterdir()
        if not root.is_dir() or not root.name.endswith(spec["commit"]) or (root / ".git").exists():
            raise ValueError("Expected a single pinned source tree without history")
        if name in APPS and not pristine:
            prompt = port_task(root, spec)
            bundle_dir = Path(tmp) / "workspace"
            bundle_dir.mkdir()
            root.rename(bundle_dir / "reference")
            (bundle_dir / "port").mkdir()
            (bundle_dir / "TASK.md").write_text(prompt + "\n" + policy)
            # Keep the unmodified reference, including upstream symlinks,
            # outside both arms' Git inputs and all detached verifications.
            ignored = "".join(f"/port/{path}\n" for path in OUTPUTS[name])
            (bundle_dir / ".gitignore").write_text("/reference/\n" + ignored)
            (bundle_dir / "atc.toml").write_text(profile(name))
            bundle_dir.rename(destination)
            return
        if not pristine:
            paths = []
            for change in spec["repairs"]:
                path = root / change["file"]
                lines = path.read_bytes().splitlines(keepends=True)
                first, last = change["first"], change["last"]
                if not (1 < first <= last < len(lines)):
                    raise ValueError(f"Invalid repair range for {path}")
                lines[first-1:last] = [(change["stub"] + "\n").encode()]
                path.write_bytes(b"".join(lines))
                paths.append(f"- {change['file']} ({change['name']})")
            prompt = "\n".join([
                "# Repair the three missing implementations", "", spec["task"], "",
                *paths, "", "Find ATC_REPAIR in these files. Match the existing APIs, "
                "edge cases and diagnostics. Preserve upstream tests, dependencies, "
                "configuration and public signatures. Add regression tests in new files. "
                "Work offline after setup. Do not retrieve source or historical solutions.",
                "", "The evaluator runs these commands after provisioning.", "",
                "```sh", *spec["test"], "```", ""
            ])
            (root / "TASK.md").write_text(prompt)
        root.rename(destination)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("case", choices=["fetch", "fetch-smoke", *CASES, *SMOKE])
    cli.add_argument("--cache", type=Path, required=True)
    cli.add_argument("--out", type=Path)
    cli.add_argument("--pristine", action="store_true")
    args = cli.parse_args()
    if args.case in {"fetch", "fetch-smoke"}:
        fetch(args.cache, APPS if args.case == "fetch" else PROJECTS)
    else:
        if args.out is None:
            cli.error("--out is required for preparation")
        prepare(args.case, args.cache, args.out, args.pristine)
