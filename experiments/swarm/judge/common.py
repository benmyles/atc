"""Files on the trusted, private evaluator host. No participant code runs here."""

import hashlib
import json
import os
from pathlib import Path
import stat


HERE = Path(__file__).resolve().parent
APPS = json.loads((HERE.parent / "apps.json").read_text())


class Reject(Exception):
    """Submission problem. All other uncaught errors invalidate the evaluation."""


def unique(pairs):
    values = {}
    for key, value in pairs:
        if key in values:
            raise ValueError("Duplicate JSON key")
        values[key] = value
    return values


def load(path):
    return json.loads(path.read_bytes(), object_pairs_hook=unique)


def canonical(value):
    return json.dumps(value, sort_keys=True, allow_nan=False,
                      separators=(",", ":")).encode("ascii")


def digest(value):
    return hashlib.sha256(canonical(value)).hexdigest()


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def save(path, value):
    with path.open("xb") as out:
        out.write(canonical(value) + b"\n")
        out.flush()
        os.fsync(out.fileno())


def tree_hash(root):
    """Hash relative names, permissions, directory entries, links and file data."""
    entries = {}
    if root.is_symlink() or not root.is_dir():
        raise ValueError("Expected directory")
    # Path.rglob can skip inaccessible directories without reporting an error.
    pending = [root]
    while pending:
        for path in pending.pop().iterdir():
            name = path.relative_to(root).as_posix()
            mode = path.lstat().st_mode
            if stat.S_ISREG(mode):
                data = sha256(path)
            elif stat.S_ISLNK(mode):
                data = os.readlink(path)
            elif stat.S_ISDIR(mode):
                pending.append(path)
                data = None
            else:
                raise ValueError("Unexpected device, socket or FIFO")
            entries[name] = [mode, data]
    return digest(entries)


def judge_dir():
    root = Path(os.environ.get("ATC_JUDGE_DIR", ""))
    if not root.is_absolute() or not root.is_dir() or root.resolve() != root:
        raise ValueError("Set ATC_JUDGE_DIR to a canonical, absolute private directory")
    info = root.stat()
    if info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError("ATC_JUDGE_DIR needs private ownership and permissions")
    return root
