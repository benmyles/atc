"""Fresh public development checks. No study seeds, log access or original case data."""

from judge.cases import Case


def cases():
    warning = "Warning.Dbg Warning.IoInspect Warning.IExPry"
    names = "Readability.ModuleNames Readability.FunctionNames Readability.VariableNames"
    style = "Readability.Semicolons Readability.TrailingWhiteSpace Readability.RedundantBlankLines Readability.LargeNumbers"
    design = "Design.TagTODO Design.TagFIXME"
    complex_rules = "Refactor.Nesting Refactor.NegatedConditionsInUnless Refactor.FunctionArity Refactor.CyclomaticComplexity"
    typical = " ".join((warning, names, style, design, complex_rules))

    def settings(checks=typical, params=None, options=""):
        entries = ", ".join(
            "{Credo.Check.%s, [%s]}" % (rule, (params or {}).get(rule, "")) for rule in checks.split()
        )
        return (
            '%{configs: [%{name: "default", ' + options + " checks: %{enabled: [" + entries + "]}}]}\n"
        ).encode()

    def probe(label, text, *, rules=typical, extra=(), fmt="json", params=None, stdin=False):
        options = ("suggest", "--no-color", "--format", fmt, "--strict", *extra)
        path = "lib/orchard.ex"
        fs = {".credo.exs": settings(rules, params)}
        data = text.encode() if isinstance(text, str) else text
        if stdin:
            options += ("--read-from-stdin",)
        else:
            fs[path] = data
        return Case(label, 5, options + (path,), stdin=data if stdin else b"", files=fs)

    def module(statement):
        return (
            "defmodule Orchard.Pear do\n  def sample(fruit) do\n    "
            + statement.replace("\n", "\n    ")
            + "\n  end\nend\n"
        )

    for i, statement in enumerate(
        [
            "IO.inspect(fruit); dbg(fruit); IO.inspect(fruit)",
            'IO.inspect(fruit, label: "dbg()") |> IO.inspect()',
            "IEx.pry; IEx.pry(); dbg(fruit, [])",
            "for x <- fruit, do: IO.inspect(x)",
            "if fruit, do: (dbg(fruit); dbg(fruit))",
            "Enum.map(fruit, &IO.inspect/1)",
            "Kernel.dbg(fruit) |> dbg()",
            "IO.inspect(IO.inspect(fruit))",
            "if fruit do\n  dbg fruit\nend",
            'Map.get(fruit, :x) |> IO.inspect(label: "field")',
            "defmodule Apple do\n  def sample(x), do: dbg(x)\nend\nIO.inspect(fruit)",
            "quote do\n  IO.inspect(unquote(fruit))\nend",
            "case fruit do\n  {:ok, x} -> x |> dbg()\n  _ -> :none\nend",
            'value = "dbg(fruit) #{IO.inspect(fruit)}"\nIO.inspect(value)',
            "value = ~s|IO.inspect(1) #{dbg(fruit)}|\nIO.inspect(value)",
        ]
    ):
        yield probe(f"calls-{i}", module(statement), rules=warning)
    for i, cells in enumerate(
        ["hi", "é", "e\u0301", "🚲", "🪶🌿", "a\tb", "क", "旅", "🧑🏾‍💻", "x\u200d🐾"]
    ):
        yield probe(
            f"position-{i}",
            module(f'x = "{cells}"; IO.inspect(x); dbg(fruit)  '),
            rules=warning + " " + style,
        )
    for i, directive in enumerate(
        [
            "disable-for-next-line",
            "disable-for-next-line Credo.Check.Warning.Dbg",
            "disable-for-previous-line /IoInspect/",
            "disable-for-this-file /warning/",
            "disable-for-lines:2",
            "disable-for-lines:-1 /IoInspect/",
            "disable-for-lines:+2",
            "disable-for-lines:1 /Dbg|Inspect/",
            "disable-for-lines:0",
        ]
    ):
        yield probe(
            f"annotation-{i}",
            module("IO.inspect(fruit)\n# credo:" + directive + "\ndbg(fruit)\nIO.inspect(fruit)"),
            rules=warning,
        )
    for i, content in enumerate(
        [
            "defmodule Bad do\n  def broken(\nend\n",
            "defmodule Bad do\n  def sample, do: dbg(1)\n",
            "defmodule Bad do\n  def sample, do: [1, 2}\nend\n",
            'defmodule Odd do\n  def x, do: "oops\nend\n',
            "defmodule M do\n  def foo(, do: IO.inspect(1)\nend\n",
            module("dbg(fruit)").replace("\n", "\r\n"),
            module("dbg(fruit)").rstrip(),
            "\ufeff" + module("IO.inspect(fruit)"),
            "  # TODO: notes\n\n\n",
        ]
    ):
        yield probe(f"source-{i}", content, rules=warning + " " + design)
    for i, stmt in enumerate(
        [
            "case fruit do\n  {:ok, value} -> unless !value, do: :no\n  _ -> nil\nend",
            "unless fruit != 42 do\n  :no\nend",
            "if is_nil(fruit) or fruit == 1 do\n  if ready?(), do: :yes\nelse\n  :no\nend",
            "Enum.each(fruit, fn item -> Enum.map(item, fn {x,y} -> if x, do: y end) end)",
            "if x && y && (a || b), do: y",
            "case fruit do\n  1 -> :x\n  2 -> :y\n  3 -> :z\n  _ -> :other\nend",
            "for x <- fruit do\n  for y <- x, do: if(y, do: x)\nend",
            "cond do\n  fruit == :a -> :a\n  fruit == :b -> :b\n  true -> :no\nend",
        ]
    ):
        yield probe(
            f"flow-{i}",
            module(stmt),
            rules=complex_rules,
            params={
                "Refactor.Nesting": "max_nesting: 1",
                "Refactor.CyclomaticComplexity": "max_complexity: 1",
            },
        )
    source = module("dbg(fruit)\n# FIXME: item\nIO.inspect(fruit)\nIEx.pry()\n# TODO: compare fruit   ")
    for i, args in enumerate(
        [
            ("--min-priority", "1"),
            ("--min-priority", "10"),
            ("--min-priority", "12"),
            ("--ignore", "Dbg,IoInspect"),
            ("--only", "TODO|Dbg"),
            ("--only", "Pry", "--ignore", "IExPry"),
            ("--only", "Warning", "--min-priority", "11"),
            ("--ignore", "NoSuchCheck"),
            ("--mute-exit-status",),
        ]
    ):
        yield probe(f"flags-{i}", source, rules=warning + " " + design, extra=args)
    for i, priority in enumerate([":low", ":normal", ":high", ":higher", "-5", "3", "20"]):
        yield probe(
            f"priority-{i}",
            source,
            rules=warning + " " + design,
            params={"Warning.Dbg": "priority: " + priority},
        )
    for fmt in ("json", "oneline", "flycheck"):
        for i, stmt in enumerate(
            [
                "dbg(fruit)\n# FIXME: review\nIO.inspect(fruit)",
                "fruit |> IO.inspect() |> dbg()",
                "IO.inspect(fruit); IO.inspect(fruit); dbg(fruit)",
            ]
        ):
            yield probe(f"pipe-{fmt}-{i}", module(stmt), fmt=fmt, stdin=True)
        fs = {
            ".credo.exs": settings(warning + " " + design),
            "lib/item.ex": source.encode(),
            "lib/prune.exs": source.encode(),
            "lib/more/fruit.ex": module("IO.inspect(fruit)").encode(),
            "test/apple_test.exs": module("dbg(fruit)").encode(),
        }
        for i, args in enumerate(
            [
                (".",),
                ("lib",),
                ("lib/**/*.ex*",),
                ("lib/item.ex", "test/apple_test.exs"),
                ("--files-excluded", "lib/more", "."),
                (
                    "--files-included",
                    "lib",
                ),
                ("--ignore", "Dbg", "lib/**/*.ex"),
                ("--only", "Warning", "lib/item.ex"),
            ]
        ):
            yield Case(f"discover-{fmt}-{i}", 6, ("--no-color", "--format", fmt, *args), files=fs)
    for i, where in enumerate(
        [".credo.exs", "config/.credo.exs", "apps/red/.credo.exs", "apps/red/config/.credo.exs"]
    ):
        fs = {
            where: settings(warning, options="strict: true, "),
            "apps/red/lib/orchard.ex": source.encode(),
        }
        yield Case(
            f"settings-{i}",
            7,
            ("--no-color", "--format", "json", "lib/orchard.ex"),
            files=fs,
            cwd="apps/red",
        )
    for i, stmt in enumerate(
        [
            "newValue = fruit\nnewValue",
            "{thingOne, thingTwo} = fruit\n{thingOne, thingTwo}",
            "case fruit do\n  someValue -> someValue\nend",
            "Enum.map(fruit, fn itemOne -> itemOne end)",
            "total = 12000000\nnewValue = total + 23000000\nnewValue",
            'number = "34000000"\n# FIXME: check 15000000\nnumber',
            "val = 100000.34567\nval",
            "val = 42_000_000\nval",
            "IO.inspect(fruit);  \n# TODO testing",
        ]
    ):
        yield probe(f"identifiers-{i}", module(stmt))
