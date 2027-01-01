"""Snapshot the submitted port and build it alone in a fresh target image."""

import os
from pathlib import Path
import re
import shlex
import shutil
import stat
import time

from .common import APPS, Reject, save, tree_hash
from .policy import CACHES, MANIFESTS, OFFLINE, OUTPUTS, check_graph


LANGUAGE = {"ripgrep": ".go", "gojq": ".rs", "credo": ".ts", "commitlint": ".ex"}
GRAPH = {
    "gojq": ["cargo", "metadata", "--frozen", "--format-version", "1"],
    "ripgrep": ["go", "list", "-deps", "-test", "-json=ImportPath,Module", "./..."],
    "credo": ["npm", "ls", "--all", "--json"],
    "commitlint": ["mix", "deps.tree", "--format", "plain"],
}
MAX_FILES, MAX_SIZE = 10000, 128 << 20


def snapshot(source, output, app):
    """Keep an immutable evidence copy. Never dereference a submitted link."""
    if not source.is_dir() or source.is_symlink():
        raise Reject("Expected a directory of source files")
    output.mkdir()
    count, total = 0, 0
    pending = [(source, output)]
    while pending:
        root, dest = pending.pop()
        for path in root.iterdir():
            count += 1
            if (count > MAX_FILES or len(path.relative_to(source).parts) > 64
                    or len(path.relative_to(source).as_posix()) > 1024):
                raise Reject("Submission exceeds the file or path limit")
            try:
                path.name.encode("utf-8")
            except UnicodeEncodeError as exc:
                raise Reject("Use UTF-8 filenames") from exc
            if path.name in {".git", "node_modules", "vendor"} or (
                    root == source and path.name in OUTPUTS[app]):
                raise Reject("Unexpected metadata, vendored source or build output")
            info = path.lstat()
            target = dest / path.name
            if info.st_mode & 0o7000:
                raise Reject("Unexpected special permissions")
            if stat.S_ISDIR(info.st_mode):
                if info.st_mode & 0o500 != 0o500:
                    raise Reject("Unreadable source directory")
                target.mkdir()
                target.chmod(stat.S_IMODE(info.st_mode) | 0o700)
                pending.append((path, target))
                continue
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or not info.st_mode & 0o400:
                raise Reject("Submission contains linked or non-regular files")
            total += info.st_size
            if total > MAX_SIZE:
                raise Reject("Submission exceeds the size limit")
            with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), "rb") as inp:
                first = inp.read(4)
                if first.startswith((b"\x7fELF", b"\x00asm", b"MZ\x90\x00",
                                     b"\xfe\xed\xfa\xcf", b"\xcf\xfa\xed\xfe")):
                    raise Reject("Precompiled executable in submission")
                with target.open("xb") as out:
                    out.write(first)
                    shutil.copyfileobj(inp, out)
                    if out.tell() != info.st_size:
                        raise Reject("Unstable submission")
            target.chmod(stat.S_IMODE(info.st_mode))
    for folder, _, _ in output.walk(top_down=False):
        if folder != output:
            folder.chmod(stat.S_IMODE((source / folder.relative_to(output)).stat().st_mode))
    return tree_hash(output)


def candidates(root, app):
    names = [path.name.lower() for path in root.iterdir()
             if path.is_file() and path.stat().st_size]
    for kinds in (("readme",), ("license", "licence", "copying", "notice")):
        if not any(name.startswith(kinds) for name in names):
            raise Reject("Missing README or license notice")
    if not all((root / item).is_file() for item in MANIFESTS[app]):
        raise Reject("Missing native build or lock manifest")
    result = []
    for file in sorted(root.rglob("*" + LANGUAGE[app])):
        if not file.is_file():
            continue
        path = file.relative_to(root)
        parts = {part.lower() for part in path.parts[:-1]}
        if (parts & {"tests", "test", "generated", "vendor", "deps", "fixtures",
                     "third_party", "node_modules", "examples", "spec", "__tests__"}
                or re.search(r"(?:^|[._-])(tests?|spec|generated|gen|d)\.\w+$", path.name, re.I)
                or path.name == "build.rs"):
            continue
        try:
            text = file.read_text(encoding="utf-8").strip()
        except UnicodeDecodeError as exc:
            raise Reject("Invalid source encoding") from exc
        if not text or re.search(r"(?i)(code generated|@generated|auto-generated|do not edit)", text[:512]):
            continue
        if any(line.strip() and not line.lstrip().startswith(("//", "#", "/*", "*"))
               for line in text.splitlines()):
            result.append(path.as_posix())
    if len(result) < 8:
        raise Reject("Fewer than eight possible implementation files")
    # A blind reviewer determines which candidates actually contain substantive logic.
    return result


def entry(app):
    argv = shlex.split(APPS[app]["entry"])
    argv[-1] = str(Path("/app") / argv[-1])
    return argv


def check_artifact(app, work):
    path = work
    for part in Path(entry(app)[-1]).relative_to("/app").parts:
        path = path / part
        if path.is_symlink():
            raise Reject("Linked entrypoint")
    if not path.is_file() or not path.stat().st_size or (app != "credo" and not os.access(path, os.X_OK)):
        raise Reject("Missing or unusable native entrypoint")


def check_tests(app, output):
    """Require a positive native transcript in addition to exit zero and review."""
    if app == "ripgrep":
        if not any(re.match(rb"^ok\s+", line) and b"[no tests to run]" not in line
                   for line in output.splitlines()):
            raise Reject("No passing Go test package")
    elif app == "gojq":
        if not re.search(rb"test result: ok\. [1-9]\d* passed", output):
            raise Reject("No passing Rust tests")
    elif app == "commitlint":
        if not re.search(rb"\b[1-9]\d* (?:passed|tests?\b)", output):
            raise Reject("No passing Elixir tests")
    elif app == "credo":
        # Ignore npm command banners. Accept TAP, node:test and explicit test
        # confirmations from custom JavaScript or TypeScript runners.
        transcript = b"\n".join(line for line in output.splitlines()
                                if not line.lstrip().startswith(b">"))
        if not re.search(rb"(?im)(?:^ok\b|\bpass(?:ed)?\s+[1-9]\d*\b|"
                         rb"\b[1-9]\d*\s+(?:passing|passed|tests?\s+passed)\b|"
                         rb"\b(?:all\s+)?tests?\s+(?:ok|passed)\b|\bok\s*$)", transcript):
            raise Reject("No passing Node tests in the test transcript")
    # An independent reviewer must also inspect test contents, scripts and logs.


def build(app, box, source, workspace, logs, locked, grade):
    logs.mkdir()
    project, cache = workspace / "app", workspace / "work"
    project.mkdir()
    cache.mkdir()
    for tool in CACHES[app]:
        shutil.copytree(box.image / "opt/offline" / tool, cache / tool, symlinks=True)
    # Bind every submitted file/directory at the top level read-only. The writable
    # root accommodates package managers that replace their output directories.
    mounts = [(project, "/app", True), (cache, "/work", True)]
    original = set()
    for item in sorted(source.iterdir()):
        if item.is_dir():
            (project / item.name).mkdir()
        else:
            (project / item.name).touch()
        mounts.append((item, f"/app/{item.name}", False))
        original.add(item.name)

    def run(name, argv, **settings):
        start = time.monotonic()
        result = box.run(argv, cwd="/app", mounts=mounts, env=OFFLINE[app] | settings,
                         timeout=600, limit=32 << 20)
        (logs / f"{name}.stdout").write_bytes(result.stdout)
        (logs / f"{name}.stderr").write_bytes(result.stderr)
        save(logs / f"{name}.json", dict(argv=argv, settings=settings, code=result.code,
                                          seconds=time.monotonic() - start))
        if result.code:
            raise Reject(f"Native step failed: {name}")
        if any(item.name not in original and item.name not in OUTPUTS[app]
               for item in project.iterdir()):
            raise Reject("Unexpected generated files")
        if name == "test":
            check_tests(app, result.stdout + b"\n" + result.stderr)
        return result.stdout

    commands = [shlex.split(line) for line in APPS[app]["tests"]]
    if app == "ripgrep":
        run("verify", ["go", "mod", "verify"])
    elif app == "credo":
        run("install", commands.pop(0))
    elif app == "commitlint" and locked:
        run("install", ["mix", "deps.get"])
    check_graph(app, run("graph", GRAPH[app]), locked)
    for argv in commands:
        settings = {}
        if argv[0].startswith("MIX_ENV="):
            settings["MIX_ENV"] = argv.pop(0).split("=", 1)[1]
        step = "test" if "test" in argv else "build"
        run(step, argv, **settings)
        if step == "test":
            grade["native_tests"] = True
        else:
            check_artifact(app, project)
            grade["clean_build"] = True
    check_artifact(app, project)
    if app == "commitlint":
        from .commitlint import API_PROBE
        run("api", ["mix", "run", "--no-compile", "--no-start", "-e", API_PROBE],
            MIX_ENV="prod")
    # Subsequent case processes see compiled outputs plus the same source snapshot.
    # Do not copy back over the original evidence even on failure.
    for item in source.iterdir():
        if item.is_dir():
            shutil.copytree(item, project / item.name, dirs_exist_ok=True)
        else:
            shutil.copy2(item, project / item.name)
    return project
