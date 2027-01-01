"""Build fresh, isolated Credo and commitlint reference programs on Linux.

Run from experiments/swarm with the approved toolchains on PATH. Registry
access is limited to dependency prefetch. Neither compilation nor evaluation
requires network access. The output directory must be new and private.
"""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import ssl
import subprocess
import tarfile
import tempfile
from urllib.request import urlopen

from fixtures import APPS, prepare
from .common import HERE, sha256, tree_hash


YARN_URL = "https://registry.npmjs.org/yarn/-/yarn-1.22.22.tgz"
YARN_SHA512 = base64.b64decode(
    "prL3kGtyG7o9Z9Sv8IPfBNrWTDmXB4Qbes8A9rEzt6wkJV8mUvoirjU0Mp3GGAU06Y0XQyA3/2/RQFVuK7MTfg=="
).hex()


def download(url, expected, dest):
    with urlopen(url, timeout=90) as response, dest.open("xb") as out:
        shutil.copyfileobj(response, out)
    with dest.open("rb") as data:
        if hashlib.file_digest(data, "sha512").hexdigest() != expected:
            raise ValueError(f"Package manager checksum mismatch for {url}")


def tool(name):
    exe = shutil.which(name)
    if not exe:
        raise ValueError(f"{name} is required on PATH")
    # Both provisioners mount the installation root. A shell shim can point
    # at a version manager in the user's home instead of a runtime directory.
    binary = Path(exe).resolve()
    root = binary.parent.parent
    marker = {"node": "lib/node_modules/npm/package.json",
              "erl": "erts-*/bin/beam.smp",
              "elixir": "lib/elixir/ebin/Elixir.Kernel.beam"}[name]
    if (binary.name != name or binary.parent.name != "bin"
            or not any(path.is_file() for path in root.glob(marker))):
        raise ValueError(f"Prepend the dedicated {name} installation's bin directory to PATH")
    return binary


def notices(root, dest):
    for source in root.iterdir():
        if (source.name.lower().split(".")[0] in {"license", "copying", "notice"}
                and not source.is_symlink() and source.is_file()):
            dest.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, dest / source.name)


def sandbox(work, tools, command, *, online=False, capture=False):
    args = ["bwrap", "--die-with-parent", "--new-session", "--unshare-all",
            "--unshare-user", "--disable-userns", "--clearenv",
            "--ro-bind", "/usr", "/usr", "--proc", "/proc", "--dev", "/dev",
            "--tmpfs", "/tmp", "--dir", "/tmp/home", "--bind", str(work), "/work",
            "--chdir", "/work/src"]
    for path in map(Path, ("/bin", "/lib", "/lib64")):
        if path.is_symlink():
            args.extend(["--symlink", os.readlink(path), str(path)])
        elif path.is_dir():
            args.extend(["--ro-bind", str(path), str(path)])
    for name, path in tools.items():
        args.extend(["--ro-bind", str(path), "/tools/" + name])
    env = dict(PATH=":".join([*(f"/tools/{n}/bin" for n in tools), "/usr/bin", "/bin"]),
               HOME="/tmp/home", LANG="C.UTF-8", LC_ALL="C.UTF-8", TZ="UTC",
               MIX_ENV="prod", ERL_FLAGS="+S 2:2", MIX_HOME="/work/mix",
               HEX_HOME="/work/hex", HEX_OFFLINE="0" if online else "1",
               YARN_CACHE_FOLDER="/work/yarn-cache", NODE_OPTIONS="--max-old-space-size=1600",
               GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL="/dev/null",
               GIT_TERMINAL_PROMPT="0")
    if online:
        ca = Path(ssl.get_default_verify_paths().cafile or
                  "/etc/ssl/certs/ca-certificates.crt").resolve(strict=True)
        args.extend(["--share-net", "--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
                     "--ro-bind", "/etc/hosts", "/etc/hosts",
                     "--ro-bind", str(ca), "/etc/roots.pem"])
        env.update(HEX_CACERTS_PATH="/etc/roots.pem", SSL_CERT_FILE="/etc/roots.pem",
                   NODE_EXTRA_CA_CERTS="/etc/roots.pem")
    for key, value in env.items():
        args.extend(["--setenv", key, value])
    result = subprocess.run([*args, "--", *command], stdin=subprocess.DEVNULL,
                            stdout=subprocess.PIPE if capture else None, text=True,
                            check=True, timeout=1200)
    return result.stdout.strip() if capture else None


def build_credo(work, dest):
    otp = tool("erl").parent.parent
    tools = {"otp": otp, "elixir": tool("elixir").parent.parent}
    version = sandbox(work, tools, ["mix", "--version"], capture=True)
    # Mix verifies the signed registry and selects an OTP-compatible build.
    sandbox(work, tools, ["mix", "local.hex", "2.8.0", "--force"], online=True)
    fetch = ["mix", "deps.get", "--only", "prod", "--check-locked"]
    build = ["mix", "escript.build"]
    sandbox(work, tools, fetch, online=True)
    sandbox(work, tools, build)
    shutil.copytree(otp, dest / "otp", symlinks=True)
    shutil.copy2(work / "src/credo", dest / "credo")
    shutil.copy2(work / "src/LICENSE", dest / "LICENSE")
    notices(tools["elixir"], dest / "notices/elixir")
    for dep in (work / "src/deps").iterdir():
        if dep.is_dir() and not dep.is_symlink():
            notices(dep, dest / "notices" / dep.name)
    (dest / "run").write_text(
        '#!/bin/sh\nexport PATH="/app/otp/bin:$PATH" ERL_FLAGS="+S 2:2"\n'
        'exec /app/otp/bin/escript /app/credo "$@"\n')
    return dict(version=version, manager="hex-2.8.0", manager_hash=tree_hash(work / "mix/archives"),
                fetch=fetch, build=build)


def build_commitlint(work, dest):
    node = tool("node")
    tools = {"node": node.parent.parent}
    version = sandbox(work, tools, ["node", "--version"], capture=True)
    download(YARN_URL, YARN_SHA512, work / "yarn.tgz")
    with tarfile.open(work / "yarn.tgz", "r:gz") as bundle:
        bundle.extractall(work, filter="data")
    fetch = ["node", "/work/package/bin/yarn.js", "install", "--non-interactive",
             "--frozen-lockfile", "--ignore-scripts", "--network-concurrency", "4"]
    build = ["node", "node_modules/typescript/bin/tsc", "-b"]
    sandbox(work, tools, fetch, online=True)
    sandbox(work, tools, build)
    # Keep only the production install in the reference image.
    sandbox(work, tools, [*fetch, "--offline", "--production=true"])
    shutil.copy2(node, dest / "node")
    notices(tools["node"], dest / "notices/node")
    src = work / "src"
    for name in ("node_modules", "@commitlint", "@alias", "@packages"):
        (src / name).rename(dest / name)
    for name in ("license.md", "package.json", "yarn.lock"):
        shutil.copy2(src / name, dest / name)
    shutil.copy2(HERE / "linters_reference.mjs", dest / "linters_reference.mjs")
    (dest / "run").write_text(
        '#!/bin/sh\nexport NO_COLOR=1\nexec /app/node /app/linters_reference.mjs "$@"\n')
    return dict(version=version, manager=YARN_URL, sha512=YARN_SHA512, fetch=fetch,
                build=build, adapter_sha256=sha256(dest / "linters_reference.mjs"))


def provision(app, cache, out):
    dest = out / app
    dest.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
        work = Path(tmp)
        src = work / "src"
        prepare(app, cache, src, pristine=True)
        lock = "mix.lock" if app == "credo" else "yarn.lock"
        before = {file.relative_to(src): sha256(file) for file in src.rglob("*")
                  if file.is_file() and not file.is_symlink()}
        build = build_credo if app == "credo" else build_commitlint
        record = build(work, dest)
        for rel, expected in before.items():
            path = src / rel if (src / rel).exists() else dest / rel
            if path.is_symlink() or sha256(path) != expected:
                raise ValueError(f"Build modified original {app} source {rel}")
        (dest / "run").chmod(0o500)
        record.update(archive_sha256=APPS[app]["sha256"], commit=APPS[app]["commit"],
                      lock_sha256=before[Path(lock)], tree_sha256=tree_hash(dest),
                      sha256=sha256(dest / "run"), argv=["/app/run"])
        return record


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--app", choices=("credo", "commitlint"), action="append")
    args = parser.parse_args()
    out = args.out.resolve()
    out.mkdir(mode=0o700, parents=True)
    records = {}
    for app in args.app or ("credo", "commitlint"):
        records[app] = provision(app, args.cache.resolve(), out)
        print(app, records[app]["tree_sha256"], flush=True)
    (out / "linters.json").write_text(json.dumps(records, indent=2) + "\n")


if __name__ == "__main__":
    main()
