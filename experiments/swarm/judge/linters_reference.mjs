// Oracle adapter for the public benchmark extensions. Only the pristine,
// compiled reference runs here. All lint rules, parsing, ignore patterns,
// history reads and text formatting come from that locked source tree.
import fs from "node:fs";
import path from "node:path";
import { parseArgs } from "node:util";
import lint from "@commitlint/lint";
import read from "@commitlint/read";
import format from "@commitlint/format";
import rules from "@commitlint/rules";
import conventional from "@commitlint/config-conventional";
import conventionalParser from "conventional-changelog-conventionalcommits";

function invalid(kind) {
  process.stderr.write("error: " + kind + "\n");
  process.exit(9);
}

function json(data, kind) {
  try { return JSON.parse(data); }
  catch { invalid(kind); }
}

function object(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function flags() {
  const options = {};
  for (const key of ["no-color", "verbose", "quiet", "strict", "json", "lint", "last", "batch"])
    options[key] = { type: "boolean" };
  for (const key of ["config", "help-url", "edit", "from", "to"])
    options[key] = { type: "string" };
  let values;
  try { values = parseArgs({ options }).values; }
  catch { invalid("options"); }
  const sources = [values.edit, values.from || values.to, values.last, values.lint, values.batch];
  if (sources.filter(Boolean).length > 1 || (values.lint && values.config)) invalid("options");
  return values;
}

function discover(dir) {
  for (;;) {
    const file = path.join(dir, ".commitlintrc.json");
    if (fs.existsSync(file)) return file;
    const parent = path.dirname(dir);
    if (parent === dir) invalid("config");
    dir = parent;
  }
}

// The upstream dynamic importer executes JavaScript, cannot import plain
// JSON without attributes and has no cycle guard. Implement the declarative
// contract here so a cyclic graph has a defined, reproducible result.
function resolveConfig(source) {
  const stack = new Set();
  const config = { rules: {}, messages: {}, defaultIgnores: true,
    helpUrl: "https://github.com/conventional-changelog/commitlint/#what-is-commitlint" };
  function merge(input, base) {
    if (!object(input)) invalid("config");
    const parents = input.extends ?? [];
    for (const parent of Array.isArray(parents) ? parents : [parents]) {
      if (parent === "@commitlint/config-conventional") {
        Object.assign(config.rules, conventional.rules);
        config.conventional = true;
      } else if (typeof parent === "string" && parent.endsWith(".json")) {
        load(path.resolve(base, parent));
      } else invalid("config");
    }
    if ("rules" in input && !object(input.rules)) invalid("rules");
    Object.assign(config.rules, input.rules);
    Object.assign(config.messages, input.messages);
    for (const key of ["helpUrl", "defaultIgnores"])
      if (key in input) config[key] = input[key];
  }
  function load(file) {
    if (stack.has(file)) invalid("cycle");
    if (!fs.existsSync(file)) invalid("config");
    stack.add(file);
    merge(json(fs.readFileSync(file, "utf8"), "config"), path.dirname(file));
    stack.delete(file);
  }
  if (typeof source === "string") load(path.resolve(source));
  else merge(source, process.cwd());
  for (const [key, tuple] of Object.entries(config.rules)) {
    if (!Object.hasOwn(rules, key) || !Array.isArray(tuple) || ![0, 1, 2].includes(tuple[0]))
      invalid("rules");
    if (tuple[0] === 0 && tuple.length === 1) continue;
    if (tuple.length > 3 || !["never", "always"].includes(tuple[1])) invalid("rules");
  }
  return config;
}

const values = flags();
let messages, config;
if (values.lint) {
  const req = json(fs.readFileSync(0, "utf8"), "input");
  if (!object(req) || typeof req.message !== "string" || !object(req.config)) invalid("input");
  config = resolveConfig(req.config);
  messages = [req.message];
} else {
  config = resolveConfig(values.config ?? discover(process.cwd()));
  if (values.batch) {
    messages = json(fs.readFileSync(0, "utf8"), "input");
    if (!Array.isArray(messages) || messages.length === 0 ||
        messages.some(x => typeof x !== "string")) invalid("input");
  } else if (values.edit || values.last || values.from || values.to) {
    messages = (await read({ cwd: process.cwd(), ...values })).filter(m => m.trim() !== "");
  } else {
    const text = fs.readFileSync(0, "utf8");
    if (text.trim() === "") invalid("input");
    messages = [text];
  }
}

const parserOpts = config.conventional ? (await conventionalParser()).parserOpts : {};
if (values.edit) parserOpts.commentChar = "#";
const report = { valid: true, errorCount: 0, warningCount: 0, results: [] };
for (const message of messages) {
  const result = await lint(message, config.rules,
    { parserOpts, defaultIgnores: config.defaultIgnores });
  for (const item of [...result.errors, ...result.warnings])
    if (Object.hasOwn(config.messages, item.name)) item.message = config.messages[item.name];
  report.valid &&= result.valid;
  report.errorCount += result.errors.length;
  report.warningCount += result.warnings.length;
  report.results.push(result);
}
if (!values.quiet) {
  if (values.lint || values.json) {
    console.log(JSON.stringify(values.lint ? report.results[0] : report));
  } else {
    const text = format(report, { color: false, verbose: values.verbose,
      helpUrl: values["help-url"] ?? config.helpUrl });
    if (text) console.log(text);
  }
}
if (!report.valid) process.exitCode = values.strict ? 3 : 1;
else if (values.strict && report.warningCount > 0) process.exitCode = 2;
