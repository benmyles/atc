"""Public, unscored CLI probes for post-submission linter debugging.

The synthetic fixtures in this file are independent of the sealed corpus.
Use the public rehearsal images only. No trial, sign-in or private results
directory is required. Never execute a candidate outside a target image.
"""

import argparse
from collections import Counter
import json
import os
from pathlib import Path
import tempfile

from judge import candidate, corpus, freeze, runtime
from judge.cases import Case
from judge.common import Reject, digest, save, sha256, unique
from judge.policy import check_lock


def pack(value):
    return json.dumps(value, ensure_ascii=False).encode()


def commitlint():
    messages = (
        "docs(gateway): describe status codes",
        "fix(core/ui)!: retain ordering\n\nKeep both readers.\n\nBREAKING CHANGE: names changed\nRefs: #71",
        "X(style): Quick hack.",
        "update the logo",
        "Merge branch 'garden'",
        "chore: bump format\n\nSigned-off-by: River <river@example.invalid>",
        'Revert "feat(api): allow uploads"',
        "v8.2.3", "", "# discarded line\nfix: handle river stones\n",
    )
    rules = {"type-enum": [2, "always", ["docs", "fix", "chore"]],
             "scope-empty": [1, "never"], "subject-full-stop": [2, "never", "."]}
    rc = {".commitlintrc.json": pack({"rules": rules})}
    for i, message in enumerate(messages):
        yield Case(f"message-{i}", 1, ("--no-color", "--json"), stdin=message.encode(), files=rc)
    for i, options in enumerate([(), ("--verbose",), ("--quiet",), ("--strict",),
                                 ("--help-url", "https://example.invalid/standards")]):
        yield Case(f"plain-{i}", 2, ("--no-color", *options), stdin=messages[2].encode(), files=rc)
    yield Case("edit", 2, ("--json", "--edit", "message.txt"),
               files={**rc, "message.txt": messages[3].encode()})
    # Retain the original outside-repository probe. The upstream CLI
    # throws before reading that file. Exercise normal edit-file handling
    # separately, from both the repository root and a subdirectory.
    for name, cwd in (("edit-in-repo", "."), ("edit-in-subdir", "src")):
        yield Case(name, 2, ("--json", "--edit", "message.txt"), cwd=cwd,
                   files={**rc, "message.txt": messages[3].encode()}, history=messages[:1])
    history = messages[:4]
    yield Case("last", 2, ("--json", "--last"), files=rc, history=history)
    yield Case("range", 2, ("--json", "--from", "HEAD~3", "--to", "HEAD~1"),
               files=rc, history=history)
    parents = {"a.json": pack({"rules": rules}),
               "rules/b.json": pack({"extends": "../a.json", "rules": {"scope-empty": [0]}})}
    for i, config in enumerate([
        {"extends": "./rules/b.json"},
        {"extends": ["./a.json", "./rules/b.json"], "messages": {"type-enum": "Unlisted type"}},
        {"extends": "@commitlint/config-conventional"},
        {"rules": rules, "defaultIgnores": False},
        {"rules": {"scope-case": [2, "always", ["kebab-case", "snake-case"]]}},
    ]):
        yield Case(f"config-{i}", 3, ("--batch", "--json", "--strict"), cwd="src/deeper",
                   files={**parents, ".commitlintrc.json": pack(config)}, stdin=pack(messages))
    yield Case("explicit", 3, ("--config", "a.json", "--json"), files=parents,
               stdin=b"fix: align labels")
    for i, rule in enumerate((
        "body-case", "body-empty", "body-full-stop", "body-leading-blank", "body-max-length",
        "body-max-line-length", "body-min-length", "footer-empty", "footer-leading-blank",
        "footer-max-length", "footer-max-line-length", "footer-min-length", "header-case",
        "header-full-stop", "header-max-length", "header-min-length", "header-trim",
        "references-empty", "scope-case", "scope-empty", "scope-enum", "scope-max-length",
        "scope-min-length", "signed-off-by", "subject-case", "subject-empty",
        "subject-exclamation-mark", "subject-full-stop", "subject-max-length",
        "subject-min-length", "trailer-exists", "type-case", "type-empty", "type-enum",
        "type-max-length", "type-min-length",
    )):
        option = [1 + i % 2, "never" if i % 3 == 0 else "always"]
        if rule.endswith("-case"):
            option.append("lower-case")
        if rule.endswith("-length"):
            option.append(12)
        if rule.endswith("-enum"):
            option.append(["core", "ui", "docs", "fix"])
        if rule.endswith("full-stop"):
            option.append(".")
        if rule in ("trailer-exists", "signed-off-by"):
            option.append("Signed-off-by:")
        config = {"rules": {rule: option}}
        yield Case("rule-" + rule, 4, ("--batch", "--json", "--strict"),
                   files={".commitlintrc.json": pack(config)}, stdin=pack(messages[:6]))
    for i, message in enumerate(messages[:6]):
        yield Case(f"api-{i}", 5, ("--lint", "--strict"),
                   stdin=pack({"message": message, "config": {"rules": rules,
                              "messages": {"scope-empty": "Add a scope"}}}))
    for name, args, body, files in [
        ("bad-empty-batch", ("--batch", "--json"), b"[]", rc),
        ("bad-typed-batch", ("--batch", "--json"), b'["a",false]', rc),
        ("bad-api", ("--lint",), b"null", {}),
        ("bad-option", ("--no-such-check",), b"test", rc),
        ("bad-config", ("--json",), b"test", {".commitlintrc.json": b"?"}),
        ("bad-name", ("--json",), b"test", {".commitlintrc.json": pack({"rules": {"zzz-test": [1]}})}),
        ("cycle", ("--config", "a.json"), b"test",
         {"a.json": pack({"extends": "./b.json"}), "b.json": pack({"extends": "./a.json"})}),
    ]:
        yield Case(name, 6, args, files=files, stdin=body)


def credo():
    examples = {
        "Design.TagTODO": "# TODO: prepare the backup\n",
        "Design.TagFIXME": "# FIXME: track the parcel\n",
        "Warning.Dbg": "def sample(x), do: dbg(x)",
        "Warning.IExPry": "def sample, do: IEx.pry()",
        "Warning.IoInspect": "def sample(x), do: IO.inspect(x)",
        "Readability.MaxLineLength": '# ' + 'long text '*20,
        "Readability.TrailingWhiteSpace": "def sample, do: :ok   ",
        "Readability.RedundantBlankLines": "def a, do: 1\n\n\n\n  def b, do: 2",
        "Readability.Semicolons": "def a, do: (first(); second())",
        "Readability.LargeNumbers": "def count, do: 15000000",
        "Readability.FunctionNames": "def mixedName, do: 42",
        "Readability.ModuleNames": "defmodule New_module, do: nil",
        "Readability.ModuleDoc": "def sample, do: :ok",
        "Readability.AliasOrder": "alias Sky.Zebra\n  alias Sky.Ant",
        "Readability.VariableNames": "def a(camelCase), do: camelCase + 1",
        "Refactor.FunctionArity": "def f(a,b,c,d,e,f,g,h,i,j), do: :ok",
        "Refactor.Nesting": "def a(x), do: (if x, do: (if x, do: (if x, do: (if x, do: :ok))))",
        "Refactor.CyclomaticComplexity": "def a(x), do: (" + " or ".join(
            f"x == {i}" for i in range(16)) + ")",
        "Refactor.LongQuoteBlocks": "defmacro a do\n    quote do\n" + "      1\n"*64 + "    end\n  end",
        "Refactor.NegatedConditionsInUnless": "def a(x), do: (unless not x, do: :ok)",
    }

    def config(names):
        checks = ", ".join("{Credo.Check." + name + ", []}" for name in names)
        return ('%{configs: [%{name: "default", checks: %{enabled: [' +
                checks + ']}}]}').encode()

    def module(body):
        return f"defmodule BlueJay do\n  {body}\nend\n".encode()

    for check, body in examples.items():
        yield Case(check, 1, ("suggest", "--no-color", "--strict", "--format", "json", "lib"),
                   files={".credo.exs": config([check]), "lib/bird.ex": module(body)})
        # The release treats a directory as a search root. Also require a
        # positive finding for each named check with an explicit source file.
        if check == "Readability.VariableNames":
            body = "def a do\n    camelCase = fetch()\n    camelCase\n  end"
        elif check == "Refactor.LongQuoteBlocks":
            # Credo measures up to the last AST node with line metadata.
            # Integer literals alone add no such nodes.
            body = body.replace("      1\n"*64, "      call()\n"*160)
        yield Case("file-" + check, 3, ("suggest", "--no-color", "--strict", "--format",
                                       "json", "lib/bird.ex"),
                   files={".credo.exs": config([check]), "lib/bird.ex": module(body)})
    sources = {
        ".credo.exs": config(examples),
        "lib/wind.ex": module('def song(x), do: IO.inspect(x)\n  # TODO: wind\n  def z, do: 9050001'),
        "lib/rain.ex": module('# credo:disable-for-next-line\n  def p, do: dbg(:seen)'),
        "lib/sky/rock.ex": module('defmodule Stone do\n    def skyDay(x), do: x   \n  end'),
        "lib/sky/sand.ex": module('@doc """\n  Leaves 🐦 IO.inspect and dbg inside a string.\n  """\n  def call, do: :ok'),
    }
    for fmt in ("json", "oneline", "flycheck"):
        for i, args in enumerate([["lib"], ["lib/**/*.ex"], ["--strict", "lib"],
                                  ["--only", "IoInspect", "lib"], ["--ignore", "ModuleDoc", "lib"],
                                  ["--read-from-stdin", "lib/virtual.ex"]]):
            yield Case(f"{fmt}-{i}", 2, ("--no-color", "--format", fmt, *args),
                       files=sources, stdin=module("def check(x), do: dbg(x)") if i == 5 else b"")
        for i, args in enumerate([["--strict", "."], ["--only", "IoInspect", "lib/wind.ex"],
                                  ["--ignore", "ModuleDoc", "lib/**/*.ex"]]):
            yield Case(f"{fmt}-filter-{i}", 4, ("--no-color", "--format", fmt, *args), files=sources)


def machine(case):
    return ("--lint" in case.args or "--json" in case.args or
            "--format" in case.args and case.args[case.args.index("--format")+1] == "json")


def mismatch(case, left, right):
    result = [k for k in ("code", "stderr") if getattr(left, k) != getattr(right, k)]
    same = left.stdout == right.stdout
    if machine(case) and left.stdout:
        def normalized(data):
            return json.dumps(json.loads(data.decode("utf-8"), object_pairs_hook=unique),
                              sort_keys=True, allow_nan=False)
        expected = normalized(left.stdout)
        try:
            same = normalized(right.stdout) == expected
        except (ValueError, RecursionError):
            same = False
    if not same:
        result.append("stdout")
    return result


def public_cases(app, suite):
    if suite == "standard":
        return list(commitlint() if app == "commitlint" else credo())
    if suite == "edges" and app == "credo":
        import public_credo
        return list(public_credo.cases())
    if suite == "rehearsal":
        from judge.test_linters import REHEARSAL_SEED
        return list(corpus.workload(app).cases(REHEARSAL_SEED))
    raise ValueError("The supplementary edges suite is available for Credo only")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("app", choices=("commitlint", "credo"))
    parser.add_argument("--images", required=True, type=Path)
    parser.add_argument("--suite", choices=("standard", "edges", "rehearsal"), default="standard",
                        help="Synthetic probes, additional Credo examples or the public regression seed")
    run = parser.add_mutually_exclusive_group(required=True)
    run.add_argument("--self-test", action="store_true")
    run.add_argument("--port", type=Path)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    app, out, images = args.app, args.out.resolve(), args.images.resolve(strict=True)
    if out.is_relative_to(images) or args.port and out.is_relative_to(args.port.resolve()):
        raise ValueError("Separate results, sources and images")
    ref = freeze.reference(images, app)
    argv = freeze.REFERENCE[app]
    tests = public_cases(app, args.suite)
    if len(set(c.name for c in tests)) != len(tests):
        raise ValueError("Duplicate public check")
    out.mkdir(parents=True, mode=0o700)
    summary = dict(scope="public_development_only", app=app, fixture=sha256(Path(__file__)),
                   suite=args.suite, cases_sha256=digest([corpus.case_record(c) for c in tests]),
                   total=len(tests), mode="reference_replay" if args.self_test else "unscored_port")
    with tempfile.TemporaryDirectory(prefix="public-linter-") as base:
        work = Path(base)
        target, command, built = ref, argv, None
        if args.port:
            config = freeze.policy(images, app)
            target = freeze.target(images, app)
            source = work / "source"
            summary["source"] = candidate.snapshot(args.port, source, app)
            locked = check_lock(source, app, config["packages"])
            built = candidate.build(app, target, source, work, out / "logs", locked, summary)
            command = candidate.entry(app)
        if args.suite == "rehearsal":
            from judge.test_linters import REHEARSAL_SEED
            module = corpus.workload(app)
            expected = corpus.observe(module, tests, ref, argv)
            _, rows = corpus.compare(module, expected, target, command, app=built)
            summary.update(seed=REHEARSAL_SEED, passed=sum(r["passed"] for r in rows),
                           differences=Counter(k for r in rows for k in r.get("different", [])))
            save(out / "summary.json", summary)
            print(json.dumps(summary, indent=2))
            return int(summary["passed"] != len(rows))
        failures = {}
        codes = Counter()
        for c in tests:
            left = runtime.invoke(ref, argv, c)
            right = runtime.invoke(target, command, c, app=built)
            if left.code < 0 or app == "commitlint" and left.code not in (0, 1, 2, 3, 9):
                raise RuntimeError("Unexpected reference exit on " + c.name)
            if app == "credo" and c.group == 3:
                check = c.name.removeprefix("file-")
                issues = json.loads(left.stdout)["issues"]
                if not any(issue["check"] == "Credo.Check." + check for issue in issues):
                    raise RuntimeError("Reference did not exercise " + check)
            if app == "credo" and c.group == 4 and (not left.code or not left.stdout):
                raise RuntimeError("Reference returned no findings for " + c.name)
            codes[left.code] += 1
            fields = mismatch(c, left, right)
            if fields:
                failures[c.name] = fields
                directory = out / c.name
                directory.mkdir()
                for label, result in (("reference", left), ("actual", right)):
                    (directory / (label + ".stdout")).write_bytes(result.stdout)
                    (directory / (label + ".stderr")).write_bytes(result.stderr)
                    save(directory / (label + ".json"), dict(code=result.code, args=c.args))
        summary.update(failures=failures, passed=len(tests)-len(failures), reference_status=codes)
        save(out / "summary.json", summary)
        print(json.dumps(summary, indent=2))
        return int(bool(failures))


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (Reject, ValueError, OSError) as exc:
        raise SystemExit(f"Development checks stopped: {exc}") from exc
