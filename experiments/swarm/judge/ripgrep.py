"""Private Linux ripgrep cases. Only JSON serialization and clocks are incidental."""

import json
import random
import re

from .cases import Case, Result
from .common import canonical, unique


def _bytes(value):
    return value if isinstance(value, bytes) else value.encode()


def _case(group, name, args, stdin="", *, files=None, links=None, code=0):
    return Case(name, group, tuple(args), _bytes(stdin),
                {path: _bytes(text) for path, text in (files or {}).items()},
                links or {}, codes=(code,))


def cases(seed: int):
    rng = random.Random(seed)
    n = rng.randrange(100, 99999)
    word = "key" + str(rng.randrange(1000000))
    other = "alt" + str(n)
    wide = rng.choice(["東京", "🦊", "é", "雪π", "⛄"])
    title = word.capitalize()
    line = word + "\n"
    stream = f"{word}\n{title}\n{other}\n{word} {word}\n"
    missing = f"missing-{n}"
    names = [f"a-{word}.txt", f"b-{n}.txt", "sub/white space.go"]
    files = {names[0]: stream, names[1]: f"{other}\n", names[2]: f"x{word}x\n"}
    ordered = ["--sort", "path"]

    # 1. Parsing, conflicting flags, patterns from arguments, stdin and files.
    for label, flags in [
        ("sensitive", ["-i", "-s"]), ("insensitive", ["-s", "-i"]),
        ("line-on", ["-Nn"]), ("line-off", ["-nN"]),
        ("count-lines", ["--count-matches", "--count"]),
        ("count-all", ["--count", "--count-matches"]),
        ("case-long", ["--ignore-case", "--case-sensitive", "--smart-case"]),
    ]:
        yield _case(1, "precedence-" + label, [*flags, word], stream)
    yield _case(1, "precedence-fixed-off", ["-F", "--no-fixed-strings", "^" + word + "$"], stream)
    yield _case(1, "dash-pattern", ["--", "-" + word], "-" + line)
    yield _case(1, "equals-pattern", ["--regexp=" + word, "-"], stream)
    yield _case(1, "pattern-file", ["-nf", "pats", "-"], stream,
                files={"pats": f"^{word}$\n{other}"})
    yield _case(1, "pattern-stdin", ["-f", "-", names[0]], f"{other}\n", files=files)
    yield _case(1, "mixed-patterns", ["-e", title, "-f", "pats", "-"], stream,
                files={"pats": other + "\n"})
    yield _case(1, "unknown-flag", ["--unknown-" + word, word], stream, code=2)
    yield _case(1, "bad-count", ["--max-count", word, "."], stream, code=2)
    yield _case(1, "missing-pattern-file", ["-f", missing], stream, code=2)
    yield _case(1, "bad-regex", ["[" + word], stream, code=2)

    # 2. Per-path traversal, explicit file behavior and relative symlink targets.
    tree = {**files, ".secret": line, f".d/{word}": line, "sub/nested/deep": line}
    for label, flags in [
        ("visible", []), ("hidden", ["--hidden"]), ("short", ["-."]),
        ("depth-one", ["-d1"]), ("depth-two", ["--max-depth", "2"]),
        ("depth-three", ["--hidden", "-d3"]), ("unrestricted", ["-uu"]),
    ]:
        yield _case(2, "walk-" + label, [*ordered, *flags, word, "."], files=tree)
    yield _case(2, "explicit-hidden", [word, ".secret"], files=tree)
    yield _case(2, "explicit-file", ["-n", word, names[0]], files=tree)
    yield _case(2, "explicit-stdin", ["-nH", word, "-"], stream)
    yield _case(2, "mixed-stdin", ["-j1", "-H", word, "-", names[0]], line, files=tree)
    yield _case(2, "space-path", ["-H", word, names[2]], files=tree)
    yield _case(2, "directory", [*ordered, word, "sub"], files=tree)
    links = {f"link-{n}": names[0], "alias": "sub"}
    yield _case(2, "symlink-default", [*ordered, word, "."], files=tree, links=links)
    yield _case(2, "symlink-follow", [*ordered, "-L", word, "."], files=tree, links=links)
    yield _case(2, "symlink-explicit", [word, f"link-{n}"], files=tree, links=links)
    yield _case(2, "files-only", [*ordered, "--files", "."], files=tree)

    # 3. Nested exceptions, the interaction of ignore sources, glob and type rules.
    ignored = {"root.txt": line, "ignore.txt": line, "source.go": line, "test.TXT": line,
               "sub/keep.txt": line, "sub/omit.txt": line, "sub/code.py": line,
               "sub/log.tmp": line, "sub/nested/ok.txt": line, "out/secret.txt": line,
               ".ignore": "*.txt\nout/\n", "sub/.ignore": "!keep.txt\n*.tmp\n",
               "sub/nested/.ignore": "!ok.txt\n", ".rgignore": "!root.txt\n"}
    for label, flags in [
        ("nested", []), ("no-ignore", ["--no-ignore"]),
        ("no-dot", ["--no-ignore-dot"]), ("glob-include", ["-g", "*.txt"]),
        ("glob-exclude", ["-g", "!sub/**"]), ("iglob", ["--iglob", "*.txt"]),
        ("glob-braces", ["-g", "*.{go,py}"]), ("glob-last", ["-g", "*.txt", "-g", "!sub/*"]),
        ("go-only", ["-tgo"]), ("no-go", ["-Tgo"]),
        ("custom", ["--type-add", "custom:*.TXT", "-tcustom"]),
        ("combine", ["-tgo", "-tpy"]), ("unrestricted", ["-u", "-g", "!out/**"]),
    ]:
        yield _case(3, "ignore-" + label, [*ordered, *flags, word, "."], files=ignored)
    yield _case(3, "ignore-explicit", [word, "ignore.txt"], files=ignored)
    yield _case(3, "ignore-external", [*ordered, "--ignore-file", "rules", word, "."],
                files={**ignored, "rules": "*.go\n"})
    yield _case(3, "ignore-vcs", [*ordered, "--no-require-git", word, "."],
                files={**files, ".gitignore": "*.txt\n"})
    yield _case(3, "ignore-vcs-off", [*ordered, "--no-require-git", "--no-ignore-vcs", word, "."],
                files={**files, ".gitignore": "*.txt\n"})
    yield _case(3, "unknown-type", ["--type", word, word, "."], files=files, code=2)

    # 4. Multiple regexes, literals, case handling and word boundaries.
    subject = f"{word}\n{word}x\nx{word}\n{title}\n{word} {word}\n{other}\n{word}.\n"
    for label, flags in [
        ("literal", ["-F", word + "."]), ("wild", [word + "."]),
        ("multi", ["-e", "^" + title, "-e", other]), ("or", [f"{word}|{other}"]),
        ("insensitive", ["-i", word]), ("smart-lower", ["-S", word]),
        ("smart-upper", ["-S", title]), ("inline", ["(?i)^" + word + "$"]),
        ("word", ["-w", word]), ("whole", ["-x", word]),
        ("whole-insensitive", ["-ix", word]), ("class", ["-o", r"[a-z]+[0-9]+"]),
        ("lazy", ["-o", r"k.*?\d"]), ("brace", ["-o", r"\d{1,3}"]),
        ("anchor", [f"^({word}) ($|{word}$)"]), ("boundaries", [r"\b" + word + r"\b"]),
    ]:
        yield _case(4, "match-" + label, flags, subject)
    yield _case(4, "negative-result", ["-w", word], "x" + word + "x\n", code=1)

    # 5. Byte positions, Unicode, invalid UTF-8, binary, CRLF and empty matches.
    unistr = f"{wide}{word}\n{wide} {wide}{word} {word}\n"
    yield _case(5, "unicode-offset", ["-nbo", word], unistr)
    yield _case(5, "unicode-column", ["--column", "-no", word], unistr)
    yield _case(5, "unicode-word", ["-w", word], "π" + line + " " + line)
    yield _case(5, "ascii-word", ["--no-unicode", "-w", word], "π" + line + " " + line)
    yield _case(5, "unicode-class", ["-o", r"\p{L}+"], unistr)
    yield _case(5, "unicode-fold", ["-i", "Σ"], f"{word}σ\n{word}ς\n")
    crlf = f"{word}\r\n{other}\r\n{word}\r\n"
    yield _case(5, "crlf", ["--crlf", "-bn", word + "$"], crlf)
    yield _case(5, "crlf-anchor", [word + "$"], crlf, code=1)
    yield _case(5, "unterminated", ["-n", word], f"first\n{word}")
    data = b"\0pre" + line.encode() + b"\xff\n"
    yield _case(5, "binary-recursive", [*ordered, word, "."], files={"binary": data}, code=1)
    yield _case(5, "binary-text", ["-an", word, "binary"], files={"binary": data})
    yield _case(5, "binary-explicit", ["--binary", word, "binary"], files={"binary": data})
    yield _case(5, "invalid-utf8", ["-an", word], b"\xff" + line.encode())
    yield _case(5, "null-data", ["--null-data", "-n", word], f"no\0{word}\nsecond\0last")
    yield _case(5, "empty-pattern", ["-n", ""], stream)
    yield _case(5, "empty-lines", ["-n", "^$"], f"\n{word}\n\n")
    yield _case(5, "empty-only", ["-o", "^"], stream)

    # 6. Overlapping and disjoint context regions, inversions and count modes.
    chunks = f"before\n{word}\nnext\n{word} {word}\n1\n2\n3\n4\n{word}\nafter\n"
    for label, flags in [
        ("before", ["-B2"]), ("after", ["-A2"]), ("both", ["-C1"]),
        ("combine", ["-A2", "-B1"]), ("split", ["-C1", "--context-separator=***"]),
        ("no-split", ["-C1", "--no-context-separator"]),
        ("fields", ["-C1", "--field-context-separator=~", "--field-match-separator=|"]),
        ("invert", ["-v"]), ("invert-before", ["-vB1"]), ("pass", ["--passthru"]),
        ("lines", ["-c"]), ("occurrences", ["--count-matches"]),
        ("only-count", ["-oc"]), ("inverted-count", ["-vc"]),
    ]:
        yield _case(6, "context-" + label, ["-n", *flags, word], chunks)
    for label, flags in [
        ("matching", ["-l"]), ("nonmatching", ["--files-without-match"]),
        ("include-zero", ["-c", "--include-zero"]), ("binary-paths", ["-l0"]),
    ]:
        yield _case(6, "paths-" + label, [*ordered, *flags, word, "."], files=files)

    # 7. Substitutions, multi-line behavior and match limits.
    pair = f"{word}:{n}"
    pairs = f"item {pair}, {other}:0\n{pair}\n"
    regex = r"([a-z0-9]+):([0-9]+)"
    for label, replacement in [
        ("swap", "$2/$1"), ("braced", "${1}X${2}Y"), ("full", "<$0>"),
        ("literal", "$$1"), ("unknown", "$3"), ("delete", ""),
    ]:
        yield _case(7, "replace-" + label, ["-r", replacement, regex], pairs)
    yield _case(7, "replace-named", ["-or", "$num ($name)", r"(?P<name>\w+):(?P<num>\d+)"], pairs)
    yield _case(7, "replace-only", ["-nor", "$1:$2", regex], pairs)
    yield _case(7, "replace-optional", ["-r", "[$1]", f"(item )?{pair}"], pairs)
    yield _case(7, "multiline", ["-Un", word + r"\n" + title], stream)
    yield _case(7, "multiline-dotall", ["-U", "--multiline-dotall", "-o", word + ".*" + other],
                stream)
    yield _case(7, "multiline-replace", ["-Ur", "$2+$1", f"({word})\\n({title})"], stream)
    yield _case(7, "multiline-rejected", [word + r"\n"], stream, code=2)
    yield _case(7, "max-count", ["-om1", word], f"{word} {word}\n" + stream)
    yield _case(7, "max-count-context", ["-m1", "-A2", word], stream)
    yield _case(7, "max-count-each", [*ordered, "-m1", word, "."], files=files)
    yield _case(7, "max-count-zero", ["-m0", word], stream, code=1)

    # 8. Ordered output, partial failures, structured records and exit codes.
    for label, flags in [
        ("ascending", ordered), ("descending", ["--sortr", "path"]),
        ("headings", [*ordered, "--heading", "-n"]), ("no-name", [*ordered, "-I"]),
        ("separator", [*ordered, "--path-separator", ":"]),
        ("null", [*ordered, "-0H"]), ("vim", [*ordered, "--vimgrep"]),
        ("json-files", [*ordered, "--json"]),
    ]:
        yield _case(8, "format-" + label, [*flags, word, "."], files=files)
    yield _case(8, "json-stdin", ["--json", "-C1", word], stream)
    yield _case(8, "json-unicode", ["--json", word], unistr)
    yield _case(8, "json-bytes", ["--json", "-a", word], b"\xff" + line.encode())
    yield _case(8, "json-empty", ["--json", word], other, code=1)
    yield _case(8, "trim", ["--trim", "-n", word], " \t " + line)
    yield _case(8, "missing-file", [word, missing], code=2)
    yield _case(8, "partial", ["-j1", word, names[0], missing], files=files, code=2)
    yield _case(8, "partial-suppressed", ["-j1", "--no-messages", word, missing, names[2]],
                files=files, code=2)
    yield _case(8, "quiet", ["-q", word], stream)
    yield _case(8, "quiet-no-match", ["-q", word], other, code=1)


def _clock(value):
    # Retain the complete duration schema. A malformed or absent field is a
    # mismatch even though the clock readings cannot be compared across runs.
    if (set(value) != {"secs", "nanos", "human"}
            or type(value["secs"]) is not int or value["secs"] < 0
            or type(value["nanos"]) is not int or not 0 <= value["nanos"] < 10**9
            or not re.fullmatch(r"[0-9]+\.[0-9]{6}s", value["human"])):
        raise ValueError("Invalid ripgrep duration")
    return {"secs": 0, "nanos": 0, "human": "0.000000s"}


def _records(raw):
    if not raw.endswith(b"\n"):
        raise ValueError("Unterminated JSON Lines")
    for line in raw[:-1].split(b"\n"):
        record = json.loads(line.decode(), object_pairs_hook=unique)
        if record["type"] in {"end", "summary"}:
            stats = record["data"]["stats"]
            stats["elapsed"] = _clock(stats["elapsed"])
            if record["type"] == "summary":
                record["data"]["elapsed_total"] = _clock(record["data"]["elapsed_total"])
        yield record


def normalize(case: Case, result: Result) -> Result:
    if "--json" not in case.args:
        return result
    # The comparison engine records invalid JSON as a case mismatch.
    stdout = b"".join(canonical(row) + b"\n" for row in _records(result.stdout))
    return Result(result.code, stdout, result.stderr)


def validate(case: Case, result: Result):
    """Guard against a failing reference or an ineffective negative case."""
    if result.code not in case.codes:
        raise ValueError(f"{case.name} unexpected exit {result.code}")
    diagnostic = result.code == 2 and case.name != "partial-suppressed"
    if bool(result.stderr) != diagnostic:
        raise ValueError(f"{case.name} incorrect diagnostic presence")
    if "--json" in case.args:
        records = list(_records(result.stdout))
        if records[-1]["type"] != "summary":
            raise ValueError("Missing JSON summary")
        count = sum(len(row["data"]["submatches"]) for row in records if row["type"] == "match")
        if count != records[-1]["data"]["stats"]["matches"] or bool(count) != (result.code == 0):
            raise ValueError("Inconsistent JSON match count")
    elif case.name == "unicode-offset":
        needle = case.args[-1].encode()
        expected = b"".join(b"%d:%d:%s\n" % (case.stdin[:match.start()].count(b"\n") + 1,
                                             match.start(), needle)
                            for match in re.finditer(needle, case.stdin))
        if result.stdout != expected:
            raise ValueError("Bad byte offset")
    elif case.name == "replace-swap":
        if result.stdout != re.sub(case.args[-1].encode(), rb"\2/\1", case.stdin):
            raise ValueError("Bad capture substitution")
    elif case.name in {"partial", "partial-suppressed"}:
        if not result.stdout or case.args[-3].encode() not in result.stdout:
            raise ValueError("Lost matches on a partial I/O failure")
    elif case.name == "ignore-nested":
        paths = [line.split(b":", 1)[0] for line in result.stdout.splitlines()]
        expected = [b"./root.txt", b"./source.go", b"./sub/code.py", b"./sub/keep.txt",
                    b"./sub/nested/ok.txt", b"./test.TXT"]
        if paths != expected:
            raise ValueError("Nested ignore exception mismatch")
    elif case.name in {"quiet", "quiet-no-match", "negative-result", "binary-recursive"}:
        if result.stdout:
            raise ValueError("Unexpected output")
