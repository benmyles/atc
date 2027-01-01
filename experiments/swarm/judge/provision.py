"""Assemble isolated reference and native target images on Fedora x86-64.

Run once before a study. Only package prefetch enables networking. Package
versions and digests come from the already pinned release archives.
"""

import argparse
import os
from pathlib import Path
import re
import shutil
import sysconfig
import tempfile
import tomllib

from fixtures import prepare
from . import image, jqrg_provision, linters_provision
from .common import APPS, load, save, sha256, tree_hash
from .freeze import REFERENCE, VERSIONS, reference
from .policy import CACHES, check_lock
from .runtime import Box


def otp_libraries(otp):
    return [next(otp.glob("erts-*/bin/beam.smp")),
            next(otp.glob("lib/crypto-*/priv/lib/crypto.so"))]


def assemble_reference(app, folder, sources):
    jqrg = app in ("gojq", "ripgrep")
    manifest = load(sources / ("jqrg.json" if jqrg else "linters.json"))[app]
    src = sources / app
    if jqrg:
        if sha256(src) != manifest["sha256"]:
            raise ValueError("Reference binary changed")
        notices = sources / "notices" / app
        for file, expected in manifest["notices"].items():
            if sha256(notices / file) != expected:
                raise ValueError("Reference notice changed")
        copies = [(src, REFERENCE[app][0]), (notices, "/notices")]
        libs = [src]
    else:
        if tree_hash(src) != manifest["tree_sha256"]:
            raise ValueError("Reference files changed")
        copies = [(src, "/app")]
        libs = otp_libraries(src / "otp") if app == "credo" else [src / "node"]
    image.build(folder / "reference", copies=copies, libs=libs)
    save(folder / "build.json", manifest)
    reference(folder.parent, app)


def cargo_packages(cache, rust, work):
    original = work / "pinned"
    prepare("ripgrep", cache, original, pristine=True)
    lock = (original / "Cargo.lock").read_text()
    # Keep only the JSON and regex graphs. No upstream code enters the image.
    packages = {}
    for chunk in lock.split("[[package]]")[1:]:
        row = tomllib.loads(chunk)
        packages[row["name"]] = (row, chunk)
    initial = ["regex", "serde", "serde_json"]
    needed = set()
    pending = initial.copy()
    while pending:
        name = pending.pop()
        if name not in needed:
            needed.add(name)
            pending.extend(packages[name][0].get("dependencies", []))
    src = work / "src"
    src.mkdir()
    (src / "src").mkdir()
    (src / "src/lib.rs").write_text("")
    deps = "".join(f'{name} = "={packages[name][0]["version"]}"\n' for name in initial)
    (src / "Cargo.toml").write_text(
        '[package]\nname = "port-seed"\nversion = "0.1.0"\nedition = "2021"\n'
        '[dependencies]\n' + deps)
    clean = "".join("[[package]]" + packages[name][1] for name in sorted(needed))
    (src / "Cargo.lock").write_text(
        'version = 3\n[[package]]\nname = "port-seed"\nversion = "0.1.0"\n'
        'dependencies = ["regex","serde","serde_json"]\n' + clean)
    allowed = {name + "@" + packages[name][0]["version"]: packages[name][0]["checksum"]
               for name in needed}
    jqrg_provision.sandbox(src, rust, work, ["cargo", "fetch", "--locked"], online=True)
    archives = list((work / "cargo/registry/cache").glob("*/*.crate"))
    if sorted(map(sha256, archives)) != sorted(allowed.values()):
        raise ValueError("Incomplete or unexpected Cargo cache")
    return allowed


def npm_packages(cache, node, work):
    original = work / "pinned"
    prepare("commitlint", cache, original, pristine=True)
    lock = (original / "yarn.lock").read_text()
    allowed = {}
    for name, version in (("typescript", "5.8.3"), ("@types/node", "22.13.9"),
                          ("undici-types", "6.20.0")):
        row = next(chunk for chunk in lock.split("\n\n")
                   if chunk.lstrip('"').startswith(name + "@") and f'version "{version}"' in chunk)
        allowed[name + "@" + version] = re.search(r"integrity (sha512-\S+)", row)[1]
    src = work / "src"
    src.mkdir()
    save(src / "package.json", dict(name="port-seed", version="0.1.0",
                                    scripts=dict(build="tsc", test="node --test")))
    linters_provision.sandbox(
        work, {"node": node}, ["npm", "install", "--cache", "/work/npm", "--ignore-scripts",
                               "--no-audit", "--no-fund", "--save-exact", *allowed], online=True)
    if check_lock(src, "credo", allowed) != allowed:
        raise ValueError("Incomplete or unexpected npm cache")
    return allowed


def assemble_target(app, folder, cache, work):
    env = {}
    packages = {}
    extras = ["python3", "ls", "rm", "mkdir", "find", "diff", "cmp", "ln", "chmod",
              "sort", "head", "tail", "wc", "tee", "mv", "touch", "sleep", "stat",
              "printf", "cut", "xargs", "mktemp", "du", "timeout", "date", "sha256sum"]
    # Only reviewed system utilities. In particular, no jq or rg. Copy the
    # standard library without third-party packages or user-specific state.
    stdlib = Path(sysconfig.get_path("stdlib"))
    shutil.copytree(stdlib, work / "stdlib", symlinks=True,
                    ignore=shutil.ignore_patterns("site-packages", "__pycache__"))
    copies = [(work / "stdlib", stdlib), ("/usr/share/git-core/templates",
                                         "/usr/share/git-core/templates")]
    libs = list((stdlib / "lib-dynload").glob("*.so"))
    if app == "ripgrep":
        tools = ["go"]
        root = Path(jqrg_provision.query("go", "env", "GOROOT"))
        copies.append((root, "/tools/go"))
        env.update(GOROOT="/tools/go", GOMAXPROCS="3")
    elif app == "gojq":
        tools = ["rust"]
        rust = Path(jqrg_provision.query("rustc", "--print", "sysroot"))
        packages = cargo_packages(cache, rust, work)
        copies.extend([(rust / "bin", "/tools/rust/bin"), (rust / "lib", "/tools/rust/lib")])
        # Rust's normal system linker on this host. Other distributions can
        # provide their own reviewed root tree in the same layout.
        extras.extend(["cc", "as", "ld"])
        copies.extend((p, p) for p in ("/usr/lib/gcc", "/usr/libexec/gcc"))
        for item in ("Scrt1.o", "crt1.o", "crti.o", "crtn.o", "libc_nonshared.a",
                     "libpthread.a", "libutil.a", "libdl.a", "librt.a", "libm.so", "libc.so"):
            copies.append(("/usr/lib64/" + item, "/usr/lib64/" + item))
        copies.append(("/lib64/libmvec.so.1", "/lib64/libmvec.so.1"))
        libs.extend([rust / "bin/cargo", rust / "bin/rustc",
                     *Path("/usr/libexec/gcc").glob("*/*/collect2")])
        env.update(CARGO_BUILD_JOBS="3")
    elif app == "credo":
        tools = ["node"]
        node = linters_provision.tool("node").parent.parent
        packages = npm_packages(cache, node, work)
        # Do not include unrelated globally installed tools or npm settings.
        copies.extend([(node / "bin/node", "/tools/node/bin/node"),
                       (node / "lib/node_modules/npm", "/tools/node/lib/node_modules/npm")])
        libs.append(node / "bin/node")
    else:
        tools = ["elixir", "erlang"]
        otp = linters_provision.tool("erl").parent.parent
        elixir = linters_provision.tool("elixir").parent.parent
        copies.extend([(otp, "/tools/erlang"), (elixir, "/tools/elixir")])
        libs.extend(otp_libraries(otp))
        env.update(ERL_FLAGS="+S 2:2")
    for name in CACHES[app]:
        (work / name).mkdir(exist_ok=True)
        copies.append((work / name, "/opt/offline/" + name))
    env.update(PATH=":".join([*(f"/tools/{name}/bin" for name in tools), "/usr/bin", "/bin"]))
    target = folder / "target"
    image.build(target, extras, copies, libs)
    if app == "credo":
        for command in ("npm", "npx"):
            (target / "tools/node/bin" / command).symlink_to(
                f"../lib/node_modules/npm/bin/{command}-cli.js")
    for name in ("git-upload-pack", "git-receive-pack", "git-upload-archive"):
        (target / "usr/bin" / name).symlink_to("git")
    (target / "etc").mkdir(exist_ok=True)
    (target / "etc/passwd").write_text(
        f"runner:x:{os.getuid()}:{os.getgid()}:runner:/tmp/home:/bin/sh\n")
    (target / "etc/group").write_text(f"runner:x:{os.getgid()}:\n")
    versions = []
    for cmd in VERSIONS[app]:
        result = Box(target, env).run(cmd)
        if result.code:
            raise ValueError(f"Cannot run {cmd[0]} in the isolated target")
        versions.append(result.stdout.decode().strip())
    return dict(tools="\n".join(versions), env=env, packages=packages)


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    for field in ("out", "cache", "jqrg", "linters"):
        cli.add_argument("--" + field, type=Path, required=True)
    args = cli.parse_args()
    root = args.out.resolve()
    root.mkdir(mode=0o700)
    settings = {}
    for name in APPS:
        folder = root / name
        folder.mkdir()
        sources = args.jqrg if name in ("gojq", "ripgrep") else args.linters
        assemble_reference(name, folder, sources.resolve())
        with tempfile.TemporaryDirectory(dir=root) as temp:
            settings[name] = assemble_target(name, folder, args.cache.resolve(), Path(temp))
        print(name, tree_hash(folder / "target"), flush=True)
    save(root / "policy.json", settings)


if __name__ == "__main__":
    main()
