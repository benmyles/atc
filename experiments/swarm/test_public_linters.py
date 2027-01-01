"""Pure public probes. Never accesses a port, account or grader data."""
import json
import unittest

from judge import corpus
from judge.cases import Case, Result
from judge.common import digest
from public_linters import commitlint, credo, mismatch, public_cases


class PublicLinterTests(unittest.TestCase):
    def test_extra_and_rehearsal_are_separate_and_deterministic(self):
        with self.assertRaises(ValueError):
            public_cases("commitlint", "edges")
        for app, suite, count in (("credo", "edges", 113), ("credo", "rehearsal", 143),
                                  ("commitlint", "rehearsal", 231)):
            cases = public_cases(app, suite)
            self.assertEqual(len(cases), count)
            self.assertEqual(len({c.name for c in cases}), count)
            self.assertEqual(cases, public_cases(app, suite))
        # Freeze the complete synthetic inputs, including paths, content,
        # arguments and working directories used for the public diagnosis.
        for suite, expected in [
                ("standard", "f9bd4c272d1157bd2ed9588b518b5fe62846e463f78bd89ae422c01f8a2a3b9f"),
                ("edges", "6c1e8f9f6af86b2d133d2345f77c6ad148f7d0530527f765615a6824fe046137")]:
            records = [corpus.case_record(c) for c in public_cases("credo", suite)]
            self.assertEqual(digest(records), expected)
        flags = [c for c in public_cases("credo", "edges") if "--files-included" in c.args]
        self.assertEqual({c.args[2] for c in flags}, {"json", "oneline", "flycheck"})
        self.assertTrue(all("test/apple_test.exs" in c.files for c in flags))
        self.assertEqual(public_cases("credo", "standard"), list(credo()))
        self.assertEqual(public_cases("commitlint", "standard"), list(commitlint()))

    def test_named_rules_and_deterministic_inputs(self):
        for provider, total in ((commitlint, 75), (credo, 67)):
            cases = list(provider())
            self.assertEqual(cases, list(provider()))
            self.assertEqual(len(cases), total)
            self.assertEqual(len({c.name for c in cases}), total)
        names = set()
        for c in commitlint():
            if c.name.startswith("rule-"):
                cfg = json.loads(c.files[".commitlintrc.json"])
                name, = cfg["rules"]
                self.assertEqual("rule-" + name, c.name)
                names.add(name)
        self.assertEqual(len(names), 36)
        self.assertEqual(sum(c.group == 1 for c in credo()), 20)
        self.assertEqual({c.name for c in credo() if c.group == 1},
                         {c.name.removeprefix("file-") for c in credo() if c.group == 3})
        quotes = [c for c in credo() if c.name == "file-Refactor.LongQuoteBlocks"]
        quote, = quotes
        self.assertGreater(quote.files["lib/bird.ex"].count(b"call()\n"), 150)
        self.assertEqual(sum(c.group == 4 for c in credo()), 9)

    def test_edit_file_preserves_outside_repo_and_both_repository_contexts(self):
        probes = {c.name: c for c in commitlint() if "--edit" in c.args}
        self.assertFalse(probes["edit"].history)
        for name, cwd in (("edit-in-repo", "."), ("edit-in-subdir", "src")):
            self.assertTrue(probes[name].history)
            self.assertEqual(probes[name].cwd, cwd)
            self.assertEqual(probes[name].files, probes["edit"].files)

    def test_machine_output_order_and_binary_text(self):
        case = Case("report", 1, ("--json",))
        left = Result(3, b'{"items":[1,2],"ok":false}\n', b"warning\n")
        right = Result(3, b'{ "ok": false, "items": [1, 2] }', b"warning\n")
        self.assertEqual(mismatch(case, left, right), [])
        wrong = Result(1, b'{"items":[2,1],"ok":false}', b"warning")
        self.assertEqual(mismatch(case, left, wrong), ["code", "stderr", "stdout"])
        duplicate = Result(3, b'{"items":[1,2],"ok":true,"ok":false}', b"warning\n")
        self.assertEqual(mismatch(case, left, duplicate), ["stdout"])
        for encoding in ("utf-16", "utf-32", "utf-8-sig"):
            encoded = Result(left.code, left.stdout.decode().encode(encoding), left.stderr)
            self.assertEqual(mismatch(case, left, encoded), ["stdout"])
        text = Case("text", 1, ("--format", "flycheck"))
        self.assertEqual(mismatch(text, left, right), ["stdout"])


if __name__ == "__main__":
    unittest.main()
