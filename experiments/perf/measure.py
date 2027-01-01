"""Measure one foreground command and its detached descendants on Linux."""

import ctypes
import json
import os
from pathlib import Path
import resource
import signal
import subprocess
import sys
import tempfile
import time


def pressure():
    """Host-wide Linux pressure stall counters in microseconds, when available."""
    values = {}
    for group, level in (("cpu", "some"), ("memory", "full"), ("io", "full")):
        try:
            lines = Path("/proc/pressure", group).read_text().splitlines()
        except OSError:
            continue
        for line in lines:
            if line.startswith(level + " "):
                values[f"{group}_{level}"] = int(line.rsplit("total=", 1)[1])
    return values


def measure(argv, cwd, env, data=None, *, timeout=300):
    # Use a separate subreaper per invocation, including concurrent CLI calls.
    # No polling of the user's other processes or process-wide rusage deltas.
    with tempfile.TemporaryFile() as stats, tempfile.TemporaryFile() as out, \
            tempfile.TemporaryFile() as err:
        if timeout <= 0:
            raise ValueError("Timeout must be positive")
        wrapper = subprocess.run(
            [sys.executable, "-I", __file__, str(stats.fileno()), str(timeout), *argv],
            cwd=cwd, env=env, stdin=subprocess.DEVNULL if data is None else None,
            input=data, stdout=out, stderr=err,
            pass_fds=(stats.fileno(),), timeout=timeout + 15)
        if wrapper.returncode == 124:
            raise subprocess.TimeoutExpired(argv, timeout)
        wrapper.check_returncode()
        stats.seek(0)
        out.seek(0)
        err.seek(0)
        return json.load(stats), out.read(16 << 20), err.read(16 << 20)


def stop_children():
    # This single-threaded subreaper has exactly one invocation to supervise.
    # Killing a parent exposes any detached grandchildren here as direct
    # children. Never signal an unrelated process group.
    children = Path(f"/proc/self/task/{os.getpid()}/children")
    while True:
        for pid in children.read_text().split():
            try:
                os.kill(int(pid), signal.SIGKILL)
            except ProcessLookupError:
                pass
        try:
            if not os.waitpid(-1, os.WNOHANG)[0]:
                time.sleep(.01)
        except ChildProcessError:
            return


def expired(*_):
    raise TimeoutError


if __name__ == "__main__":
    # Linux PR_SET_CHILD_SUBREAPER. All orphaned children of this invocation
    # reparent here, including a detached ATC worker if the CLI exits first.
    libc = ctypes.CDLL(None, use_errno=True)
    if libc.prctl(36, 1, 0, 0, 0) != 0:
        raise OSError(ctypes.get_errno(), "cannot establish measurement scope")
    initial = pressure()
    start = time.monotonic_ns()
    signal.signal(signal.SIGALRM, expired)
    signal.signal(signal.SIGTERM, expired)
    signal.setitimer(signal.ITIMER_REAL, float(sys.argv[2]))
    adopted = 0
    try:
        status = subprocess.Popen(sys.argv[3:]).wait()
        returned = time.monotonic_ns()
        # Receipts use Unix milliseconds. Keep duration measurements monotonic.
        returned_at_ms = time.time_ns() / 1e6
        final = pressure()
        while True:
            try:
                os.wait()
                adopted += 1
            except ChildProcessError:
                break
    except (TimeoutError, KeyboardInterrupt):
        signal.setitimer(signal.ITIMER_REAL, 0)
        stop_children()
        sys.exit(124)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
    stalls = {key: (final[key] - initial[key]) * 100_000 / (returned - start)
              for key in initial.keys() & final.keys()}
    end = time.monotonic_ns()
    usage = resource.getrusage(resource.RUSAGE_CHILDREN)
    with os.fdopen(int(sys.argv[1]), "w") as file:
        json.dump(dict(exit=status, ms=(returned - start) / 1e6, returned_at_ms=returned_at_ms,
                       pressure_pct=stalls,
                       drain_ms=(end - returned) / 1e6, adopted=adopted,
                       cpu_ms=1000 * (usage.ru_utime + usage.ru_stime),
                       largest_rss_kib=usage.ru_maxrss,
                       context_switches=usage.ru_nvcsw + usage.ru_nivcsw), file)
