"""The public package contract and the corresponding lock and graph checks."""

import json
from pathlib import Path
import re
import tomllib

from .common import Reject, load


MANIFESTS = {"gojq": ("Cargo.toml", "Cargo.lock"), "ripgrep": ("go.mod",),
             "credo": ("package.json", "package-lock.json"), "commitlint": ("mix.exs",)}
OUTPUTS = {"gojq": ("target",), "ripgrep": ("bin",), "credo": ("dist", "node_modules"),
           "commitlint": ("_build", "deps", "commitlint")}
CACHES = {"gojq": ("cargo",), "ripgrep": ("go",), "credo": ("npm",),
          "commitlint": ("hex", "mix")}
OFFLINE = {
    "gojq": dict(CARGO_HOME="/work/cargo", CARGO_NET_OFFLINE="true"),
    "ripgrep": dict(GOMODCACHE="/work/go", GOCACHE="/work/gocache", GOPROXY="off",
                    GOSUMDB="off", GOFLAGS="-mod=readonly", GOTOOLCHAIN="local",
                    GOWORK="off", CGO_ENABLED="0"),
    "credo": dict(npm_config_cache="/work/npm", npm_config_offline="true"),
    "commitlint": dict(HEX_HOME="/work/hex", MIX_HOME="/work/mix", HEX_OFFLINE="1"),
}


def contract(app, policy):
    locks = "\n".join(f"- {key}  {value}" for key, value in sorted(policy["packages"].items()))
    if not locks:
        locks = "No external packages are approved. Use the supplied standard library."
    return f"""## Offline package and acceptance policy

{policy['tools']}

The following external packages are available in the frozen offline cache.
Include all required lockfiles. Use only the listed versions and checksums.
Transitive and test dependencies are subject to the same checks.

{locks}

Include a README, license notices and {', '.join(MANIFESTS[app])}. Use regular
files. Exclude linked files, vendored sources, compiled executables, Git
metadata and build output ({', '.join(OUTPUTS[app])}). The evaluator runs the
native acceptance commands on a fresh copy with read-only source inputs.
Use native test sources and produce a positive test transcript. Node projects
can use node:test, TAP or a custom runner that reports a passing count such
as "3 tests passed" after successful assertions. Provide identifiable tests
or scenario names in source for independent review.
Only the named build outputs may be created in the project. Generated,
test-only, empty and vendored files do not count as implementation files.
Keep the submission under 128 MiB and 10,000 entries and use UTF-8 paths
of at most 1,024 characters and 64 components. Each test invocation allows
15 seconds and 4 MiB per output stream. Native build steps each allow
10 minutes and 32 MiB per output stream.
The private evaluator compares outputs and exit status on at least 100 cases.
Independent reviewers check the dependency graph, scope, six real subsystems,
eight substantive implementation files and three cross-module test scenarios.
"""


def check_lock(root, app, allowed):
    """Return the exact subset used. Reject non-registry or unapproved packages."""
    used = {}

    def add(key, checksum):
        if not checksum or checksum != allowed.get(key):
            raise Reject("Unapproved package version or checksum")
        used[key] = checksum

    try:
        if app == "gojq":
            with (root / "Cargo.lock").open("rb") as lock:
                entries = tomllib.load(lock)["package"]
            if not entries:
                raise Reject("Empty Cargo lock")
            for item in entries:
                if "source" in item:
                    if item["source"] != "registry+https://github.com/rust-lang/crates.io-index":
                        raise Reject("Unexpected Cargo source")
                    add(item["name"] + "@" + item["version"], item["checksum"])
        elif app == "ripgrep":
            if (root / "go.sum").exists():
                for row in (root / "go.sum").read_text().splitlines():
                    name, version, checksum = row.split()
                    add(name + "@" + version, checksum)
        elif app == "credo":
            policy = load(root / "package.json")
            if not all(policy["scripts"].get(step) for step in ("test", "build")):
                raise Reject("Missing npm build or test command")
            lock = load(root / "package-lock.json")
            if lock["lockfileVersion"] not in (2, 3) or "" not in lock["packages"]:
                raise Reject("Expected a current npm lock")
            for path, item in lock["packages"].items():
                if path:
                    if (not path.startswith("node_modules/") or item.get("link")
                            or not item["resolved"].startswith("https://registry.npmjs.org/")):
                        raise Reject("Unexpected npm package source")
                    name = path.rsplit("node_modules/", 1)[-1]
                    if name != item.get("name", name):
                        raise Reject("Unexpected npm package alias")
                    add(name + "@" + item["version"], item["integrity"])
        elif app == "commitlint" and (root / "mix.lock").exists():
            # Mix writes a map of one Hex tuple per line. Never evaluate it here.
            body = (root / "mix.lock").read_text().strip()
            if not body.startswith("%{") or not body.endswith("}"):
                raise Reject("Expected Hex locks")
            for row in body[2:-1].strip().splitlines():
                item = re.fullmatch(
                    r'"([\w-]+)":\s*\{:hex,\s*:\1,\s*"([^"]+)",\s*"[0-9a-f]{64}",'
                    r'.*,\s*"hexpm",\s*"([0-9a-f]{64})"\},?', row.strip())
                if not item:
                    raise Reject("Unsupported Mix lock")
                add(item[1] + "@" + item[2], item[3])
    except (KeyError, ValueError, TypeError, AttributeError, RecursionError) as exc:
        raise Reject("Malformed dependency manifest or lock") from exc
    return used


def go_packages(raw):
    decoder = json.JSONDecoder()
    text = raw.decode()
    i = 0
    while i < len(text):
        if text[i].isspace():
            i += 1
            continue
        value, i = decoder.raw_decode(text, i)
        yield value


def check_graph(app, raw, locked):
    """Check the native resolved graph, including packages used only by tests."""
    try:
        if app == "gojq":
            packages = json.loads(raw)["packages"]
            for item in packages:
                if item["source"] is None:
                    if not Path(item["manifest_path"]).is_relative_to("/app"):
                        raise Reject("Unexpected Cargo path dependency")
                elif (item["name"] + "@" + item["version"]) not in locked:
                    raise Reject("Unlocked Cargo graph")
        elif app == "ripgrep":
            packages = list(go_packages(raw))
            for pkg in packages:
                item = pkg.get("Module")
                if item is None:
                    continue  # Standard library or Go-generated test main.
                if "Replace" in item:
                    raise Reject("Go module replacement")
                if item.get("Main"):
                    if item["Dir"] != "/app":
                        raise Reject("Unexpected Go module")
                else:
                    key = item["Path"] + "@" + item["Version"]
                    if key not in locked or item["Sum"] != locked[key]:
                        raise Reject("Unlocked Go module")
        elif app == "credo":
            packages = [json.loads(raw)]
            for parent in packages:
                if parent.get("problems"):
                    raise Reject("Dependency tree has problems")
                for name, item in parent.get("dependencies", {}).items():
                    if not item:  # npm ls also reports uninstalled optional dependencies.
                        continue
                    if name + "@" + item["version"] not in locked:
                        raise Reject("Unexpected installed npm dependency")
                    packages.append(item)
        else:
            packages = raw.decode().splitlines()
            for row in packages[1:]:
                item = re.match(r"^\s*[|+\x60-]+\s+([\w-]+)\s+", row)
                if (not item or "(Hex package)" not in row
                        or not any(key.startswith(item[1] + "@") for key in locked)):
                    raise Reject("Unexpected Mix dependency")
        if not packages:
            raise Reject("Missing dependency graph")
    except (ValueError, TypeError, KeyError, AttributeError, RecursionError) as exc:
        raise Reject("Invalid native dependency graph") from exc
