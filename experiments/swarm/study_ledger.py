"""One durable launch ledger per benchmark operator, separate from all plans."""

import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path
import pwd
import sqlite3
import stat
import time

MAX_RUNS = 10
ASSIGNMENT = "atc-ports-v1"
# HOME and ATC_STATE_DIR change between trials. Neither can reset this budget.
LEDGER = (Path(pwd.getpwuid(os.getuid()).pw_dir) / ".local" / "share" /
          "atc" / "benchmarks" / (ASSIGNMENT + ".sqlite"))


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, allow_nan=False,
                                     separators=(",", ":")).encode()).hexdigest()


def private(path, directory=False):
    info = path.lstat()
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    if (not kind(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077
            or (not directory and info.st_nlink != 1)):
        raise ValueError(f"Expected a private, operator-owned path: {path}")


def attempts(connection):
    cursor = connection.execute("""SELECT n, trial, created_ns, plan, app, pair, arm,
        result, row_digest FROM launches ORDER BY n""")
    keys = [entry[0] for entry in cursor.description]
    rows = [dict(zip(keys, row)) for row in cursor]
    if [r["n"] for r in rows] != list(range(1, len(rows) + 1)) or len(rows) > MAX_RUNS:
        raise ValueError("Inconsistent cumulative ledger. Preserve it for review.")
    return rows


def budget():
    """A read-only query, including unresolved launches after interruption."""
    rows = []
    if LEDGER.exists() or LEDGER.is_symlink():
        private(LEDGER.parent, True)
        private(LEDGER)
        with contextlib.closing(sqlite3.connect(LEDGER.as_uri() + "?mode=ro", uri=True)) as con:
            rows = attempts(con)
    return dict(assignment=ASSIGNMENT, path=str(LEDGER), limit=MAX_RUNS,
                spent=len(rows), remaining=MAX_RUNS - len(rows), attempts=rows)


@contextlib.contextmanager
def exclusive(count, *, recover_plan=None):
    """Serialize entire live studies without holding a SQLite write transaction."""
    LEDGER.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    private(LEDGER.parent, True)
    fd = os.open(LEDGER, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    try:
        private(LEDGER)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise ValueError("Another study owns the live benchmark ledger") from exc
        with contextlib.closing(sqlite3.connect(LEDGER)) as con:
            con.execute("PRAGMA synchronous=FULL")
            con.execute("""CREATE TABLE IF NOT EXISTS launches (
                n INTEGER PRIMARY KEY CHECK(n BETWEEN 1 AND 10), trial TEXT UNIQUE NOT NULL,
                created_ns INTEGER NOT NULL, plan TEXT NOT NULL, app TEXT NOT NULL,
                pair INTEGER NOT NULL, arm TEXT NOT NULL, result TEXT, row_digest TEXT
            )""")
            used = attempts(con)
            if any(not row["result"] and row["plan"] != recover_plan for row in used):
                raise ValueError("A previous launch is unresolved. Audit its receipt first.")
            settle = count == 0 and used and used[-1]["plan"] == recover_plan and not used[-1]["result"]
            if type(count) is not int or not (settle or 0 < count <= MAX_RUNS - len(used)):
                raise ValueError("Plan exceeds the remaining cumulative benchmark budget")
            yield con
    finally:
        os.close(fd)


def start(con, trial, plan_hash, app, pair, arm):
    # Commit before allowing any request for model inference. A crash consumes
    # this reservation and never makes the same run silently eligible again.
    with con:
        index = len(attempts(con)) + 1
        if index > MAX_RUNS:
            raise ValueError("Benchmark budget exhausted")
        con.execute("INSERT INTO launches VALUES(?,?,?,?,?,?,?,NULL,NULL)",
                    (index, trial, time.time_ns(), plan_hash, app, pair, arm))
    return index


def finish(con, row):
    with con:
        actual = con.execute("""UPDATE launches SET result=?, row_digest=?
            WHERE trial=? AND app=? AND pair=? AND arm=? AND result IS NULL""",
            (row["result"], digest(row), row["trial"], row["case"], row["pair"], row["arm"]))
        if actual.rowcount != 1:
            raise ValueError("Unknown or already finalized benchmark launch")
