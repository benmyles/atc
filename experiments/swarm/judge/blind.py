#!/usr/bin/env -S python3 -I -B
"""Local blind review queue, installed as ATC_JUDGE_DIR/reviewer.

Publish only anonymous inputs. No agents are started by this program. A separate
reviewer returns a decision via grade.py --respond. The grader checks it again.
"""

import fcntl
import json
import os
from pathlib import Path
import secrets
import shutil
import sys
import tempfile
import time


def directory(root):
    queue = root / "reviews"
    if (queue.is_symlink() or not queue.is_dir() or queue.stat().st_uid != os.getuid()
            or queue.stat().st_mode & 0o077 or not os.access(queue, os.W_OK)):
        raise ValueError("Expected a private local reviews directory")
    return queue


def pending(root):
    """A stopped reviewer process cannot leave a request marked as active."""
    for entry in sorted(directory(root).iterdir()):
        if (entry.name.startswith(".") or not entry.is_dir() or entry.is_symlink()
                or (entry / "decision.json").exists()):
            continue
        with (entry / "waiting").open("rb") as marker:
            try:
                fcntl.flock(marker, fcntl.LOCK_SH | fcntl.LOCK_NB)
            except BlockingIOError:
                yield dict(id=entry.name, packet=str(entry / "packet"))


def enqueue(queue, request):
    if request.name != "request.json" or not request.is_file():
        raise ValueError("Expected review/request.json")
    item = queue / secrets.token_hex(16)
    staging = Path(tempfile.mkdtemp(prefix=".incoming-", dir=queue))
    with (staging / "waiting").open("xb") as marker:
        fcntl.flock(marker, fcntl.LOCK_EX)
        shutil.copytree(request.parent, staging / "packet", symlinks=True)
        staging.rename(item)
        output = item / "decision.json"
        while not output.exists():
            time.sleep(0.5)
        sys.stdout.buffer.write(output.read_bytes())


if __name__ == "__main__":
    os.umask(0o077)
    command, = sys.argv[1:]
    inbox = directory(Path(__file__).resolve().parent)
    if command == "--preflight":
        with tempfile.TemporaryFile(dir=inbox):
            print(json.dumps({"ready": True, "mode": "local-queue"}))
    else:
        enqueue(inbox, Path(command).resolve())
