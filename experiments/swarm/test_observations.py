"""Read-only reporting tests. No model or host launch path."""

import csv
import io
import json
import unittest

from observations import conditions, diagnostic_pairs, observations, stage_totals, verify_submission_grade, write_csv
from study import TARGET, TEAM, schedule
from study_control import ordered


class ObservationTests(unittest.TestCase):
    def setUp(self):
        self.plan = dict(seed=71, seconds=7200, blocks=schedule(10, 71), team=TEAM, target=TARGET)
        self.rows = [
            dict(item, ordinal=n, seconds=100, result="failed", tokens=300,
                 usage=dict(turns=[dict(commands=4, message="private")]),
                 receipt=dict(turns=[dict(role="lead", input_tokens=250, output_tokens=50,
                                          thread="private")]),
                 grade=dict(clean_build=False, reason="private", evidence_id="private"))
            for n, item in enumerate(ordered(self.plan), 1)]
        self.seals = {name: dict(host=dict(atc_sha256=name, versions=dict(codex="offline"),
                                          token_limit=5000000), judge=dict(freeze_sha256="stable"))
                      for name in ("initial", "continuation")}

    def test_separate_versions_and_costs(self):
        self.rows[1].update(result="invalid", metered_tokens=44)
        self.rows[1].pop("tokens")
        self.rows[4]["result"] = "timeout"
        self.rows[-1]["result"] = "ok"
        result = observations(self.rows, self.plan, self.seals)
        self.assertEqual(result["team_runs"], 10)
        self.assertEqual(result["pairs"][0]["status"], "inconclusive")
        self.assertEqual(result["pairs"][1]["status"], "no_ratio")
        self.assertEqual(result["pairs"][4]["status"], "no_ratio")
        self.assertEqual(result["pairs"][4]["build"], "continuation")
        self.assertEqual(result["pairs"][4]["first"], "control")
        self.assertIsNone(result["trials"][1]["charged_seconds"])
        self.assertEqual(result["trials"][1]["seconds"], 100)
        self.assertEqual(result["trials"][0]["charged_seconds"], 7200)
        self.assertEqual(result["trials"][4]["charged_seconds"], 7200)
        self.assertEqual(result["trials"][1]["observed_tokens"], 44)
        self.assertEqual(result["trials"][-1]["charged_seconds"], 100)
        self.assertNotIn("private", json.dumps(result))
        self.assertNotIn("time_ratio", result["pairs"][4])

    def test_public_conditions_exclude_session_and_host_details(self):
        plan = dict(format=3, team=TEAM, files={"example": "private"})
        freeze = dict(host={"path": "private"}, judge={"freeze_sha256": "judge"})
        turn = dict(role="lead", effort="xhigh", model=TEAM["model"], service_tier="default",
                    responses=3, thread="private", text="private")
        row = dict(seed=123, receipt={"turns": [turn, dict(turn, responses=4)]})
        public = conditions(plan, freeze, row)
        self.assertEqual(public["metered_roles"], {"lead": {"effort": "xhigh", "responses": 7}})
        self.assertNotIn("private", json.dumps(public))
        for changed in (dict(effort="high"), dict(model="other"), dict(service_tier="other")):
            with self.assertRaises(ValueError):
                conditions(plan, freeze, dict(row, receipt={"turns": [dict(turn, **changed)]}))

    def test_gradings_are_bound_even_on_rejection(self):
        for state in ("failed", "ok"):
            row = dict(result=state, submission_sha256="d"*64, grade={"submission_sha256": "d"*64})
            verify_submission_grade(row)
            for changed in (dict(row, submission_sha256="f"*64), dict(row, grade={}),
                            dict(result=state, grade={})):
                with self.assertRaises(ValueError):
                    verify_submission_grade(changed)

    def test_stages_measure_overlap_and_resumed_turns_once(self):
        roles = ["lead", "W1", "W2", "W3", "W4"] * 2 + ["lead"]
        ranges = [(0, 3), (3, 9), (4, 8), (5, 12), (3, 11), (12, 16),
                  (16, 20), (17, 21), (17, 23), (18, 20), (23, 30)]
        reported = [dict(index=i, role=role, started_ns=a*10**9, finished_ns=b*10**9,
                         commands=3, private="redact", input_tokens=9999)
                    for i, (role, (a, b)) in enumerate(zip(roles, ranges, strict=True))]
        metered = [dict(index=i, role=role, input_tokens=12, output_tokens=6,
                        responses=i+1, thread="redact") for i, role in enumerate(roles)]
        row = dict(seconds=31, receipt=dict(turns=metered), usage=dict(turns=reported))
        caches = {i: i for i in range(11)}
        stages = stage_totals(row, caches)
        self.assertEqual([s["stage"] for s in stages],
                         ["planning", "implementation", "integration", "repair", "integration"])
        self.assertEqual([s["seconds"] for s in stages], [3, 9, 4, 7, 7])
        self.assertEqual([s["tokens"] for s in stages], [18, 72, 18, 72, 18])
        self.assertEqual([s["cached_input_tokens"] for s in stages], [0, 10, 5, 30, 10])
        self.assertEqual(sum(s["responses"] for s in stages), 66)
        self.assertEqual(sum(s["commands"] for s in stages), 33)
        self.assertNotIn("redact", json.dumps(stages))
        for changed in (dict(row, seconds=29), dict(row, receipt=dict(turns=metered[:-1]))):
            with self.assertRaises(ValueError):
                stage_totals(changed, caches)
        for key, value in [("started_ns", 12*10**9), ("finished_ns", 14*10**9),
                           ("role", "W1"), ("index", 0)]:
            old = reported[3][key]
            reported[3][key] = value
            with self.assertRaises(ValueError):
                stage_totals(row, caches)
            reported[3][key] = old

    def test_csv_keeps_failures_and_their_observed_usage(self):
        self.rows[4].update(result="invalid", seconds=13.25, metered_tokens=17)
        base = observations(self.rows[:5], self.plan, self.seals, partial=True)
        base["diagnostics"] = [dict(base["trials"][0], ordinal=6, atc="new", stages=[
            dict(stage="integration", seconds=2.5, tokens=125),
            dict(stage="repair", seconds=5, tokens=75),
            dict(stage="integration", seconds=3.25, tokens=100)])]
        buf = io.StringIO()
        write_csv(base, buf)
        self.assertNotIn("private", buf.getvalue())
        data = list(csv.DictReader(io.StringIO(buf.getvalue())))
        self.assertEqual([r["ordinal"] for r in data], list("123456"))
        self.assertEqual([r["atc_sha256"] for r in data],
                         ["initial", "", "continuation", "", "", "new"])
        self.assertEqual(data[4]["result"], "invalid")
        self.assertEqual(data[4]["seconds"], "13.250000")
        self.assertEqual(data[4]["observed_tokens"], "17")
        self.assertEqual(data[4]["held_out_passed"], "")
        self.assertEqual(data[4]["integration_seconds"], "")
        self.assertEqual(data[5]["integration_seconds"], "5.750000")
        self.assertEqual(data[5]["integration_tokens"], "225")
        self.assertEqual(data[5]["scope"], "diagnostic")

    def test_mixed_wins_cannot_be_pooled(self):
        for r in self.rows:
            r["result"] = "ok"
            if r["arm"] == "atc":
                r.update(seconds=70, tokens=210)
        data = observations(self.rows, self.plan, self.seals)
        self.assertEqual(data["overall_verdict"], "withheld_build_changed")
        self.assertTrue(all(p["time_ratio"] == .7 for p in data["pairs"]))
        self.assertNotIn("all_meet_target", data)

    def test_missing_repeated_or_out_of_order_rows(self):
        for rows in (self.rows[:9], self.rows[1:] + [self.rows[0]], [self.rows[1], *self.rows[1:]]):
            with self.assertRaises(ValueError):
                observations(rows, self.plan, self.seals)

    def test_partial_archive_never_pairs_the_fifth_row_with_a_diagnostic(self):
        partial = observations(self.rows[:5], self.plan, self.seals, partial=True)
        self.assertEqual(partial["team_runs"], 5)
        self.assertFalse(partial["schedule_complete"])
        self.assertEqual(partial["pairs"][-1]["status"], "unpaired")
        self.assertNotIn("time_ratio", partial["pairs"][-1])
        with self.assertRaises(ValueError):
            observations([*self.rows[:4], self.rows[5]], self.plan, self.seals, partial=True)

    def test_only_adjacent_unchanged_diagnostics_have_descriptive_ratios(self):
        plan = dict(self.plan, files={"team": "stable"})
        plan.pop("seconds")
        freeze = dict(host="same", judge="same", inputs="same")
        a = dict(self.rows[0], ordinal=6, result="ok", seconds=10, tokens=150)
        b = dict(self.rows[1], ordinal=7, result="ok", seconds=20, tokens=200)
        left, right = (plan, freeze, a), (plan, freeze, b)
        summary, = diagnostic_pairs([left, right])
        self.assertEqual(summary["ordinals"], [6, 7])
        self.assertEqual(summary["status"], "descriptive")
        self.assertEqual(summary["time_ratio"], .5)
        self.assertEqual(summary["token_ratio"], .75)
        self.assertNotIn("meets_target", summary)
        for changed in ((plan, dict(freeze, host="other"), b),
                        (dict(plan, files={}), freeze, b),
                        (plan, freeze, dict(b, ordinal=8)),
                        (plan, freeze, dict(b, seed="different"))):
            self.assertEqual(diagnostic_pairs([left, changed]), [])
        for state in ("failed", "invalid"):
            pair, = diagnostic_pairs([left, (plan, freeze, dict(b, result=state))])
            self.assertNotIn("time_ratio", pair)
            self.assertNotIn("token_ratio", pair)


if __name__ == "__main__":
    unittest.main()
