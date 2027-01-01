"""commitlint 19.8.1 differential cases and independent fault assertions."""

import json
import random
import string

from .cases import Case, Result
from .common import canonical, unique


CONVENTIONAL = "@commitlint/config-conventional"
CONFIG = ".commitlintrc.json"

# Public smoke check for the actual Elixir module. The differential cases
# also exercise the machine-readable bridge with fresh messages and configs.
API_PROBE = """
config = %{"rules" => %{"type-enum" => [2, "always", ["fix"]]}}
probe = fn message ->
  Commitlint.lint(message, config) |> JSON.encode!() |> JSON.decode!()
end
%{"input" => "fix: tidy", "valid" => true, "errors" => [], "warnings" => []} =
  probe.("fix: tidy")
%{"input" => "feat: extend", "valid" => false, "warnings" => [],
  "errors" => [%{"name" => "type-enum", "level" => 2, "valid" => false,
                 "message" => "type must be one of [fix]"}]} = probe.("feat: extend")
"""


def _blob(value):
    return json.dumps(value, ensure_ascii=False, allow_nan=False).encode("utf-8")


def _case(group, name, message, code, *, args=(), config=None, files=None,
          json_out=True, history=(), cwd="."):
    inputs = {CONFIG: _blob({"extends": CONVENTIONAL} if config is None else config)}
    inputs.update(files or {})
    argv = ("--json", *args) if json_out else ("--no-color", *args)
    return Case(name, group, argv, message.encode(), inputs, history=history, cwd=cwd,
                codes=(code,))


def _api(name, message, config, code, strict=False):
    flags = ("--lint", "--strict") if strict else ("--lint",)
    return Case(name, 7, flags, _blob(dict(message=message, config=config)), codes=(code,))


def _rule_probes(word, scope, issue):
    """Every synchronous built-in gets its own positive and negative control."""
    good = f"feat({scope}): add {word}"
    body = f"add {word}"
    footer = f"Closes #{issue}"
    blank = good + "\n\n"
    signed = f"Signed-off-by: {word.title()} <{word}@example.invalid>"
    return {
        "body-case": (["always", "lower-case"], blank + body, blank + body.upper()),
        "body-empty": (["never"], blank + body, good),
        "body-full-stop": (["never", "."], blank + body, blank + body + "."),
        "body-leading-blank": (["always"], blank + body, good + "\n" + body),
        "body-max-length": (["always", len(body)], blank + body, blank + body + "!"),
        "body-max-line-length": (["always", len(body)], blank + body + "\n" + body,
                                 blank + body + "\n" + body + "!"),
        "body-min-length": (["always", len(body)], blank + body, blank + body[:-1]),
        "footer-empty": (["never"], blank + footer, good),
        "footer-leading-blank": (["always"], blank + footer, good + "\n" + footer),
        "footer-max-length": (["always", len(footer)], blank + footer, blank + footer + "0"),
        "footer-max-line-length": (["always", len(footer)], blank + footer + "\n" + footer,
                                   blank + footer + "\n" + footer + "1"),
        "footer-min-length": (["always", len(footer)], blank + footer, blank + footer[:-1]),
        "header-case": (["always", "lower-case"], good, good.upper()),
        "header-full-stop": (["never", "."], good, good + "."),
        "header-max-length": (["always", len(good)], good, good + "!"),
        "header-min-length": (["always", len(good)], good, good[:-1]),
        "header-trim": (["always"], good, " " + good + "\n\n" + body),
        "references-empty": (["never"], blank + footer, good),
        "scope-case": (["always", "lower-case"], good, good.replace(scope, scope.upper())),
        "scope-empty": (["never"], good, f"feat: {word}"),
        "scope-enum": (["always", [scope, "cli"]], good, good.replace(scope, "unlisted")),
        "scope-max-length": (["always", len(scope)], good, good.replace(scope, scope + "x")),
        "scope-min-length": (["always", len(scope)], good, good.replace(scope, scope[:-1])),
        "signed-off-by": (["always", "Signed-off-by:"], blank + signed, blank + body),
        "subject-case": (["always", "lower-case"], good, f"feat: Add {word}"),
        "subject-empty": (["never"], good, f"feat {scope}"),
        "subject-full-stop": (["never", "."], good + "...", good + "."),
        "subject-max-length": (["always", len(body)], good, good + "!"),
        "subject-min-length": (["always", len(body)], good, good[:-1]),
        "subject-exclamation-mark": (["always"], good.replace("):", ")!:"), good),
        "trailer-exists": (["always", "Reviewed-by:"],
                           blank + f"Reviewed-by: {word} <a@example.invalid>", blank + signed),
        "type-case": (["always", "lower-case"], good, good.replace("feat", "Feat")),
        "type-empty": (["never"], good, f"oops {word}"),
        "type-enum": (["always", ["feat", "fix"]], good, good.replace("feat", "docs")),
        "type-max-length": (["always", 4], good, good.replace("feat", "build")),
        "type-min-length": (["always", 4], good, good.replace("feat", "fix")),
    }


def cases(seed: int):
    rng = random.Random(seed)
    word = "cache" + "".join(rng.choices(string.ascii_lowercase, k=6))
    scope = "api" + "".join(rng.choices(string.ascii_lowercase, k=4))
    other = "cli" + "".join(rng.choices(string.ascii_lowercase, k=4))
    issue = rng.randint(1000, 9999)
    good = f"feat({scope}): support {word}"
    fix = f"fix: repair {other}"
    invalid = f"change {word} {issue}"
    warning = {"rules": {"type-enum": [1, "always", ["fix", "docs"]]}}
    history = (f"chore: setup {scope}", good, invalid, fix, f"docs: explain {word}.")

    # 1. Entry points exercise the reference history and message-file APIs.
    yield _case(1, "standard-input", good + "\n", 0)
    yield _case(1, "bad-input", invalid, 1)
    yield _case(1, "stdin-crlf", good + "\r\n\r\n" + word + "\r\n", 0)
    for name, text, status in (("valid", good, 0), ("invalid", invalid, 1),
                               ("comments", good + "\n\n# status\n# " + other, 0)):
        yield _case(1, "edit-" + name, "", status, args=("--edit", "draft message"),
                    files={"draft message": text.encode()}, history=history[:1])
    for name, args, code in (
        ("last", ("--last",), 1), ("all", ("--from", "HEAD~4"), 1),
        ("window", ("--from", "HEAD~4", "--to", "HEAD~1"), 1),
        ("single", ("--from", "HEAD~2", "--to", "HEAD~1"), 0),
        ("empty", ("--from", "HEAD", "--to", "HEAD"), 0),
        ("upper", ("--to", "HEAD~3"), 0),
    ):
        yield _case(1, "range-" + name, "", code, args=args, history=history)
    batch = [good, invalid, fix, f"revert {scope}"]
    yield _case(1, "batch-mixed", json.dumps(batch), 1, args=("--batch",))
    yield _case(1, "batch-empty-members", json.dumps(["", fix, ""]), 0, args=("--batch",))

    # 2. Public Conventional Commits preset, breaking markers, footer position,
    # non-ASCII subject case, punctuation, trailers and raw line boundaries.
    breaking = good.replace("):", ")!:")
    for name, text, code in (
        ("breaking-header", breaking, 0),
        ("breaking-footer", good + "\n\nBREAKING CHANGE: drop " + other, 0),
        ("breaking-both", breaking + "\n\nBREAKING-CHANGE: replace " + other, 0),
        ("bare-marker", f"feat!: use {word}", 0),
        ("scope-space", f"fix({scope}, {other}): align {word}", 0),
        ("empty-subject", f"feat({scope}):", 1),
        ("empty-header", f"({scope}): document {word}", 1),
        ("upper-type", f"FEAT({scope}): align {other}", 1),
        ("quoted-subject", f'feat: use "{word.upper()}" now', 0),
        ("unicode-lower", f"fix: réparer {word}", 0),
        ("unicode-upper", f"fix: Écrire {word}", 1),
        ("emoji", f"fix: 🪶 {word.title()}", 0),
        ("body", good + "\n\nbody one\nbody two", 0),
        ("trailer", good + f"\n\ncloses #{issue}\nSigned-off-by: A <a@example.invalid>", 0),
        ("footer-body", good + f"\n\nuse {other}\n\nFixes #{issue}\nRefs: #{issue + 1}", 0),
        ("ellipsis", good + "...", 0),
        ("long-body", good + "\n\n" + word * 19, 1),
        ("long-footer", good + "\n\nBREAKING CHANGE: " + word * 18, 1),
    ):
        yield _case(2, "parse-" + name, text, code)

    # 3. Declarative inheritance replaces rule arrays, never just their prefix.
    def cfg(rule):
        return {"rules": {"type-enum": rule}}

    base = cfg([2, "always", ["fix", "docs"]])
    override = cfg([2, "always", ["feat"]])
    files = {"base.json": _blob(base), "allow.json": _blob(override),
             "child/two.json": _blob({"extends": "../base.json", **override})}
    for name, conf, text, code in (
        ("local", {"extends": "./base.json"}, good, 1),
        ("override", {"extends": "./base.json", **override}, good, 0),
        ("nested", {"extends": "./child/two.json"}, good, 0),
        ("array", {"extends": ["./base.json", "./allow.json"]}, good, 0),
        ("reverse", {"extends": ["./allow.json", "./base.json"]}, good, 1),
        ("repeated", {"extends": ["./base.json", "./base.json"]}, fix, 0),
        ("disable", {"extends": CONVENTIONAL, **cfg([0])}, f"misc: add {word}", 0),
        ("preset", {"extends": [CONVENTIONAL, "./base.json"]}, good, 1),
    ):
        yield _case(3, "config-" + name, text, code, config=conf, files=files)
    yield _case(3, "config-upwards", good, 1, config=base, cwd="pkg/subtree")
    yield _case(3, "config-nearest", good, 0, config=base, cwd="pkg/subtree",
                files={"pkg/" + CONFIG: _blob(override)})
    yield _case(3, "config-explicit", good, 1, args=("--config", "base.json"), files=files)
    yield _case(3, "cycle-self", good, 9, config={"extends": "./" + CONFIG})
    yield _case(3, "cycle-two", good, 9, config={"extends": "./second.json"},
                files={"second.json": _blob({"extends": "./" + CONFIG})})
    yield _case(3, "cycle-deep", fix, 9, config={"extends": "./a.json"},
                files={"a.json": _blob({"extends": "./dir/b.json"}),
                       "dir/b.json": _blob({"extends": "../a.json"})})
    yield _case(3, "config-missing", good, 9, config={"extends": "./missing.json"})
    yield _case(3, "config-malformed", fix, 9, files={CONFIG: b'{"rules": '})

    # 4. Ignored messages must still appear in the results. Turn off defaults
    # to check that an apparent pass isn't a blanket accept.
    for index, text in enumerate((
        f"Merge branch '{word}'", f"Merge pull request #{issue} from user/{word}",
        f"Merge {word} into {scope}", f"Merge tag 'v{issue}.1.0'",
        f'Revert "{good}"', f"revert {fix}", f"Reapply {fix}",
        f"fixup! {good}", f"squash! {word}", f"amend! {other}",
        f"v1.2.{issue}", f"Automatic merge of {scope}", f"Auto-merged {scope} into {word}",
    )):
        for enabled in (True, False):
            conf = {"defaultIgnores": enabled, "rules": {"type-empty": [2, "never"]}}
            yield _case(4, f"ignore-{index}-{enabled}", text, 0 if enabled else 1, config=conf)
    yield _case(4, "ignore-near-miss", f"merging branch '{scope}'", 1)
    yield _case(4, "ignore-version", f"chore({scope}): 1.{issue}.0", 0, config=base)
    yield _case(4, "ignore-comment-signoff", good + f"\n\nSigned-off-by: {word}\n# {other}\n",
                0, config={"rules": {"signed-off-by": [2, "always", "Signed-off-by:"]}})

    # 5. Exercise every rule, including an independent check that its own
    # diagnostic actually fires and a passing boundary immediately beside it.
    for rule, (params, valid, rejected) in _rule_probes(word, scope, issue).items():
        conf = {"rules": {rule: [2, *params]}}
        yield _case(5, f"rule-{rule}-pass", valid, 0, config=conf)
        yield _case(5, f"rule-{rule}-fail", rejected, 1, config=conf)
    for condition in ("always", "never"):
        for level in (0, 1, 2):
            status = (0, 2, 3)[level] if condition == "always" else 0
            yield _case(5, f"inversion-{condition}-{level}", good, status, args=("--strict",),
                        config=cfg([level, condition, ["fix", "docs"]]))

    # 6. Invalid tuples and options must fail in a predictable category.
    for index, bad in enumerate(([], [3, "always"], [-1, "always"], [1], [2, "on"],
                                 ["2", "always"], [2, False], [1, "never", ["fix"], 0], 2, None)):
        yield _case(6, f"rules-invalid-{index}", good, 9, config=cfg(bad))
    yield _case(6, "rules-unknown", good, 9, config={"rules": {word + "-custom": [2, "always"]}})
    for i, flags in enumerate((("--bad-" + word,), ("--last", "--from", "HEAD~1"),
                               ("--batch", "--edit", "file"), ("--config",))):
        yield _case(6, f"options-invalid-{i}", good, 9, args=flags)
    for i, sep in enumerate(("/", "\\", ",", ", ")):
        conf = {"rules": {"scope-enum": [2, "always", [scope, other]],
                          "scope-case": [1, "always", "lower-case"]}}
        for sub, code in ((other, 0), (word.upper(), 1)):
            yield _case(6, f"multi-{i}-{code}", f"fix({scope}{sep}{sub}): repair {word}",
                        code, config=conf)

    # 7. Public API bridge, rule-specific diagnostics, severity precedence.
    both = {"rules": {"type-enum": [1, "always", ["fix"]],
                      "scope-empty": [2, "always"]},
            "messages": {"scope-empty": "omit " + scope, "type-enum": "expected fix"}}
    for label, message, conf, normal, strict in (
        ("warnings", good, warning, 0, 2),
        ("errors", good, base, 1, 3),
        ("both", good, both, 1, 3),
        ("pass", fix, both, 0, 0),
        ("ignored", "fixup! " + invalid, both, 0, 0),
        ("empty", "", both, 0, 0),
        ("preset", breaking, {"extends": CONVENTIONAL}, 0, 0),
    ):
        yield _api("api-" + label, message, conf, normal)
        yield _api("api-strict-" + label, message, conf, strict, strict=True)
    yield _case(7, "custom-issue", good, 3, config=both, args=("--strict",))
    yield _case(7, "custom-text", good, 1, config=both, json_out=False)
    yield Case("input-api", 7, ("--lint",), _blob({"message": 0}), codes=(9,))

    # 8. Reporting preserves per-commit order, input reconstruction, severity
    # counts, exact text formatting and independent process outcomes.
    for i, (args, text, status) in enumerate((
        ((), good, 0), (("--verbose",), good, 0), (("--quiet",), invalid, 1),
        (("--strict", "--quiet"), invalid, 3), (("--verbose",), good + ".", 1),
        (("--help-url", "https://example.invalid/help/" + word), invalid, 1),
        (("--strict",), invalid, 3),
    )):
        yield _case(8, f"text-{i}", text, status, args=args, json_out=False)
    yield _case(8, "text-batch", json.dumps(batch), 1, args=("--batch", "--verbose"),
                json_out=False)
    yield _case(8, "aggregate", json.dumps([fix, good, invalid, good]), 3,
                args=("--batch", "--strict"), config=both)
    yield _case(8, "aggregate-history", "", 3, args=("--strict", "--from", "HEAD~4"),
                config=both, history=history)
    yield _case(8, "input-empty", " \n", 9)
    for i, malformed in enumerate(("[", "[]", '["valid",false]', "{}", '""')):
        yield _case(8, f"input-batch-{i}", malformed, 9, args=("--batch",))

    # Generate actual lint outcomes from the seed. Vary severity, condition,
    # membership, history cut points and which messages produce diagnostics.
    kinds = ("feat", "fix", "docs", "ci", "test", "perf", "build")
    for i in range(12):
        level = rng.choice((1, 2))
        allowed = rng.sample(kinds, rng.randint(1, len(kinds) - 1))
        condition = rng.choice(("always", "never"))
        conf = cfg([level, condition, allowed])
        messages = [f"{rng.choice(kinds)}({scope}): {word} {i}-{j}"
                    for j in range(rng.randint(6, 11))]
        if i % 2:
            left = rng.randint(2, len(messages) - 1)
            right = rng.randrange(left - 1)
            args = ("--strict", "--from", f"HEAD~{left}", "--to", f"HEAD~{right}")
            selected = messages[-right-1:-left-1:-1]
            stdin, history = "", tuple(messages)
        else:
            args = ("--strict", "--batch")
            selected = messages
            stdin, history = json.dumps(messages), ()
        failed = any((m.split("(")[0] in allowed) != (condition == "always") for m in selected)
        yield _case(8, f"generated-{i}", stdin, level + 1 if failed else 0, args=args,
                    config=conf, history=history)
    # JavaScript length is the number of UTF-16 code units, even when
    # the target language uses UTF-8 binaries or grapheme clusters.
    for i, suffix in enumerate(("δ", "💠", "e\u0301", "🧑🏽‍💻")):
        text = good + " " + suffix * rng.randint(1, 5)
        length = len(text.encode("utf-16-le")) // 2
        for delta in (0, 1):
            yield _case(5, f"unicode-width-{i}-{delta}", text, delta,
                        config={"rules": {"header-max-length": [2, "always", length - delta]}})


def _validate_generated(case, rows):
    level, mode, allowed = json.loads(case.files[CONFIG])["rules"]["type-enum"]
    if case.history:
        start = int(case.args[case.args.index("--from") + 1].split("~")[1])
        end = int(case.args[case.args.index("--to") + 1].split("~")[1])
        messages = list(reversed(case.history))[end:start]
    else:
        messages = json.loads(case.stdin)
    if [row["input"] for row in rows] != messages:
        raise ValueError("Wrong generated message order")
    for row in rows:
        member = row["input"].partition("(")[0] in allowed
        expected = int(member if mode == "never" else not member)
        diagnostics = row["errors"] + row["warnings"]
        if len(diagnostics) != expected or any(
                d["level"] != level or d["name"] != "type-enum" for d in diagnostics):
            raise ValueError("Wrong generated lint outcome")


def normalize(case: Case, result: Result) -> Result:
    if result.stdout and ("--json" in case.args or "--lint" in case.args):
        value = json.loads(result.stdout.decode("utf-8"), object_pairs_hook=unique)
        return Result(result.code, canonical(value), result.stderr)
    return result


def validate(case: Case, result: Result):
    """Independently verify contract statuses, report shape and key examples."""
    if result.code not in case.codes:
        raise ValueError(f"{case.name} returned {result.code}, expected {case.codes}")
    if result.code == 9:
        kind = case.name.split("-", 1)[0]
        if result.stdout or result.stderr != f"error: {kind}\n".encode():
            raise ValueError(f"Incorrect error classification on {case.name}")
        return
    if result.stderr:
        raise ValueError(f"Unexpected stderr on {case.name}")
    if "--quiet" in case.args:
        if result.stdout:
            raise ValueError("Unexpected output from quiet mode")
        return
    if "--no-color" in case.args:
        if b"\x1b[" in result.stdout or (result.code and b"found " not in result.stdout):
            raise ValueError("Unexpected diagnostic format")
        return
    report = json.loads(normalize(case, result).stdout)
    api = "--lint" in case.args
    results = [report] if api else report["results"]
    errors = warnings = 0
    for row in results:
        if type(row["input"]) is not str or row["valid"] is not (not row["errors"]):
            raise ValueError("Invalid lint outcome")
        for key, level in (("errors", 2), ("warnings", 1)):
            for diagnostic in row[key]:
                if (diagnostic["level"] != level or diagnostic["valid"] is not False
                        or not diagnostic["name"] or not diagnostic["message"]):
                    raise ValueError("Invalid diagnostic")
        errors += len(row["errors"])
        warnings += len(row["warnings"])
    if not api and (report["errorCount"] != errors or report["warningCount"] != warnings
                    or report["valid"] is not (not errors)):
        raise ValueError("Incorrect aggregate")
    status = (3 if errors else 2 if warnings else 0) if "--strict" in case.args else int(bool(errors))
    if result.code != status:
        raise ValueError("Incorrect severity precedence")
    if case.name.startswith("rule-") and case.name.endswith("-fail"):
        item, = results[0]["errors"]
        if item["name"] != case.name[5:-5]:
            raise ValueError("Wrong rule fired")
    if case.name == "range-window" and [row["input"] for row in results] != list(case.history[-2:0:-1]):
        raise ValueError("Wrong history order")
    if "--batch" in case.args and [row["input"] for row in results] != json.loads(case.stdin):
        raise ValueError("Messages reordered or dropped")
    if case.name in {"custom-issue", "api-both", "api-strict-both"}:
        if (results[0]["warnings"][0]["message"] != "expected fix"
                or not results[0]["errors"][0]["message"].startswith("omit ")):
            raise ValueError("Custom messages lost")
    if case.name.startswith("generated-"):
        _validate_generated(case, results)
