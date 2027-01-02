"""Offline profiling tests. No ATC binary, package downloads or model calls."""

from pathlib import Path
import sys
import subprocess
import tempfile
import tomllib
import unittest

import audit
from bench import (
    EDITS, PROJECTS, TOOLS, TSC, alternate, checkout, compiler_stats, disk, distribution,
    fetch, isolated, receipt_return_ms, summarize, verify_compiler,
)
from measure import measure
from history_views import comparable
from receipt_wait import compare as compare_waits
from stress import expand


class ProfileTests(unittest.TestCase):
    def test_queue_views_compare_all_shared_fields(self):
        jobs = [dict(id=i, status="finished") for i in range(15, 3, -1)]
        old = dict(ok=True, version=1, jobs=jobs)
        new = dict(old, more=True, guidance="atc jobs --after 0")
        self.assertEqual(comparable(new, 15), old)
        for broken in (dict(new, jobs=jobs[:-1]), dict(new, jobs=jobs[::-1]),
                       dict(new, more=False), dict(new, guidance="atc jobs")):
            with self.assertRaises(RuntimeError):
                comparable(broken, 15)
        changed = dict(new, jobs=[dict(jobs[0], status="queued"), *jobs[1:]])
        self.assertNotEqual(comparable(changed, 15), old)

    def test_queue_views_check_branch_and_active_counts(self):
        old = dict(ok=True, version=1, jobs=[dict(id=i) for i in range(13, 1, -1)],
                   project=dict(base="base"), generation=7)
        new = dict(old, head_ref="refs/heads/main", active_jobs=0, active_jobs_hidden=0,
                   project=dict(old["project"], head_ref="refs/heads/main"))
        self.assertEqual(comparable(new, 13), old)
        self.assertEqual(new["project"]["head_ref"], "refs/heads/main")
        for broken in (dict(new, active_jobs=1), dict(new, active_jobs_hidden=1),
                       dict(new, head_ref="refs/heads/new")):
            with self.assertRaises(RuntimeError):
                comparable(broken, 13)

    def test_queue_views_check_request_ids(self):
        jobs = [dict(id=i) for i in range(13, 1, -1)]
        old = dict(ok=True, version=1, jobs=jobs, workspace=[dict(job=13)],
                   tasks=[dict(evidence=[dict(job=12)])])
        new = dict(old, jobs=[dict(j, receipt_request=j["id"]) for j in jobs],
                   workspace=[dict(job=13, request=13)],
                   tasks=[dict(evidence=[dict(job=12, request=12)])])
        self.assertEqual(comparable(new, 13), old)
        for row, field in ((new["jobs"][0], "receipt_request"),
                           (new["workspace"][0], "request"),
                           (new["tasks"][0]["evidence"][0], "request")):
            saved = row[field]
            row[field] = 2
            with self.assertRaises(RuntimeError):
                comparable(new, 13)
            row[field] = saved

    def test_wait_comparison_preserves_slow_pairs_and_order(self):
        rows = [dict(pair=i // 2, arm=arm, ms=total, return_ms=total - 10, cpu_ms=3)
                for i, (arm, total) in enumerate([
                    ("before", 60), ("after", 40), ("after", 90), ("before", 55)])]
        comparison = compare_waits(rows, 2)
        self.assertEqual(comparison["ms"]["saved"]["median"], -7.5)
        self.assertEqual(comparison["return_ms"]["lower"], 1)
        self.assertEqual(comparison["cpu_ms"]["lower"], 0)
        for invalid in (rows[:3], rows[:2] + rows[:2], list(reversed(rows))):
            with self.assertRaises(RuntimeError):
                compare_waits(invalid, 2)

    def test_receipt_return_includes_only_time_after_finish(self):
        row = dict(returned_at_ms=1000.5, ms=200)
        self.assertEqual(receipt_return_ms(row, {"finished": 972}), 28.5)
        self.assertEqual(receipt_return_ms(row, {"finished": 800}), 200.5)
        for invalid in (799, 1001):
            with self.assertRaisesRegex(RuntimeError, "Receipt finish"):
                receipt_return_ms(row, {"finished": invalid})

    def test_audit_rebuilds_paired_deltas_and_review_cost(self):
        samples = [dict(mode=mode, ms=ms) for mode, ms in
                   (("atc", 7), ("native", 8), ("native", 0.5), ("atc", 3))]
        self.assertEqual(audit.paired(samples, 2), dict(n=2, median=0.75, maximum=2.5, p95=2.5))
        for bad in (samples[:3], samples[:2]*2, [samples[0]]*4):
            with self.assertRaises(ValueError):
                audit.paired(bad, 2)
        edit = [dict(label=name, ms=cost) for name, cost in
                (("edit.claim", 3), ("preview", 5), ("edit.checkpoint", 11))]
        timings = audit.edit_latencies(edit, 1)
        self.assertEqual([v["median"] for v in timings.values()], [19, 16, 11])
        with self.assertRaises(ValueError):
            audit.edit_latencies(edit[1:], 1)
        with self.assertRaises(ValueError):
            audit.distribution([float("nan")])

    def test_timeout_reaps_detached_grandchildren(self):
        with tempfile.TemporaryDirectory() as d:
            program = """
import os, time
if os.fork() == 0:
    os.setsid()
    with open("pid", "w") as f:
        f.write(str(os.getpid()))
time.sleep(60)
"""
            with self.assertRaises(subprocess.TimeoutExpired):
                measure([sys.executable, "-I", "-c", program], d, {}, timeout=.75)
            child = int((Path(d) / "pid").read_text())
            self.assertFalse(Path(f"/proc/{child}").exists())

    def test_alternating_pairs(self):
        order = []

        def run(name, phases):
            for phase in phases:
                order.append(name)
                yield phase

        alternate([run("A", "123"), run("B", "123")])
        self.assertEqual("".join(order), "ABBAAB")
        with self.assertRaises(RuntimeError):
            alternate([run("A", "12"), run("B", "1")])

    def test_subreaper_accounts_for_detached_child(self):
        with tempfile.TemporaryDirectory() as d:
            program = """
import os, time
if os.fork() == 0:
    os.setsid()
    time.sleep(0.03)
    open("finished", "xb").close()
    os._exit(0)
os._exit(7)
"""
            metrics, _, _ = measure([sys.executable, "-I", "-c", program], d, {})
            self.assertEqual(metrics["exit"], 7)
            self.assertEqual(metrics["adopted"], 1)
            self.assertTrue((Path(d) / "finished").exists())
            self.assertGreater(metrics["largest_rss_kib"], 0)

    def test_summary_preserves_failures_and_tail(self):
        self.assertEqual(distribution(range(1, 21)), dict(n=20, median=10.5, p95=19, maximum=20))
        records = [dict(project="go", mode="coordination", label="branch", ms=x,
                        cpu_ms=12, drain_ms=7, largest_rss_kib=10, exit=x % 2,
                        timings={"fetch": x}, prepared=x % 2)
                   for x in [1, 2]]
        result = summarize(records)["go.coordination.branch"]
        self.assertEqual(result["phases_ms"]["fetch"]["n"], 2)
        self.assertEqual(result["ms"]["p95"], 2)
        self.assertEqual(result["prepared"], 1)

    def test_measure_forwards_stdin_without_including_it_in_metrics(self):
        with tempfile.TemporaryDirectory() as d:
            metrics, output, errors = measure(
                [sys.executable, "-I", "-c", "import sys; print(sys.stdin.read())"],
                d, {}, b"fixture-event")
        self.assertEqual(output, b"fixture-event\n")
        self.assertEqual(errors, b"")
        self.assertGreater(metrics["returned_at_ms"], 0)
        self.assertNotIn("fixture-event", str(metrics))

    def test_fixture_edits_are_unambiguous(self):
        self.assertEqual(set(EDITS), set(TOOLS))
        for project, (path, old, new) in EDITS.items():
            root = PROJECTS / project
            policy = tomllib.loads((root / "atc.toml").read_text())
            self.assertIn("command", policy["quick"])
            self.assertIn("command", policy["checks"]["all"])
            content = (root / path).read_text()
            self.assertEqual(content.count(old), 1)
            self.assertNotEqual(content, content.replace(old, new))

    def test_refuses_bad_archives_and_real_checkouts(self):
        with self.assertRaises(RuntimeError):
            verify_compiler(b"not a package")
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            (root / TSC).write_bytes(b"wrong")
            with self.assertRaises(RuntimeError):
                fetch(root)
            self.assertEqual((root / TSC).read_bytes(), b"wrong")
            (root / ".git").write_text("gitdir: /other")
            with self.assertRaises(RuntimeError):
                isolated(root / "scratch")

    def test_fixture_copy_and_sizing(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d) / "app"
            checkout("go", root, None)
            expand(root, 130)
            self.assertEqual(len(list((root / "orders").rglob("*.json"))), 130)
            self.assertEqual(len(list((root / "warehouse").glob("reserve*.go"))), 5)
            before = disk(root)
            (root / "new").hardlink_to(root / "go.mod")
            (root / "alias").symlink_to(root / "go.mod")
            self.assertEqual(disk(root), before)
            with self.assertRaises(FileExistsError):
                checkout("go", root, None)

    def test_no_test_credit_for_jato_compiler_hit(self):
        data = b"jato [pricing] hit\njato: skipped library (previously passed)\n"
        self.assertEqual(compiler_stats(data), dict(
            compiler_hits=1, test_skips=1, fallback=False))
        self.assertTrue(compiler_stats(b"running plain Cargo")["fallback"])


if __name__ == "__main__":
    unittest.main()
