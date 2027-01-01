"""Credo 1.7.12 differential probes for the twenty contracted checks."""

import json
import random
import string
import textwrap

from .cases import Case, Result
from .common import canonical, unique


CHECKS = {
    "Design": ("TagTODO", "TagFIXME"),
    "Warning": ("Dbg", "IExPry", "IoInspect"),
    "Readability": ("MaxLineLength", "TrailingWhiteSpace", "RedundantBlankLines",
                    "Semicolons", "LargeNumbers", "FunctionNames", "ModuleNames",
                    "ModuleDoc", "AliasOrder", "VariableNames"),
    "Refactor": ("FunctionArity", "Nesting", "CyclomaticComplexity", "LongQuoteBlocks",
                 "NegatedConditionsInUnless"),
}
NAMES = {rule: f"Credo.Check.{category}.{rule}" for category, group in CHECKS.items()
         for rule in group}
BIT = {"design": 2, "readability": 4, "refactor": 8, "warning": 16}


def _config(rules=(), *, name="default", settings="", params=None, disabled=(), extra=()):
    """Emit only the data subset specified in the public contract."""
    def declarations(items):
        return ", ".join("{" + NAMES[key] + ", [" + (params or {}).get(key, "") + "]}"
                         for key in items)

    blocks = ", ".join(f"{key}: [{declarations(items)}]" for key, items in
                       (("enabled", rules), ("disabled", disabled), ("extra", extra)) if items)
    return '%{name: "' + name + '", ' + settings + 'checks: %{' + blocks + '}}'


def _file(*configs):
    return "%{configs: [" + ", ".join(configs) + "]}\n"


def _case(group, name, files, rules, code, *, args=(), strict=True, fmt="json",
          stdin="", cwd=".", config=None, params=None):
    conf = config if config is not None else _file(_config(rules, params=params))
    inputs = {".credo.exs": conf, **files}
    argv = ["--format", fmt, "--no-color"]
    if strict:
        argv.append("--strict")
    return Case(name, group, tuple([*argv, *args]), stdin.encode(),
                {p: data.encode() for p, data in inputs.items()}, cwd=cwd, codes=(code,))


def _source(group, name, text, rules, code, **kwargs):
    return _case(group, name, {"lib/main.ex": text}, rules, code, **kwargs)


def _module(name, body):
    return f"defmodule {name} do\n" + textwrap.indent(body, "  ") + "\nend\n"


def cases(seed: int):
    rng = random.Random(seed)
    tag = f"Probe{rng.randrange(1000, 9999)}"
    number = rng.randrange(23000, 97000)
    file = f"lib/{tag.lower()}.ex"
    var, field, verb = (prefix + "".join(rng.choices(string.ascii_lowercase, k=6))
                        for prefix in ("v_", "f_", "do_"))
    inspect = f"IO.inspect(:{var})\n"
    debug = f"dbg(:{field})\n"
    todo = f"# TODO: {verb}\n"

    # 1. File selection operates on a project, including real scripts and
    # invalid files that must not suppress a valid sibling's diagnostics.
    project = {file: inspect, "lib/deep/a.ex": todo, "lib/deep/b.exs": debug,
               "test/b.exs": f"{var} = {number}\n", "lib/readme.txt": debug}
    io = ("IoInspect", "TagTODO", "Dbg", "LargeNumbers")
    for label, paths, code in (
        ("discover", (), 22), ("one", (file,), 16), ("directory", ("lib/deep",), 0),
        ("many", (file, "test/b.exs"), 20), ("glob", ("lib/**/*.ex",), 18),
        ("scripts", ("lib/**/*.exs",), 16), ("no-match", ("missing.ex",), 0),
        ("exclude", ("--files-excluded", "lib/deep/"), 20),
        # In this release Options.parse_result replaces the switch's list
        # with positional arguments, even when the latter list is empty.
        ("include", ("--files-included", "test/"), 22),
        ("positional", ("test/**/*.exs",), 4),
    ):
        yield _case(1, "paths-" + label, project, io, code, args=paths)
    # A positional directory is a project root, with its own source globs.
    yield _case(1, "paths-child", {**project, "lib/deep/lib/child.ex": todo}, io,
                2, args=("lib/deep",))
    yield _case(1, "read-buffer", project, io, 16, args=("--read-from-stdin", "unsaved.ex"),
                stdin=debug)
    yield _case(1, "read-stdin", {}, io, 18, args=("--read-from-stdin",), stdin=todo + inspect)
    yield _case(1, "read-empty", project, io, 0, args=("--read-from-stdin", "empty.ex"))
    invalid = {"lib/unclosed.ex": f"defmodule {tag} do\n{debug}"}
    yield _case(1, "parse-invalid", invalid, io, 0)
    yield _case(1, "parse-mixed", {**invalid, file: inspect}, io, 16)
    yield _case(1, "missing-config", project, io, 129, args=("--config-file", f"{var}.exs"))
    yield _case(1, "unknown-switch", project, io, 130, args=("--unknown-" + verb,))

    # 2. Plain declarative configuration and transitive precedence.
    body = todo + debug + inspect
    primary = _config(("TagTODO", "IoInspect"))
    named = _config(("Dbg",), name=var)
    yield _source(2, "named", body, (), 16, config=_file(primary, named),
                  args=("--config-name", var))
    yield _source(2, "default", body, (), 18, config=_file(primary, named))
    yield _case(2, "explicit-config", {file: body, "alt.exs": _file(_config(("TagTODO",)))},
                io, 2, args=("--config-file", "alt.exs"))
    yield _case(2, "excluded-files", project, (), 2, config=_file(_config(
        io, settings='files: %{included: ["lib/deep/"], excluded: ["lib/deep/b.exs"]}, ')))
    for key in ("config/.credo.exs", ".credo.exs"):
        # Simulate an umbrella child overriding one inherited parameter.
        local = _file(_config(extra=("LargeNumbers",),
                              params={"LargeNumbers": f"only_greater_than: {number}"}))
        yield _case(2, "umbrella-" + ("config" if "/" in key else "root"),
                    {"child/" + key: local, "child/lib/work.ex": f"{field} = {number}\n" + todo},
                    ("TagTODO", "LargeNumbers"), 2, cwd="child")
    disabled = _file(_config(("TagTODO",), disabled=("Dbg",)))
    yield _source(2, "disabled", body, (), 2, config=disabled)
    yield _source(2, "reenabled", body, (), 18, config=disabled,
                  args=("--enable-disabled-checks", "dbg"))
    for priority, status in (("low", 0), ("normal", 2), ("high", 2), ("higher", 2)):
        yield _source(2, "priority-" + priority, todo, ("TagTODO",), status, strict=False,
                      params={"TagTODO": "priority: :" + priority})
    yield _source(2, "priority-strict-file", todo, (), 2, strict=False,
                  config=_file(_config(("TagTODO",), settings="strict: true, ",
                                       params={"TagTODO": "priority: :low"})))
    yield _source(2, "override-bit", todo + inspect, io, 16,
                  params={"TagTODO": "exit_status: 0"})

    # 3. Context, Unicode offsets, nested lexical scopes and string handling.
    warning = ("IoInspect", "Dbg", "IExPry")
    for i, expr in enumerate((
        f'{var} = "π⚡"; IO.inspect({var})', f'if {var}, do: dbg({var})',
        f'Enum.map([{number}], fn {var} -> IO.inspect({var}) end)',
        f'case {var} do\n  :{verb} -> IEx.pry()\n  _ -> :ok\nend',
        f'for {var} <- [{number}], do: Kernel.dbg({var})',
        f'":{field} #{{IO.inspect({var})}}"',
        f'with {{:ok, {var}}} <- parse(), do: {var} |> IO.inspect()',
    )):
        nested = _module(tag, _module("Nested", f"def {verb}({var}) do\n  {expr}\nend"))
        yield _source(3, f"scope-{i}", nested, warning, 16)
    for i, fake in enumerate((
        f'@moduledoc """\nIO.inspect({var})\ndbg()\n"""',
        f'@doc "IEx.pry() {var}"\ndef ok(), do: :ok',
        f'{var} = ~S|IO.inspect(123) # TODO: {verb}|',
        f'# IO.inspect(:{var})\n# IEx.pry()',
        f'{field} = "dbg(:{var}) and # FIXME: {verb}"',
        f'@dbg "{var}"\ndef show, do: @dbg',
    )):
        yield _source(3, f"literal-{i}", _module(tag, fake), (*warning, "TagTODO", "TagFIXME"), 0)
    yield _source(3, "crlf", (todo + inspect + debug).replace("\n", "\r\n"), io, 18)

    # 4. Both firing and silent forms of debugging and comment checks.
    for rule, samples in {
        "TagTODO": [todo, f"# todo {var}", f'@doc "TODO: {field}"'],
        "TagFIXME": [f"# FIXME: {field}", f"#fixme {var}", f'@moduledoc "FIXME: {field}"'],
        "Dbg": [debug, f"Kernel.dbg(:{var})", f":{verb} |> dbg", f"dbg(:{var}, limit: 1)"],
        "IExPry": [f"IEx.pry() # {verb}", f"if {var}, do: IEx.pry()"],
        "IoInspect": [inspect, f"IO.inspect(:{var}, label: \"{field}\")",
                      f"Elixir.IO.inspect({var})", f"{var} |> IO.inspect()"],
    }.items():
        for index, sample in enumerate(samples):
            yield _source(4, f"check-{rule}-{index}", _module(tag, sample), (rule,),
                          2 if rule.startswith("Tag") else 16)
    for rule, text in (("TagTODO", f'@doc "TODO: {verb}"'), ("TagFIXME", f'@doc "FIXME {verb}"')):
        yield _source(4, "exclude-doc-" + rule, _module(tag, text), (rule,), 0,
                      params={rule: "include_doc: false"})
    yield _source(4, "different-module", _module(tag, f"Other.dbg(:{field})\nOther.inspect(1)"),
                  warning, 0)
    yield _source(4, "inspect-device", _module(tag, f"IO.inspect(:stderr, :{var}, [])"),
                  warning, 0)

    # 5. Threshold boundaries and tokens, including punctuation in strings.
    width = rng.randrange(38, 80)
    for offset in (-1, 0, 1, 7):
        line = f"{var} = :" + "t" * (width + offset - len(var) - 4)
        yield _source(5, f"width-{offset}", line + "\n", ("MaxLineLength",),
                      4 if offset > 0 else 0, params={"MaxLineLength": f"max_length: {width}"})
    for kind, line, code in (("space", " ", 4), ("tab", "\t", 4), ("none", "", 0)):
        yield _source(5, "trailing-" + kind, f"{field} = :ok{line}\n",
                      ("TrailingWhiteSpace",), code)
    for gaps, limit in ((1, 1), (2, 1), (2, 2), (4, 2)):
        text = f"{field} = :a\n" + "\n" * gaps + f"{var} = :b\n"
        yield _source(5, f"blank-{gaps}-{limit}", text, ("RedundantBlankLines",),
                      4 if gaps > limit else 0, params={"RedundantBlankLines": f"max_blank_lines: {limit}"})
    yield _source(5, "separators", f"{var} = 1; {field} = 2; {var} + {field}\n", ("Semicolons",), 4)
    yield _source(5, "quoted-semicolon", f'{var} = ";" # ;\n', ("Semicolons",), 0)
    for i, (value, code) in enumerate(((str(number), 4), (f"{number:_}", 0), ("9999", 0),
                                       ("10000", 4), (str(number) + ".25", 4),
                                       (f'"{number}"', 0))):
        yield _source(5, f"number-{i}", f"{var} = {value}\n", ("LargeNumbers",), code)

    # 6. Names and docs, alias groups, macros, bindings and valid controls.
    for rule, samples in {
        "FunctionNames": [(f"def fetchData({var}), do: {var}", 4),
                          (f"defp fetch_data({var}), do: {var}", 0),
                          (f"defmacro badName({var}), do: {var}", 4)],
        "ModuleNames": [(f"defmodule Sub_bad.{tag} do\nend", 4),
                        (f"defmodule Good.{tag} do\nend", 0)],
        "ModuleDoc": [("def ok, do: :ok", 4), ("@moduledoc false", 0),
                      ('@moduledoc ""', 4), (f'@moduledoc "{verb}"', 0)],
        "AliasOrder": [(f"alias Zed.{tag}\nalias Alpha.{tag}", 4),
                       (f"alias Alpha.{tag}\nalias Zed.{tag}", 0),
                       (f"alias Zed.{tag}\n\nalias Alpha.{tag}", 0)],
        "VariableNames": [(f"def f({var}), do: badName = {var}", 4),
                          ("def f(good_name), do: good_name", 0),
                          (f"def f({var}) do\n  {{badName, _}} = {var}\n  badName\nend", 4)],
    }.items():
        for index, (snippet, code) in enumerate(samples):
            yield _source(6, f"check-{rule}-{index}", _module(tag, snippet), (rule,), code)
    yield _case(6, "doc-script", {"lib/script.exs": _module(tag, "def ok, do: 0")},
                ("ModuleDoc",), 0)

    # 7. Function limits, nested constructs, macros and boolean operators.
    arity = rng.randint(3, 7)
    for size, private, ignore in ((arity, False, False), (arity + 1, False, False),
                                  (arity + 2, True, False), (arity + 2, True, True)):
        params = ", ".join(f"x{i}" for i in range(size))
        source = _module(tag, f"def{'p' if private else ''} {verb}({params}), do: x0")
        yield _source(7, f"arity-{size}-{ignore}", source, ("FunctionArity",),
                      8 if size > arity and not ignore else 0,
                      params={"FunctionArity": f"max_arity: {arity}, ignore_defp: {str(ignore).lower()}"})
    for depth in (1, 2, 3, 4):
        block = f"def {verb}({var}) do\n" + f"if {var} do\n" * depth + ":ok\n" + "end\n" * (depth + 1)
        yield _source(7, f"nest-{depth}", _module(tag, block), ("Nesting",), 8 if depth > 2 else 0)
    for count in (1, 2, 3, 5):
        branches = "".join(f"  if {var} == {i}, do: :ok\n" for i in range(count))
        source = _module(tag, f"def {verb}({var}) do\n{branches}end")
        yield _source(7, f"complexity-{count}", source, ("CyclomaticComplexity",),
                      8 if count >= 3 else 0, params={"CyclomaticComplexity": "max_complexity: 3"})
    for count in (2, 3, 5):
        block = "".join(f"    foo({i})\n" for i in range(count))
        source = _module(tag, f"defmacro {verb}() do\n  quote do\n{block}  end\nend")
        yield _source(7, f"quote-{count}", source, ("LongQuoteBlocks",),
                      8 if count > 3 else 0, params={"LongQuoteBlocks": "max_line_count: 3"})
    for index, op in enumerate(("!", "not ", "")):
        source = _module(tag, f"def {verb}({var}), do: unless {op}{var}, do: :ok")
        yield _source(7, f"unless-{index}", source, ("NegatedConditionsInUnless",), 8 if op else 0)

    # 8. Inline comments, priority and filter interactions and stable order.
    for idx, (text, code) in enumerate((
        ("# credo:disable-for-this-file\n" + body, 0),
        ("# credo:disable-for-next-line\n" + inspect, 0),
        (debug + "# credo:disable-for-previous-line\n" + todo, 2),
        ("# credo:disable-for-lines:2\n" + debug + inspect + todo, 2),
        ("# credo:disable-for-this-file Credo.Check.Warning.IoInspect\n" + inspect + todo, 2),
        ("# credo:disable-for-this-file /Warning/\n" + body, 2),
        ("# credo:disable-for-next-line Credo.Check.Warning.Dbg\n" + inspect, 16),
    )):
        yield _source(8, f"suppress-{idx}", text, io, code)
    for flag, value, code in (("--only", "warning", 16), ("--ignore", "warning", 2),
                              ("--checks", "todo,dbg", 18), ("--ignore-checks", "inspect,todo", 16),
                              ("--min-priority", "high", 16)):
        yield _source(8, "filter-" + flag.lstrip("-"), body, io, code,
                      strict=False, args=(flag, value))
    yield _source(8, "mute-exit", body, io, 0, args=("--mute-exit-status",))
    mixed = {"lib/z.ex": _module(tag, body), "lib/a.ex": _module("Mixed", inspect + todo),
             "lib/b.ex": _module("Middle", debug + f"{var} = {number}")}
    for fmt in ("json", "flycheck", "oneline"):
        yield _case(8, "ordered-" + fmt, mixed, io, 22, fmt=fmt)
    # Vary file count, call ordering, indentation and suppression placement.
    # Each probe has its own independent source-position oracle below.
    for i in range(8):
        files = {}
        active = False
        for j in range(rng.randint(2, 5)):
            lines = [f"defmodule {tag}.Part{j} do", f"  def {verb} do"]
            for _ in range(rng.randint(2, 6)):
                call = rng.choice((inspect.strip(), debug.strip(), "IEx.pry()"))
                if rng.random() < 0.5:
                    lines.append("    # credo:disable-for-next-line")
                else:
                    active = True
                lines.append(" " * rng.randint(4, 13) + call)
            files[f"lib/set_{i}/part_{j}.ex"] = "\n".join([*lines, "  end", "end", ""])
        yield _case(8, f"generated-project-{i}", files, warning, 16 if active else 0)


def _locations(files):
    expected = []
    for name, source in files.items():
        if not name.endswith(".ex"):
            continue
        lines = source.decode().splitlines()
        for i, line in enumerate(lines):
            text = line.lstrip()
            if text.startswith(("IO.inspect(", "dbg(", "IEx.pry(")) and not (
                    i and "disable-for-next-line" in lines[i-1]):
                expected.append((name, i + 1, len(line) - len(text) + 1, text.split("(")[0]))
    return sorted(expected)


def normalize(case: Case, result: Result) -> Result:
    if "json" in case.args and result.stdout:
        data = json.loads(result.stdout.decode("utf-8"), object_pairs_hook=unique)
        return Result(result.code, canonical(data), result.stderr)
    return result


def validate(case: Case, result: Result):
    """Fail the study on an unexpected reference result, including silent failures."""
    if result.code not in case.codes:
        raise ValueError(f"{case.name} returned {result.code}, expected {case.codes}")
    if result.code >= 128:
        arg = case.args[-1]
        if case.name == "missing-config":
            message = f"** (config) Given config file does not exist: /case/{arg}\n\n"
        else:
            message = f"** (credo) Unknown switch for `suggest` command: {arg}\n"
        if result.stdout or result.stderr != message.encode():
            raise ValueError(f"Missing option diagnostic for {case.name}")
        return
    if case.name.startswith("parse-"):
        if result.stderr != (b"info: Some source files could not be parsed correctly and are excluded:"
                             b"\n\n   1) lib/unclosed.ex\n\n"):
            raise ValueError("Missing malformed-file diagnostic")
    elif result.stderr:
        raise ValueError(f"Unexpected stderr for {case.name}")
    if "json" not in case.args:
        if b"lib/a.ex" not in result.stdout or b"lib/z.ex" not in result.stdout:
            raise ValueError("Missing text diagnostics")
        return
    data = json.loads(normalize(case, result).stdout)
    if not isinstance(data, dict) or set(data) != {"issues"} or not isinstance(data["issues"], list):
        raise ValueError("Invalid Credo report")
    bitmap = 0
    for issue in data["issues"]:
        rule = issue["check"].split(".")[-1]
        if (NAMES[rule] != issue["check"] or not issue["message"] or not issue["filename"]
                or issue["category"] != issue["check"].split(".")[2].lower()
                or type(issue["line_no"]) is not int or issue["line_no"] < 1
                or type(issue["priority"]) is not int
                or not {"trigger", "scope", "column", "column_end"}.issubset(issue)):
            raise ValueError(f"Malformed Credo location in {case.name}")
        if case.name.startswith("check-") and case.name.split("-")[1] != rule:
            raise ValueError("Probe did not fire the named rule")
        bitmap |= BIT[issue["category"]]
    if case.name == "scope-0":
        issue, = data["issues"]
        text = case.files["lib/main.ex"].decode().splitlines()
        line = next(i for i, body in enumerate(text) if "IO.inspect(" in body)
        if (issue["line_no"] != line + 1 or issue["column"] != text[line].index("IO.inspect(") + 1
                or issue["column_end"] != issue["column"] + len("IO.inspect")
                or "Nested" not in issue["scope"]):
            raise ValueError("Wrong scope or Unicode position")
    if case.name.startswith("generated-project-"):
        actual = sorted((x["filename"], x["line_no"], x["column"], x["trigger"])
                        for x in data["issues"])
        if actual != _locations(case.files):
            raise ValueError("Wrong generated locations or suppression handling")
    expected = {"override-bit": 18, "mute-exit": 18}.get(case.name, result.code)
    if bitmap != expected:
        raise ValueError(f"Wrong category bitmap for {case.name}")
