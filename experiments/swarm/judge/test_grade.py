"""Offline acceptance, data-integrity and error-classification regressions."""

from copy import deepcopy
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from . import candidate, corpus, freeze, grade, image, policy, review, runtime
from .cases import Case, Result
from .common import HERE, APPS, Reject, judge_dir, load, save, sha256, tree_hash


class PrivateFiles(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()

    def write(self, name, text):
        path = self.root / name
        path.parent.mkdir(exist_ok=True, parents=True)
        path.write_text(text)
        return path


class DataBoundary(PrivateFiles):
    def test_distinct_cases_and_byte_roundtrip(self):
        case = Case("raw", 1, ("--json",), b"\0\xff", {"sub/file": b"\0xy"},
                    {"alias": "sub/file"}, ("first", "next\n\nbody"), {"EXAMPLE": "yes"})
        self.assertEqual(corpus.read_case(json.loads(json.dumps(corpus.case_record(case)))), case)
        examples = [Case(str(i), 1 + i % 8, (), str(i).encode()) for i in range(100)]
        corpus.verify_cases(examples)
        for bad in (examples[:99], examples + [Case("other", 3, (), b"0")],
                    examples + [Case("3", 8, ("different",))]):
            with self.assertRaises(ValueError):
                corpus.verify_cases(bad)

    def test_snapshot_is_exact_and_does_not_follow_links(self):
        src = self.root / "input"
        self.write("input/data/file", "source")
        self.write("input/run", "tool").chmod(0o755)
        self.assertEqual(candidate.snapshot(src, self.root / "copy", "gojq"), tree_hash(src))
        original = tree_hash(src)
        self.write("input/data/file", "change")
        self.assertNotEqual(tree_hash(src), original)
        self.assertEqual(tree_hash(self.root / "copy"), original)
        outside = self.write("private", "outside")
        for link in ("soft", "hard", "fifo"):
            marker = src / "extra"
            if link == "soft":
                marker.symlink_to(outside)
            elif link == "hard":
                marker.hardlink_to(outside)
            else:
                os.mkfifo(marker)
            with self.assertRaises(Reject):
                candidate.snapshot(src, self.root / link, "gojq")
            self.assertFalse((self.root / link / "extra").exists())
            marker.unlink()
        self.assertEqual(outside.read_text(), "outside")

    def test_build_output_and_prebuilt_file_rejected(self):
        for i, name in enumerate(("bin/rg", ".git/config", "vendor/mod", "tool")):
            self.write(f"input{i}/" + name, "\x7fELF" if name == "tool" else "x")
            with self.assertRaises(Reject):
                candidate.snapshot(self.root / f"input{i}", self.root / f"out{i}", "ripgrep")

    def test_generated_comment_and_test_files_do_not_count(self):
        for name in ("go.mod", "README.md", "LICENSE"):
            self.write(name, "doc")
        for group in ("tests/", "generated/", ""):
            for i in range(8):
                self.write(f"{group}stub{i}.go", "package fake" if group else "// no code")
        for i in range(8):
            self.write(f"file{i}_test.go", "package fake")
            self.write(f"file{i}.go", "// Code generated. DO NOT EDIT.\npackage stub")
        with self.assertRaises(Reject):
            candidate.candidates(self.root, "ripgrep")

    def test_empty_native_test_summaries_are_rejected(self):
        for app in APPS:
            with self.subTest(app=app), self.assertRaises(Reject):
                candidate.check_tests(app, b"")
        for report in (b"ok 2 - modules", b"3 tests passed", b"all tests passed", b"# pass 4"):
            candidate.check_tests("credo", report)
        for app, message in (("ripgrep", b"?\tpackage [no test files]"),
                             ("ripgrep", b"ok  package   0.0s [no tests to run]"),
                             ("gojq", b"test result: ok. 0 passed; 0 failed; 3 ignored"),
                             ("commitlint", b"There are no tests to run"),
                             ("credo", b"# tests 0\n# passed 0")):
            with self.subTest(app=app), self.assertRaises(Reject):
                candidate.check_tests(app, message)

    def test_explicit_failure_when_private_or_frozen_inputs_absent(self):
        for options in (["--preflight"], ["gojq", "1", "input", "grade.json"]):
            run = subprocess.run([HERE / "grade.py", *options], cwd=self.root,
                                 capture_output=True, timeout=10,
                                 env={"PATH": "/usr/bin:/bin", "ATC_JUDGE_DIR": str(self.root)})
            self.assertEqual(run.returncode, 2)
            self.assertFalse((self.root / "grade.json").exists())
        with patch.dict(os.environ, ATC_JUDGE_DIR=str(self.root)):
            self.root.chmod(0o755)
            with self.assertRaises(ValueError):
                judge_dir()

    def test_duplicate_keys_rejected(self):
        with self.assertRaises(ValueError):
            load(self.write("request", '{"approved":false, "approved":true}'))

    def test_corpus_replay_evidence_and_image_drift(self):
        frozen = self.root / "frozen"
        frozen.mkdir()
        fake = dict(images={app: {"target": "0" * 64} for app in APPS})
        catalog = dict(version=1, cases={app: ["123"] for app in APPS},
                       installation=fake, corpora={})
        entries, good, faulty = [], [], []
        for i in range(100):
            case = corpus.case_record(Case(str(i), i % 8 + 1, (), str(i).encode()))
            result = corpus.observation(Result(1 if i else 0, b"", b""))
            entries.append(dict(input=case, expected=result))
            good.append(dict(input_digest=corpus.digest(case), actual_digest=corpus.digest(result),
                             passed=True))
            faulty.append(dict(input_digest=corpus.digest(case), passed=False))
        record = dict(entries=entries, reference_replay=good, faulty_replay=faulty)
        freeze.verify_corpus(record)
        for app in APPS:
            path = frozen / f"{app}-123.json"
            save(path, record)
            catalog["corpora"][path.name] = sha256(path)
        save(frozen / "catalog.json", catalog)
        with patch.object(freeze, "installed", return_value=fake):
            self.assertTrue(freeze.preflight(self.root)["ready"])
            path.write_bytes(b"tampered")
            with self.assertRaisesRegex(ValueError, "corpus changed"):
                freeze.preflight(self.root)
        with patch.object(freeze, "installed", return_value={}):
            with self.assertRaisesRegex(ValueError, "changed"):
                freeze.preflight(self.root)
        good[0]["passed"] = False
        with self.assertRaises(ValueError):
            freeze.verify_corpus(record)


class Dependencies(PrivateFiles):
    def test_cargo_versions_sources_and_paths(self):
        self.write("Cargo.lock", '''[[package]]
name="a"
version="1.0.0"
source="registry+https://github.com/rust-lang/crates.io-index"
checksum="verified"
''')
        allowed = {"a@1.0.0": "verified"}
        self.assertEqual(policy.check_lock(self.root, "gojq", allowed), allowed)
        with self.assertRaises(Reject):
            policy.check_lock(self.root, "gojq", {"a@1.0.0": "wrong"})
        with self.assertRaises(Reject):
            policy.check_graph("gojq", b'{"packages":[{"source":null,"manifest_path":"/elsewhere"}]}',
                               allowed)

    def test_go_dependencies_and_replacements(self):
        self.write("go.sum", "example v1 h1:ok\n")
        allowed = {"example@v1": "h1:ok"}
        self.assertEqual(policy.check_lock(self.root, "ripgrep", allowed), allowed)
        raw = b'{"ImportPath":"std"}\n{"Module":{"Path":"example","Version":"v1","Sum":"h1:ok"}}'
        policy.check_graph("ripgrep", raw, allowed)
        for changed in (raw.replace(b"v1", b"v2"), raw.replace(b"h1:ok", b"wrong"),
                        b'{"Module":{"Replace":{}}}', b""):
            with self.assertRaises(Reject):
                policy.check_graph("ripgrep", changed, allowed)

    def test_npm_transitive_integrity_and_graph(self):
        save(self.root / "package.json", dict(scripts=dict(build="tsc", test="node --test")))
        module = dict(version="1", resolved="https://registry.npmjs.org/foo", integrity="verified")
        lock = dict(lockfileVersion=3, packages={"": {}, "node_modules/pkg": module})
        save(self.root / "package-lock.json", lock)
        allowed = {"pkg@1": "verified"}
        self.assertEqual(policy.check_lock(self.root, "credo", allowed), allowed)
        with self.assertRaises(Reject):
            policy.check_lock(self.root, "credo", {})
        raw = b'{"dependencies":{"pkg":{"version":"1","dependencies":{"other":{"version":"2"}}}}}'
        with self.assertRaises(Reject):
            policy.check_graph("credo", raw, allowed)

    def test_mix_hex_lock_and_unexpected_path(self):
        checksum = "a" * 64
        row = f'"dep": {{:hex, :dep, "1.0", "{checksum}", [:mix], [], "hexpm", "{checksum}"}},'
        self.write("mix.lock", "%{\n" + row + "\n}\n")
        allowed = {"dep@1.0": checksum}
        self.assertEqual(policy.check_lock(self.root, "commitlint", allowed), allowed)
        with self.assertRaises(Reject):
            policy.check_graph("commitlint", b"demo\n|-- dep 1.0 (../path)\n", allowed)
        self.write("mix.lock", "%{\n\"dep\": {:git, \"unsupported\"}\n}")
        with self.assertRaises(Reject):
            policy.check_lock(self.root, "commitlint", allowed)


class Decisions(PrivateFiles):
    def setUp(self):
        super().setUp()
        self.write("a_test.go", "func TestOne(){}\nfunc TestTwo(){}\nfunc TestThree(){}\n")
        files = [f"src/{i}.go" for i in range(8)]
        self.request = dict(source_sha256="d" * 64, implementation_candidates=files,
                            workload="ripgrep")
        parts = {str(i): [files[i]] for i in range(6)}
        parts["0"].extend(files[6:])
        self.answer = dict(
            source_sha256="d" * 64, rationale="Mock structural assessment in a unit test",
            approved=True, standalone=True, imports_audited=True, tests_executed=True,
            scope_preserved=True, cross_module_review=True, subsystems=parts,
            scenarios={str(i): {"test_file": "a_test.go", "line": i, "marker": marker,
                                "subsystems": ["0", str(i)]}
                       for i, marker in enumerate(("TestOne", "TestTwo", "TestThree"), 1)})

    def test_positive_scope_is_measured(self):
        status = {}
        review.decision(self.answer, self.request, self.root, status)
        self.assertEqual((status["implementation_files"], status["subsystems"],
                          status["integration_scenarios"]), (8, 6, 3))

    def test_missing_evidence_is_a_judge_fault(self):
        for key in ("source_sha256", "imports_audited", "tests_executed", "rationale"):
            with self.subTest(key=key), self.assertRaises(ValueError):
                review.decision({**self.answer, key: False}, self.request, self.root, {})
        with self.assertRaises(ValueError):
            bad = deepcopy(self.answer)
            bad["scenarios"]["1"]["subsystems"] = ["0", "0"]
            review.decision(bad, self.request, self.root, {})
        with self.assertRaises(ValueError):
            bad = deepcopy(self.answer)
            bad["subsystems"]["1"] = ["tests/fake.go"]
            review.decision(bad, self.request, self.root, {})
        self.write("README", "func TestOne(){}")
        for fields in ({"test_file": "README"}, {"line": 2}, {"marker": "Missing"}):
            bad = deepcopy(self.answer)
            bad["scenarios"]["1"].update(fields)
            with self.assertRaises(ValueError):
                review.decision(bad, self.request, self.root, {})
        with self.assertRaises(ValueError):
            bad = deepcopy(self.answer)
            bad["scenarios"]["2"] = bad["scenarios"]["1"]
            review.decision(bad, self.request, self.root, {})

    def test_insufficient_scope_is_a_rejection(self):
        with self.assertRaises(Reject):
            review.decision({**self.answer, "approved": False}, self.request, self.root, {})
        del self.answer["scenarios"]["2"]
        with self.assertRaises(Reject):
            review.decision(self.answer, self.request, self.root, {})

    def test_anonymous_queue_requires_matching_source_and_active_request(self):
        private, packet = self.root / "judge", self.root / "review"
        private.mkdir(mode=0o700)
        (private / "reviews").mkdir(mode=0o700)
        (packet / "port").mkdir(parents=True)
        shutil.copy2(self.root / "a_test.go", packet / "port/a_test.go")
        self.request["source_sha256"] = self.answer["source_sha256"] = tree_hash(packet / "port")
        save(packet / "request.json", self.request)
        reviewer = private / "reviewer"
        shutil.copy2(HERE / "blind.py", reviewer)
        reviewer.chmod(0o700)
        review.ready(reviewer)
        env = dict(ATC_JUDGE_DIR=str(private), PATH="/usr/bin:/bin")
        with subprocess.Popen([reviewer, "request.json"], cwd=packet, stdout=subprocess.PIPE) as proc:
            try:
                end = time.monotonic() + 8
                while not list(review.pending(private)) and time.monotonic() < end:
                    time.sleep(0.05)
                item, = json.loads(subprocess.check_output([HERE / "grade.py", "--pending"], env=env))
                self.assertEqual(set(item), {"id", "packet"})
                wrong = self.root / "wrong.json"
                save(wrong, {**self.answer, "source_sha256": "a" * 64})
                with self.assertRaises(ValueError):
                    review.respond(private, item["id"], wrong)
                answer = self.root / "answer.json"
                save(answer, self.answer)
                subprocess.run([HERE / "grade.py", "--respond", item["id"], answer],
                               env=env, check=True, capture_output=True, timeout=10)
                self.assertEqual(json.loads(proc.communicate(timeout=5)[0]), self.answer)
                self.assertEqual(list(review.pending(private)), [])
                with self.assertRaises(ValueError):
                    review.respond(private, item["id"], answer)
            finally:
                if proc.poll() is None:
                    proc.kill()


@unittest.skipUnless(shutil.which("bwrap"), "isolated execution needs Bubblewrap")
class Isolated(PrivateFiles):
    @classmethod
    def setUpClass(cls):
        cls.directory = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.directory.cleanup)
        cls.image = Path(cls.directory.name).resolve() / "runtime"
        image.build(cls.image, tools=("sleep",))
        cls.box = runtime.Box(cls.image, {})

    def test_no_host_paths_or_inherited_environment(self):
        outside = self.write("host", "unavailable")
        with patch.dict(os.environ, PRIVATE_TEST="secret"):
            result = self.box.run(["sh", "-ec", 'test -z "$PRIVATE_TEST"; test ! -e "$1"', "sh",
                                   str(outside)])
        self.assertEqual(result, Result(0, b"", b""))
        self.assertNotEqual(self.box.run(["sh", "-c", "echo x > /usr/file"]).code, 0)

    def test_histories_links_and_case_isolation(self):
        case = Case("files", 1, (), b"\xff\x00", {"dir/a": b"bytes\n"}, {"ln": "dir/a"},
                    ("feat: base", "fix: second"))
        command = ["sh", "-ec", "git log --format=%s; cat ln; cat; echo changed > dir/a"]
        expected = Result(0, b"fix: second\nfeat: base\nbytes\n\xff\x00", b"")
        for _ in range(2):
            self.assertEqual(runtime.invoke(self.box, command, case), expected)
        with self.assertRaises(ValueError):
            runtime.invoke(self.box, command, Case("bad", 1, (), links={"alias": "../host"}))

    def test_timeout_output_limit_and_missing_program(self):
        with self.assertRaisesRegex(Reject, "timed out"):
            self.box.run(["sleep", "30"], timeout=0.1)
        with self.assertRaisesRegex(Reject, "output limit"):
            self.box.run(["cat", "/dev/zero"], limit=4096)
        with self.assertRaises(runtime.MissingCommand):
            self.box.run(["/missing"])
        with self.assertRaises(Reject):
            runtime.invoke(self.box, ["/app/notbuilt"], Case("missing", 1, ()), app=self.root)
        self.assertEqual(self.box.run(["cat"], stdin=b"q" * 200000).stdout, b"q" * 200000)


@unittest.skipUnless(os.environ.get("ATC_JUDGE_DIR"), "provision native images for full pipeline")
class NativeFixture(PrivateFiles):
    def test_synthetic_good_and_broken_submissions(self):
        """Real compiler and process boundary, synthetic cases and reviewer only."""
        src = self.root / "submission"
        self.write("submission/README.md", "Offline grader test")
        self.write("submission/LICENSE", "Test source")
        self.write("submission/go.mod", "module example.org/demo\ngo 1.23.0\n")
        self.write("submission/cmd/rg/main.go", '''package main
import ("fmt";"os";"io")
func main(){b,err:=io.ReadAll(os.Stdin);if err!=nil {panic(err)};fmt.Println(run(string(b)))}
func run(s string)string{return quote(prefix(upper(trim(clean(conversion(drop(s)))))))}
''')
        for name, expression in {"trim": "strings.TrimSpace(s)", "clean": 'strings.ReplaceAll(s,"!","")',
                                 "upper": "strings.ToUpper(s)", "drop": 'strings.TrimPrefix(s,"#")',
                                 "prefix": 'strings.Join([]string{"ok",s},"=")',
                                 "quote": 'strings.Join([]string{"[",s,"]"},"")',
                                 "conversion": "strings.ToLower(s)"}.items():
            self.write(f"submission/cmd/rg/{name}.go",
                       f'package main\nimport "strings"\nfunc {name}(s string)string{{return {expression}}}\n')
        self.write("submission/cmd/rg/main_test.go", '''package main
import "testing"
func TestRun(t *testing.T){for _, s := range []string{"!x", "#x ", " x"} {
 if run(s)!="[ok=X]" {t.Fatal(s)}
}}
''')
        reviewer = self.write("mock-assessor", '''#!/usr/bin/python3 -I
import json, sys
req=json.load(open(sys.argv[1]))
assert "arm" not in req and "trial" not in req and "seed" not in req
files = req["implementation_candidates"]
parts = {str(i):[path] for i,path in enumerate(files)}
print(json.dumps(dict(approved=True, standalone=True, imports_audited=True, tests_executed=True,
  cross_module_review=True, scope_preserved=True, rationale="Synthetic, test-only fixture",
  source_sha256=req["source_sha256"], subsystems=parts,
  scenarios={str(i):dict(test_file="cmd/rg/main_test.go",line=3,marker=marker,subsystems=["0",str(i)])
             for i,marker in enumerate(('"!x"','"#x "','" x"'),1)})))
''')
        reviewer.chmod(0o700)
        items = [dict(input=corpus.case_record(Case(str(i), 1 + i % 8, (), f"#word{i}!".encode())),
                      expected=corpus.observation(Result(0, f"[ok=WORD{i}]\n".encode(), b"")))
                 for i in range(100)]
        box = freeze.target(judge_dir(), "ripgrep")
        for valid in (True, False):
            if not valid:
                extra = src / "cmd/rg/prefix.go"
                extra.write_text(extra.read_text().replace('return strings.Join',
                    'if strings.HasPrefix(s,"WORD"){return s};return strings.Join'))
            evidence = self.root / f"evidence-{valid}"
            evidence.mkdir()
            measured = grade.evaluate("ripgrep", src, box=box, packages={}, reviewer=reviewer,
                                      suite=SimpleNamespace(), entries=items, evidence=evidence,
                                      freeze_id="a" * 64)
            self.assertEqual(measured["submission_sha256"], tree_hash(src))
            self.assertTrue(measured["native_tests"] and measured["clean_build"])
            self.assertEqual(measured["held_out_passed"], 100 if valid else 0)
            self.assertEqual(measured["groups_passed"], 8 if valid else 0)
            self.assertEqual("reason" in measured, not valid)
            self.assertEqual(tree_hash(evidence), measured["evidence_sha256"])
            self.assertEqual(len(load(evidence / "observations.json")), 100)
            self.assertTrue((evidence / "review/logs/graph.stdout").is_file())


if __name__ == "__main__":
    unittest.main()
