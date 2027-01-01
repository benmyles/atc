"""Create a small Linux runtime image from explicitly trusted tools.

Use only for provisioning reviewed binaries on the evaluator host. Never pass
submission files to ldd. Alternatively supply existing curated image trees.
"""

import argparse
from pathlib import Path
import re
import shutil
import subprocess

from .common import tree_hash


STANDARD = ("sh", "bash", "env", "true", "false", "cat", "cp", "basename", "dirname",
            "readlink", "uname", "sed", "tr", "git")


def libraries(image, binary):
    process = subprocess.run(["/usr/bin/ldd", binary], text=True, capture_output=True,
                             env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"}, timeout=20)
    output = process.stdout + process.stderr
    if "not a dynamic executable" in output or "statically linked" in output:
        return
    if process.returncode or "not found" in output:
        raise ValueError(f"Unable to provision libraries for {binary}")
    for path in re.findall(r"(?:=>\s+|^\s*)(/[^\s]+)\s+\(", output, re.MULTILINE):
        # Libraries bundled with the compiler travel in its own --copy tree.
        if not path.startswith(("/usr/lib", "/lib")) or ".." in Path(path).parts:
            continue
        target = image / path.lstrip("/")
        target.parent.mkdir(parents=True, exist_ok=True)
        if not target.exists():
            shutil.copy2(path, target)


def build(image, tools=(), copies=(), libs=()):
    image.mkdir(mode=0o700, parents=True)
    (image / "bin").symlink_to("usr/bin")
    (image / "usr/bin").mkdir(parents=True)
    for tool in (*STANDARD, *tools):
        if tool in {"", ".", ".."} or "/" in tool:
            raise ValueError("Expected tool name under /usr/bin")
        binary = Path("/usr/bin") / tool
        shutil.copy2(binary, image / "usr/bin" / tool)
        libraries(image, binary)
    locale = Path("/usr/lib/locale/C.utf8")
    if locale.is_dir():
        shutil.copytree(locale, image / "usr/lib/locale/C.utf8")
    for src, dest in copies:
        rel = Path(dest).relative_to("/")
        if ".." in rel.parts or not rel.parts or rel.parts[0] == "bin":
            raise ValueError("Expected an absolute image path")
        source = Path(src).resolve(strict=True)
        target = image / rel
        if target.exists() or target.is_symlink() or target.resolve() != target:
            raise ValueError("Overlapping or symlinked image target")
        target.parent.mkdir(parents=True, exist_ok=True)
        if source.is_dir():
            shutil.copytree(source, target, symlinks=True)
        else:
            shutil.copy2(source, target)
    for elf in libs:
        libraries(image, elf)
    return tree_hash(image)


if __name__ == "__main__":
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("image", type=Path, help="new image directory")
    cli.add_argument("--tool", action="append", default=[], help="extra program in /usr/bin")
    cli.add_argument("--copy", nargs=2, action="append", default=[], metavar=("SOURCE", "DEST"))
    cli.add_argument("--libs", action="append", default=[], help="trusted binary for ldd")
    args = cli.parse_args()
    print(build(args.image.resolve(), args.tool, args.copy, args.libs))
