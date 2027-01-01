"""Public output and input conventions shared by both arms and the evaluator."""

CONTRACTS = {
    "rrrene/credo": """
## Credo evaluation interface

Use the release's `suggest` command (also the default). Support `--no-color`
and `--format json`, `oneline` and `flycheck`. Match the corresponding upstream
formatters, issue order, positions, messages, scope, priority and exit bitmap.
JSON object key order and whitespace between tokens are immaterial. Preserve
the array order, all values, stderr and line breaks in text formats.

Support declarative `.credo.exs` data, including configuration in parent and
`config/` directories, named configurations and `--config-file`. Parse data
only. The subset is literal maps with atom keys, lists, strings, integers,
booleans, priority atoms and check tuples with a module name and a keyword
list. Use `configs`, `name`, `files` (`included`, `excluded`), `strict`, `color`
and `checks` (`enabled`, `disabled`, `extra`). For example

```elixir
%{configs: [%{name: "default", checks: %{enabled: [
  {Credo.Check.Warning.Dbg, []},
  {Credo.Check.Readability.MaxLineLength, [max_length: 80, priority: :high]}
]}}]}
```

Only the twenty checks listed in the task are in scope. Do not execute
configuration or source code. Include stdin with optional filename,
strict/minimum priority, filters, inline configuration comments and file
selection as described in the upstream configuration guides.
""",
    "conventional-changelog/commitlint": """
## commitlint evaluation interface

Use the release's lint, read, format, default ignore, parser and strict exit
semantics. Support stdin, `--edit FILE`, `--last`, `--from REF` and `--to REF`
on local Git history, `--config FILE`, `--no-color`, `--verbose`, `--quiet`,
`--help-url URL` and `--strict`. Use upstream plain text output by default.
Also expose these machine-readable operations through the same executable.

* `--json` prints the CLI report with `valid`, `errorCount`, `warningCount`
  and `results`. Each result is the upstream lint outcome with `input`,
  `valid`, `errors` and `warnings`. Each diagnostic has `name`, `level`,
  `valid` and `message`. Respect input order and diagnostic order. JSON
  object key order and whitespace between tokens are immaterial.
* `--batch` reads a nonempty JSON array of message strings from stdin.
  Include empty strings and ignored messages as lint outcomes.
* Provide a public `Commitlint.lint(message, config)` with JSON string keys
  returning one lint outcome. Expose this API as `--lint` reading a JSON
  object with `message` and `config` from stdin, printing that single outcome.
  The API consumes the supplied config directly without file discovery.

Discover `.commitlintrc.json` from the current directory upwards unless
`--config` is supplied. Support `rules`, `defaultIgnores`, `helpUrl`, a
`messages` object replacing the diagnostic message by rule name, and `extends`
with a string or array of relative JSON paths or
`@commitlint/config-conventional` (including its parser preset). Resolve paths
relative to the declaring file. Apply parents left to right, then local
overrides. Merge rules and messages by name, replacing complete tuples while
preserving first insertion order. Do not execute JS configuration or plugins.

Normally exit 1 for lint errors and 0 otherwise. Strict mode exits 3 for
errors, 2 for warnings only, 0 otherwise. These statuses apply to the API too.
For invalid requests exit 9 with empty stdout and one line on stderr. Use
`error: input` for malformed batch/API input or empty ordinary stdin,
`error: config` for missing or malformed configuration files,
`error: cycle` for cyclic extends, `error: rules` for unknown rules or
invalid tuples and `error: options` for unsupported or conflicting options.
""",
}
