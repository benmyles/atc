"""Keep the private runner compiling until all live clients complete."""

import os
from pathlib import Path
import subprocess
import time

gate = Path(os.environ["PERF_GATE"])
deadline = time.monotonic() + 150
count = 0
while not (gate / "stop").exists():
    if time.monotonic() > deadline:
        raise TimeoutError("coordinator stopped responding")
    subprocess.run(["go", "test", "-count=1", "./..."], check=True, timeout=60)
    count += 1
    if count == 1:
        (gate / "ready").touch(exist_ok=False)
(gate / "count").write_text(str(count))
