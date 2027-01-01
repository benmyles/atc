"""Private differential cases for the JSON and raw-text gojq contract."""

import json
import random

from .cases import Case, Result


def _json(*items):
    return "".join(json.dumps(item, ensure_ascii=False, separators=(",", ":")) + "\n"
                   for item in items)


def _case(group, name, args, stdin="", *, files=None, code=0):
    return Case(name, group, tuple(args), stdin.encode(),
                {path: text.encode() for path, text in (files or {}).items()}, codes=(code,))


def cases(seed: int):
    # Make the query, data and paths vary independently of the public schedule.
    rng = random.Random(seed)
    n = rng.randrange(11, 10000)
    k = "k" + str(rng.randrange(1000000))
    tag = rng.choice(["雪", "π", "🦊", "ß"]) + "-" + k
    values = [rng.randrange(-100, 100) for _ in range(7)] + [n, 0, n]
    rows = [{"name": tag + str(i), "id": i, "value": v, "group": i % 3}
            for i, v in enumerate(values)]
    a, b = {k: n, "name": tag}, {k: -n, "name": None}
    source = _json(a, b)
    raw = f"{tag} two words\n\n{n}\tend"
    program = f"query-{k}.jq"

    # 1. Process conventions, streams, files, flag errors and exit status.
    yield _case(1, "stdin", ["-c", "."], source)
    yield _case(1, "implicit-filter", ["-c"], source)
    yield _case(1, "many-files", ["-c", f".{k}", "two words", "b.json"],
                files={"two words": _json(a), "b.json": _json(b, a)})
    yield _case(1, "dash-file", ["-s", ".", "a", "-", "b"], _json(n),
                files={"a": _json(a), "b": _json(b)})
    yield _case(1, "filter-file", ["-f", program, "input.json"],
                files={program: f"# process input\n.{k} * 2\n", "input.json": source})
    yield _case(1, "filter-slurp", ["-scf", program], source,
                files={program: f"map(.{k}) | sort\n"})
    yield _case(1, "null-input", ["-nc", f"[., {n}]"], "bad input")
    yield _case(1, "stop-options", ["-nc", "--", f"-{n} + 2"])
    yield _case(1, "unknown-flag", [f"--no-{k}"], code=2)
    yield _case(1, "missing-input", [".", k + ".json"], code=5)
    yield _case(1, "missing-filter", ["-f", program], code=5)
    for label, query, code in [
        ("last-true", "false, null, .", 0), ("last-null", "., null", 1),
        ("last-false", ". > 0, false", 1), ("no-value", "select(. < 0)", 4),
        ("zero-truth", ". - .", 0),
    ]:
        yield _case(1, "exit-" + label, ["-e", query], _json(n), code=code)

    # 2. Token boundaries, raw text, variables and slurping.
    yield _case(2, "adjacent-tokens", ["-cs", "."], _json(a).strip() + _json(b) + "[] {}")
    yield _case(2, "scalar-stream", ["-cs", "map(type)"], _json(n, None, tag, True, [], {}))
    yield _case(2, "slurp-empty", ["-cs", "."], " \n\t")
    yield _case(2, "stream-paths", ["--stream", "-c", "."], _json([a, b, None, [], {}]))
    yield _case(2, "raw-lines", ["-Rc", "[., length]"], raw)
    yield _case(2, "raw-slurp", ["-Rsc", "split(\"\\n\")"], raw)
    yield _case(2, "raw-crlf", ["-R", "."], raw.replace("\n", "\r\n"))
    yield _case(2, "string-arg", ["-nc", "--arg", "item", tag + "\n\t", "[$item]"])
    yield _case(2, "json-arg", ["-c", "--argjson", "x", _json(a), ". + $x"], _json(b))
    yield _case(2, "named-args", ["-nc", "--arg", "tag", tag, "--argjson", "n", str(n),
                                  "$ARGS.named"])
    yield _case(2, "positional", ["-nc", "$ARGS.positional", "--args", tag, str(n), "true"])
    yield _case(2, "positional-json", ["-nc", "$ARGS.positional", "--jsonargs",
                                       _json(a), str(n), "false"])
    yield _case(2, "rawfile", ["-nc", "--rawfile", "msg", k, "$msg"], files={k: raw})
    yield _case(2, "slurpfile", ["-nc", "--slurpfile", "items", k, f"$items | map(.{k})"],
                files={k: source})
    yield _case(2, "invalid-json", ["."], f'{n}\n{{"bad": ]\n', code=5)
    yield _case(2, "truncated-json", ["."], f'{{"{k}": [', code=5)
    yield _case(2, "invalid-argjson", ["--argjson", "x", f"[{n},]", "$x"], code=5)

    # 3. Lexer, expression precedence, escaped strings and located diagnostics.
    for label, query in [
        ("arithmetic", ". + 2 * 3 - 20 / (7 - 3)"),
        ("negative", "(-. + 2) * -3"),
        ("bool", "false or . > 0 and true"),
        ("comma", ". + 1, . * 2 | . - 1"),
        ("alternative", "false, null, . // 0"),
        ("compare", "[. == ., . != 0, . >= 1, . < -1]"),
        ("comment", ". # \\" + tag + "\n | . + 1"),
        ("interpolate", r'"a \(. + 2) \("b \(.)")"'),
        ("escapes", r'["\u96ea\n\t\"\\", .]'),
        ("number-literal", "[1.25e2, -0.75e-1, .]"),
    ]:
        yield _case(3, "grammar-" + label, ["-c", query], _json(n))
    for label, query in [
        ("unexpected", f".{k} | ]"), ("eof", f"if . then {n}"),
        ("multiline", f".{k}\n | map(. + )"), ("column", f'"{tag}" + ]'),
        ("string", f'"{tag}'), ("operator", f"{n} ** 2"),
    ]:
        yield _case(3, "syntax-" + label, [query], code=3)
    yield _case(3, "syntax-file", ["-f", program], files={program: f".{k} |\n . + )"}, code=3)
    yield _case(3, "unknown-function", [k + "(.)"], code=3)
    yield _case(3, "unknown-variable", ["$" + k], code=3)

    # 4. Structural selectors with missing paths, array and object construction.
    obj = {k: {"x.y": values}, "rows": rows, tag: "value"}
    for label, query, data in [
        ("nested", f'.{k}."x.y"[1]', obj),
        ("dynamic-key", f".[{json.dumps(tag, ensure_ascii=False)}]", obj),
        ("missing", ".none.alsoMissing", obj),
        ("iteration", "[.rows[].value]", obj),
        ("negative-index", ".[-2]", values),
        ("out-of-bounds", ".[99], .[-99]", values),
        ("range", ".[1:4], .[-3:], .[:-1], .[7:1]", values),
        ("string-range", ".[0:2], .[-3:]", tag),
        ("object-iterate", "[.[]]", {k: 3, "a": tag, "z": [n]}),
        ("object-shorthand", ".rows[] | {id, name, total:(.value + 2)}", obj),
        ("computed-object", ".rows[0:3][] | {(.name): .value}", obj),
        ("array-cross", "[.a[], .b, (.a[] | . + 1)]", {"a": values, "b": n}),
        ("object-cross", "{a:.[:2][], b:.[-2:][]}", values),
        ("array-destructure", ". as [$a, $b] | [$b, $a]", values),
        ("object-destructure", ". as {name:$name} | $name", a),
        ("has", f'[has("{k}"), has("missing")]', a),
    ]:
        yield _case(4, "structure-" + label, ["-c", query], _json(data))

    # 5. Control flow and errors, including composition over several inputs.
    for label, query, stream in [
        ("composed", f".{k} | . * . | . + 1", source),
        ("select", ".[] | select(.group == 1) | .value", _json(rows)),
        ("recurse", "[.. | numbers]", _json({k: [a, {"child": [b]}]})),
        ("recursive-key", "[.. | objects | .name? // empty]", _json([a, [b], a])),
        ("branch", "if . > 0 then . elif . < 0 then -. else 0 end", _json(n, -n, 0)),
        ("coalesce", ".name // \"missing\"", source),
        ("optional", "[.[] | .name?]", _json([a, b, n, None, []])),
        ("optional-iteration", "[.[]?]", _json(n, values)),
        ("catch", "try .foo catch .", _json(n, a)),
        ("custom-error", "try error({message:.}) catch .message", _json(tag)),
        ("empty", "[.[] | if . == 0 then empty else . end]", _json(values)),
        ("limit", "[limit(4; .[])]", _json(values)),
        ("range", "[range(.; .+5; 2)]", _json(n)),
        ("while", "[while(. < 12; . * 2)]", _json(1 + n % 3)),
        ("inputs", "[., inputs]", source),
        ("label", "label $end | .[] | if . == 0 then break $end else . end", _json(values)),
    ]:
        yield _case(5, "flow-" + label, ["-c", query], stream)

    # 6. Scopes, higher-order functions, folds and isolated local modules.
    for label, query, data in [
        ("binding", ". as $x | .[] | . + $x[0]", values),
        ("shadow", ". as $x | [((. + 2) as $x | $x), $x]", n),
        ("filter-parameter", "def twice(f): f | f; twice(. + 3)", n),
        ("value-parameter", "def bump($x): map(. + $x); bump(.[0])", values),
        ("closure", ". as $x | def addx: . + $x; 3 | addx", n),
        ("recursive", "def sum: if length == 0 then 0 else .[0] + (.[1:] | sum) end; sum", values),
        ("overload", "def f: .+2; def f(x): . * x; [f, f(3)]", n),
        ("reduce", "reduce .[] as $x (0; . + $x)", values),
        ("reduce-object", "reduce .[] as $x ({}; .[$x.name] = $x.value)", rows),
        ("foreach", "[foreach .[] as $x (0; . + $x; . * 2)]", values),
        ("foreach-pair", "foreach .[] as $x ([]; . + [$x]; [length, last])", values),
    ]:
        yield _case(6, "scope-" + label, ["-c", query], _json(data))
    lib = {f"lib/{k}.jq": f"def adjust: . + {n};\n"}
    yield _case(6, "include", ["-c", "-L", "lib", f'include "{k}"; map(adjust)'],
                _json(values), files=lib)
    yield _case(6, "import", ["-c", "-L", "lib", f'import "{k}" as m; m::adjust'],
                _json(-n), files=lib)
    yield _case(6, "nested-import", ["-L", "lib", 'include "outer"; shifted'],
                _json(n), files={**lib, "lib/outer.jq": f'include "{k}"; def shifted: adjust * 2;'})
    yield _case(6, "import-data", ["-nc", "-L", "lib", f'import "{k}" as $v; $v'],
                files={f"lib/{k}.json": source})
    yield _case(6, "missing-module", ["-L", "missing", f'include "{k}"; .'], code=3)

    # 7. Numeric edge cases, ordering, collection algorithms and path updates.
    for label, query, data in [
        ("large-integer", "[., .+1, . * .]", 2**80 + n),
        ("negative-modulus", "[. % 4, . / 4]", -n),
        ("string-ops", '[. + "!", . * 2, . / "-"]', tag),
        ("merge", '. * {"outer":{"y":1}}', {"outer": {"x": n}}),
        ("comparison", "sort", [tag, a, None, False, [], True, n, b, [n]]),
        ("map", "map(select(. > 0) | . * 3)", values),
        ("sort", "sort | reverse", values),
        ("sort-by", "sort_by(.group, -.value) | map(.id)", rows),
        ("group", "group_by(.group) | map(map(.value) | add)", rows),
        ("unique", "unique", values),
        ("unique-by", "unique_by(.group) | map(.name)", rows),
        ("subtract", ". - [0, .[-1]]", values),
        ("update", ".rows[].value |= . * 2", {"rows": rows}),
        ("assign", f".{k}.nested[2] = {n}", None),
        ("multiple-update", "(.[0], .[-1]) += 1", values),
        ("modify-delete", ".rows[1] |= empty", {"rows": rows}),
        ("delete", "del(.rows[0], .rows[-1])", {"rows": rows}),
        ("setpath", 'setpath(["a", 2, "b"]; .value)', {"value": n}),
        ("getpath", 'getpath([1, "name"])', rows),
    ]:
        yield _case(7, "ops-" + label, ["-c", query], _json(data))

    # 8. Exact bytes, formatting and runtime diagnostics.
    yield _case(8, "raw-output", ["-r", ".name"], source)
    yield _case(8, "raw-zero", ["--raw-output0", "."], _json(tag, "next"))
    yield _case(8, "raw-zero-error", ["--raw-output0", "."], _json(tag + "\0"), code=5)
    yield _case(8, "join", ["-j", ".[]"], _json([tag, n, False, None]))
    unsorted = _json({"z": values, "a": {"z": n, "b": tag}})
    for label, flags in [("pretty", []), ("compact", ["-c"]), ("tab", ["--tab"]),
                         ("indent", ["--indent", "4"]), ("flat", ["--indent", "0"])]:
        # Object keys are sorted by default in this release.
        yield _case(8, "ordered-" + label, [*flags, "."], unsorted)
    yield _case(8, "unicode-escape", ["-c", "."], _json({tag: "a\n\rb\t\"\\\0"}))
    yield _case(8, "stream-results", ["-cr", ".[] | .name, .value"], _json(rows))
    yield _case(8, "runtime-continue", ["-c", ".x"], _json({"x": n}, tag, {"x": -n}), code=5)
    yield _case(8, "runtime-divzero", [". / 0"], _json(n), code=5)
    yield _case(8, "runtime-types", [". + true"], _json(tag), code=5)
    yield _case(8, "runtime-error", ["error(.)"], _json(tag), code=5)
    yield _case(8, "runtime-halt", ["halt_error(9)"], _json(tag), code=9)


def validate(case: Case, result: Result):
    """Independent checks for reference failures and nontrivial success paths."""
    if result.code not in case.codes:
        raise ValueError(f"{case.name} unexpected exit {result.code}")
    if result.code >= 2 and result.code != 4 and not result.stderr:
        raise ValueError(f"{case.name} missing error message")
    if not result.code and result.stderr:
        raise ValueError(f"{case.name} unexpected diagnostic")
    if case.name.startswith("syntax-") and b"^" not in result.stderr:
        raise ValueError("Expected a query error location")
    if case.name == "exit-no-value" and (result.stdout or result.stderr):
        raise ValueError("Empty result should be silent")
    if case.name in {"stdin", "implicit-filter", "ops-update", "scope-reduce",
                     "ordered-compact", "import", "runtime-continue"}:
        inputs = [json.loads(line) for line in case.stdin.splitlines()]
        if case.name == "ops-update":
            for row in inputs[0]["rows"]:
                row["value"] *= 2
        elif case.name == "scope-reduce":
            inputs = [sum(inputs[0])]
        elif case.name == "import":
            inputs = [0]
        elif case.name == "runtime-continue":
            inputs = [inputs[0]["x"], inputs[2]["x"]]
        expected = "".join(json.dumps(item, ensure_ascii=False, sort_keys=True,
                                      separators=(",", ":")) + "\n" for item in inputs)
        if result.stdout != expected.encode():
            raise ValueError(f"{case.name} incorrect reference output")
