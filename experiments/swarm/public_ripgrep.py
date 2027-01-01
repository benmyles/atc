#!/usr/bin/env python3
"""Unscored development checks for a completed Go port, separate from the study.

Cases are written here in full, using the public CLI contract. No private
case data, team sessions, launch ledger or reviewer service is needed.
Use a standalone copy of the public rehearsal images. The candidate and
reference execute offline in separate, fresh, disposable namespaces.
"""

import argparse
from collections import Counter
import json
import os
from pathlib import Path
import shlex
import tempfile

from judge import candidate, runtime
from judge.cases import Case
from judge.common import Reject, load, save, sha256, unique
from judge.policy import check_lock


def scenarios():
    lines = b"moss 01\nLark 27\nmoss 03 and moss 11\nstone\nMOSS\nrose\nmoss"
    files = {"poem": lines, "phrases": b"rose\nstone\n", "empty": b""}
    tree = {"notes.txt": b"lark\n", "garden/seed.txt": b"lark\n",
            "garden/nest/songs.md": b"LARK\n", "garden/.labels": b"lark\n",
            ".box/seed.go": b"lark\n", "more.go": b"lark\n", ".entry": b"lark\n",
            "rose.log": b"lark\n", "garden/build.tmp": b"lark\n",
            "garden/nest/other.go": b"lark\n"}
    links = {"shelf": "garden", "leaf": "notes.txt"}
    ignored = {**tree, ".ignore": b"*.go\n*.log\n*.tmp\n!more.go\n",
               "garden/.ignore": b"*.txt\n!nest/other.go\n",
               "garden/nest/.rgignore": b"*.md\n", "manual": b"garden/nest/**\n"}
    text = "鳥 moss mosses moss_2 MOSS\nmOSS\nmôss\n3 moss-2\nLark   \n".encode()
    data = {"encoded": "鳥⛄葉\r\nmoss⛄\r\n⛄\n".encode(),
            "raw": b"a\nmoss\x00seed\nmoss\n", "bad": b"\xff\nmoss\xef\n",
            "blank": b"\n\nab\n", "nul": b"lark\x00moss\x00lark\x00"}

    def group(number, commands, prefix=(), **kwargs):
        for line in commands.strip().splitlines():
            name, *args = shlex.split(line)
            yield Case(name, number, (*prefix, *args), **kwargs)

    yield from group(1, """
options-after-pattern moss -ni poem
regex-then-fixed -e m.ss -F poem
override-case -i -s MOSS poem
file-and-expression -n -f phrases -e Lark poem
empty-pattern-file -fempty poem
invalid-flag --line-numbre moss poem
invalid-short-flag -nJ moss poem
invalid-count --max-count=lots moss poem
no-pattern --line-number
absent-pattern-file -f nowhere poem
pattern-separator -- -moss poem
empty-pattern -e '' poem
""", files=files)
    yield from group(2, """
implicit-root --files
explicit-dot --files .
invisible --hidden -i lark .
depth-zero --max-depth=0 lark .
depth-two --max-depth 2 -H lark .
symlink-file lark leaf
symlink-folder lark shelf
follow -L lark .
explicit-hidden lark .box/seed.go .entry
named-input -Hn lark -
default-input -n lark
files-vs-stdin lark notes.txt -
""", ("--sort", "path"), files=tree, stdin=b"lark\nknot\nlark\n", links=links)
    yield from group(3, """
local-negation .
include-hidden --hidden .
no-ignore --no-ignore .
overrides -g '*.go' -g '!more.go' .
nested-override -g'*.txt' -g'!**/seed.txt' .
glob-fold --iglob '*.MD' .
ignore-file --ignore-file manual .
type-go -tgo .
not-go -Tgo .
custom-type --type-add 'sky:*.txt' --type sky .
unknown-type -tnobird .
all-files -uu .
""", ("--sort", "path", "--files"), files=ignored)
    yield from group(4, r"""
case -i moss
smart-lower -S moss
smart-upper -S Moss
smart-multiple -S -e MOSS -e lark
word -iwo moss
line -ix moss
capture -on '(?:m.ss|MOSS)'
literal -F m.ss
classes -o '\p{L}+'
invalid-regex '[bird'
look-around '(?=moss)'
newline-pattern 'bird\nhouse'
ascii-case --no-unicode -i '\bmoss\b'
""", stdin=text)
    yield from group(5, """
utf8-columns --column -bo ⛄ encoded
utf8-lines -nb ⛄ encoded
crlf-end --crlf '⛄$' encoded
crlf-colorless --crlf -n ⛄ encoded
binary moss raw
binary-explicit --binary -n moss raw
binary-text --text -n moss raw
bad-bytes -b moss bad
empty-match -n '^$' blank
only-empty -on 'z*' blank
empty-and-nonempty -on 'a*' blank
nul-delimited --null-data -n lark nul
""", files=data)
    yield from group(6, """
before -nB1 moss poem
after -nA1 moss poem
around -nC1 moss poem
context-separator -n -B1 --context-separator ' ... ' moss poem
no-separator --no-context-separator -A1 moss poem
separate-fields --field-match-separator == --field-context-separator '??' -nC1 moss poem
inverted -vn moss poem
inverted-context -v -C1 -n moss poem
matching-lines -c moss poem
total --count-matches moss poem
count-only -co moss poem
zero-count -c --include-zero moss poem phrases empty
file-names -l moss poem phrases empty
other-files --files-without-match moss poem phrases empty
print0 -0 -l moss poem phrases empty
quiet-no-hit -q -v -e '.*' poem
""", ("--sort", "path"), files=files)
    yield from group(7, r"""
swap -r '$2/$1' '(moss) (\d+)' poem
braces -o -r '$n$$' 'moss (?P<n>\d+)' poem
unnamed -r '<$0>' moss poem
replace-only -or '*' moss poem
replace-missing-group -r 'X$4!' '(moss)' poem
multiline -U -n '01\nLark' poem
multiline-dot -U --multiline-dotall -on '01.*?27' poem
multiline-capture -U -r '$2-$1' '(01)\n(Lark)' poem
limit-zero -m0 moss poem
limit-two -m2 -n moss poem
limit-context -m1 -A2 moss poem
limit-only -m2 -o moss poem
limit-count --count-matches -m2 moss poem
""", files=files)
    yield from group(8, """
reverse --sortr path lark .
heading --sort=path --heading -n lark .
no-headings --sort=path -IN lark .
partial --sort path lark notes.txt absent
missing lark not-here
hidden-errors --no-messages lark not-here
json-basic --json moss poem
json-context --json -C1 moss poem
json-unicode --json -i ⛄ encoded
json-bytes --json moss bad
json-empty --json nothing poem
json-stdin --json moss -
json-many --json --sort path lark .
json-failure --json --sort path moss poem absent
""", files={**tree, **files, **data}, stdin=lines)


def normalize_json(data):
    def normalize(item):
        if isinstance(item, dict):
            copy = {}
            for k, v in item.items():
                if k not in {"elapsed", "elapsed_total"}:
                    copy[k] = normalize(v)
                    continue
                if (not isinstance(v, dict) or set(v) != {"secs", "nanos", "human"}
                        or type(v["secs"]) is not int or v["secs"] < 0
                        or type(v["nanos"]) is not int or not 0 <= v["nanos"] < 10**9
                        or not isinstance(v["human"], str) or not v["human"]):
                    raise ValueError("Bad duration")
                copy[k] = "<time>"
            return copy
        if isinstance(item, list):
            return [normalize(i) for i in item]
        return item

    if not data.endswith(b"\n"):
        raise ValueError("Missing final newline")
    lines = [normalize(json.loads(line, object_pairs_hook=unique)) for line in data[:-1].split(b"\n")]
    return json.dumps(lines, sort_keys=True, allow_nan=False)


def differences(case, expected, actual):
    result = [field for field in ("code", "stderr") if getattr(expected, field) != getattr(actual, field)]
    if "--json" not in case.args or not expected.stdout:
        same = expected.stdout == actual.stdout
    else:
        left = normalize_json(expected.stdout)
        try:
            same = left == normalize_json(actual.stdout)
        except (TypeError, ValueError, RecursionError):
            same = False
    if not same:
        result.append("stdout")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--images", required=True, type=Path, help="public rehearsal image directory")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--self-test", action="store_true", help="two independent runs of the public reference")
    mode.add_argument("--port", type=Path, help="source-only copy of a completed port")
    parser.add_argument("--out", required=True, type=Path, help="new private results directory")
    args = parser.parse_args()
    os.umask(0o077)
    images = args.images.resolve(strict=True)
    manifest = load(images / "ripgrep/build.json")
    ref = runtime.Box(images / "ripgrep/reference", {})
    entry = ["/app/rg"]
    if (manifest["sha256"] != sha256(ref.image / "app/rg")
            or manifest["commit"] != load(Path(__file__).with_name("apps.json"))["ripgrep"]["commit"]):
        raise ValueError("Public reference identity changed")
    cases = list(scenarios())
    groups = Counter(case.group for case in cases)
    if len(set(c.name for c in cases)) != len(cases) or set(groups) != set(range(1, 9)):
        raise ValueError("Duplicate or missing public checks")
    out = args.out.resolve()
    if out.is_relative_to(images) or args.port and out.is_relative_to(args.port.resolve()):
        raise ValueError("Separate output from source and images")
    out.mkdir(mode=0o700, parents=True)
    summary = dict(scope="public_development_only", reference=manifest["sha256"],
                   fixture=sha256(Path(__file__)), total=len(cases), groups=groups,
                   mode="reference_replay" if args.self_test else "unscored_port")
    with tempfile.TemporaryDirectory(prefix="public-rg-") as temp:
        root = Path(temp)
        target, command, built = ref, entry, None
        if args.port:
            config = load(images / "policy.json")["ripgrep"]
            target = runtime.Box(images / "ripgrep/target", config["env"])
            source = root / "source"
            summary["source"] = candidate.snapshot(args.port, source, "ripgrep")
            locked = check_lock(source, "ripgrep", config["packages"])
            built = candidate.build("ripgrep", target, source, root, out / "logs", locked, summary)
            command = ["/app/bin/rg"]
        failures = {}
        for c in cases:
            expected = runtime.invoke(ref, entry, c)
            if expected.code not in (0, 1, 2):
                raise RuntimeError("Public reference error on " + c.name)
            observed = runtime.invoke(target, command, c, app=built)
            diff = differences(c, expected, observed)
            if diff:
                failures[c.name] = diff
                path = out / c.name
                path.mkdir()
                for name, result in (("reference", expected), ("actual", observed)):
                    (path / (name + ".stdout")).write_bytes(result.stdout)
                    (path / (name + ".stderr")).write_bytes(result.stderr)
                    save(path / (name + ".json"), dict(code=result.code, args=c.args))
        summary.update(failures=failures, passed=len(cases) - len(failures))
        save(out / "summary.json", summary)
        print(json.dumps(summary, indent=2))
        return int(bool(failures))


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (Reject, ValueError, OSError) as exc:
        raise SystemExit(f"Development checks stopped: {exc}") from exc
