"""Build the pinned gojq and ripgrep references on Linux, outside the study.

From experiments/swarm run python3 -B -m judge.jqrg_provision --help.
Only dependency prefetch gets network access. Source trees are read-only.
"""

import argparse
import json
import os
from pathlib import Path
import shutil
import ssl
import subprocess
import tempfile

from fixtures import APPS, prepare
from .common import sha256


def query(*args):
    return subprocess.check_output(args, text=True, timeout=30).strip()


def sandbox(src, tools, work, command, *, online=False):
    # Expose a pristine source tree, fresh per-app workspace and system tools.
    # No home, host Git config, development tree, agent state or answer keys.
    args = ["bwrap", "--die-with-parent", "--new-session", "--unshare-all",
            "--unshare-user", "--disable-userns", "--clearenv", "--ro-bind", "/usr", "/usr",
            "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp",
            "--dir", "/tmp/home", "--ro-bind", str(src), "/src",
            "--ro-bind", str(tools), "/tools", "--bind", str(work), "/work",
            "--chdir", "/src"]
    for path in map(Path, ("/bin", "/lib", "/lib64")):
        if path.is_symlink():
            args.extend(["--symlink", os.readlink(path), str(path)])
        elif path.is_dir():
            args.extend(["--ro-bind", str(path), str(path)])
    env = dict(PATH="/tools/bin:/usr/bin", HOME="/tmp/home", LC_ALL="C",
               GOROOT="/tools", GOPATH="/work/go", GOCACHE="/work/gocache",
               CGO_ENABLED="0", GOTOOLCHAIN="local", GOMAXPROCS="3",
               GOPROXY="https://proxy.golang.org" if online else "off",
               CARGO_HOME="/work/cargo", CARGO_TARGET_DIR="/work/target",
               CARGO_BUILD_JOBS="3", GIT_TERMINAL_PROMPT="0")
    if online:
        # Registry access only for go mod download / cargo fetch. Both manifests
        # and all recorded module/crate checksums come from pinned archives.
        certs = Path(ssl.get_default_verify_paths().cafile or
                     "/etc/ssl/certs/ca-certificates.crt").resolve()
        if not certs.is_file():
            raise RuntimeError("Provisioning requires a system CA bundle")
        args.extend(["--share-net", "--ro-bind", "/etc/resolv.conf", "/etc/resolv.conf",
                     "--ro-bind", "/etc/hosts", "/etc/hosts",
                     "--ro-bind", str(certs), "/etc/roots.pem"])
        env.update(SSL_CERT_FILE="/etc/roots.pem", CARGO_HTTP_CAINFO="/etc/roots.pem")
    for key, value in env.items():
        args.extend(["--setenv", key, value])
    subprocess.run([*args, "--", *command], stdin=subprocess.DEVNULL,
                   timeout=1200, check=True)


def build(app, cache, out, tmp):
    src = tmp / "src"
    prepare(app, cache, src, pristine=True)
    work = tmp / "work"
    work.mkdir()
    if app == "gojq":
        tools = Path(query("go", "env", "GOROOT"))
        version = query("go", "version")
        locks = ["go.mod", "go.sum"]
        notices = ["LICENSE"]
        fetch = ["go", "mod", "download"]
        compile_cmd = ["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
                       "-o", "/work/gojq", "./cmd/gojq"]
        binary = work / "gojq"
    else:
        tools = Path(query("rustc", "--print", "sysroot"))
        version = query("rustc", "-vV") + "\n" + query("cargo", "--version")
        host = next(line.split()[1] for line in version.splitlines() if line.startswith("host:"))
        locks = ["Cargo.toml", "Cargo.lock"]
        notices = ["COPYING", "LICENSE-MIT", "UNLICENSE"]
        fetch = ["cargo", "fetch", "--locked", "--target", host]
        compile_cmd = ["cargo", "build", "--frozen", "--release", "--bin", "rg"]
        binary = work / "target" / "release" / "rg"
    sandbox(src, tools, work, fetch, online=True)
    sandbox(src, tools, work, compile_cmd)
    if binary.is_symlink() or not binary.is_file():
        raise ValueError(f"Missing built reference for {app}")
    # Keep the approved executable and notices separate from dependency caches.
    target = out / app
    shutil.copyfile(binary, target)
    target.chmod(0o500)
    licenses = out / "notices" / app
    licenses.mkdir(parents=True)
    for name in notices:
        shutil.copyfile(src / name, licenses / name)
    return dict(sha256=sha256(target), commit=APPS[app]["commit"],
                archive_sha256=APPS[app]["sha256"], toolchain=version,
                locks={name: sha256(src / name) for name in locks},
                notices={name: sha256(licenses / name) for name in notices},
                argv=["/app/" + binary.name],
                fetch=fetch, build=compile_cmd, sandbox=query("bwrap", "--version"))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True, help="verified archive cache")
    parser.add_argument("--out", type=Path, required=True, help="new private reference directory")
    args = parser.parse_args()
    out = args.out.resolve()
    out.mkdir(mode=0o700, parents=True)
    manifest = {}
    for app in ("gojq", "ripgrep"):
        with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
            manifest[app] = build(app, args.cache.resolve(), out, Path(tmp))
            print(f"{app} {manifest[app]['sha256']}", flush=True)
    (out / "jqrg.json").write_text(json.dumps(manifest, indent=2) + "\n")


if __name__ == "__main__":
    main()
