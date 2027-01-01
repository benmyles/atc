# gojq and ripgrep evaluator

Run these steps on the private Linux evaluator host. Use Python 3.12 or later,
Bubblewrap with user namespaces, a C linker, Go, Rust and Cargo. The first
step downloads the pinned public archives. Skip it if the cache is ready.
Keep evaluator source, reference binaries, images and seeds outside every
team environment. Teams receive their own pristine copy of the public source.

```sh
cd experiments/swarm
LAB=$(mktemp -d)
python3 -B fixtures.py fetch --cache "$LAB/cache"
python3 -B -m judge.jqrg_provision --cache "$LAB/cache" --out "$LAB/bin"
python3 -B -m judge.image "$LAB/ref-gojq" \
  --copy "$LAB/bin/gojq" /app/gojq --libs "$LAB/bin/gojq"
python3 -B -m judge.image "$LAB/ref-ripgrep" \
  --copy "$LAB/bin/ripgrep" /app/rg --libs "$LAB/bin/ripgrep"
python3 -B -m unittest -v judge.test_jqrg
python3 -B -m judge.test_jqrg --rehearse "$LAB"
```

Provisioning verifies the archive checksums from [apps.json](../apps.json),
extracts pristine source trees and mounts them read-only. Only dependency
prefetch has network access. Each build starts with a fresh private cache
and runs offline in a separate namespace. The Go compiler uses a read-only
module graph. Cargo uses the frozen lockfile. The completed `jqrg.json` in
the output directory records source, lock, executable and notice digests,
commands and tool versions. Keep the upstream notices in `notices/` with
the binaries. If interrupted, provision again in a fresh directory.

The reference entry points in the judge configuration are `["/app/gojq"]`
and `["/app/rg"]`. The target images must exclude these reference binaries,
the upstream sources and all grader data. Use the main judge's separate
freeze and review workflow for a study.

## What counts as a match

The reference run and candidate run each start in a fresh directory with
the same arguments, stdin, files and relative links. All cases compare the
exit code and both output streams. Error locations, byte offsets, ordering,
trailing newlines, NULs and invalid UTF-8 matter.

* gojq has 135 invocations across the eight contract groups. Output is
  compared byte for byte. gojq v0.12.17 sorts object keys by
  default. The evaluator also checks selected results independently,
  including module imports, nested updates, reductions and processing
  subsequent inputs after a runtime error.
* ripgrep has 139 invocations across the eight groups. Plain output is
  compared byte for byte. For `--json`, JSON object key order, whitespace,
  equivalent string escaping and elapsed clock readings are incidental.
  The evaluator requires well-formed duration fields and a newline per
  record. It preserves record order, array order, all match data, paths,
  byte counts and other statistics. Additional assertions check nested
  ignore exceptions, Unicode byte offsets, captures and partial failures.

The rehearsal uses a public test seed. It runs each reference twice in
fresh isolated processes, checks a failing executable and tries two
partially correct variants. One suppresses gojq diagnostics and the other
disables ripgrep ignore handling. An acceptable rehearsal reproduces every
reference observation and detects both targeted faults. This exercises
the differential comparisons only. It launches no agents and gives no
evidence about study performance or the structure of a submitted port.
