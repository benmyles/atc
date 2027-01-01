# Credo and commitlint evaluation

Use a private Linux evaluator with Python 3.12+, Git, Bubblewrap, user
namespaces and `ldd`. Put the actual Node, Erlang and Elixir installations on
`PATH` ahead of version-manager shims. The offline rehearsal used Node 24.24.0,
Erlang/OTP 29.2 and Elixir 1.20.5. The executable and library layout in the
example matches Fedora x86-64. Keep the images, caches, grader code, review
records and frozen inputs outside every team environment.

## Prepare references

Run the following from the checkout. Reuse the validated archive cache when
available. Only provisioning accesses public registries. A fresh install of
both toolchains' dependencies needs several GiB of temporary disk space.

```sh
cd experiments/swarm
LAB=$(mktemp -d)
python3 -B fixtures.py fetch --cache "$LAB/cache"
python3 -B -m judge.linters_provision --cache "$LAB/cache" --out "$LAB/linters"
```

The provisioner extracts the checksum-pinned releases in [apps.json](../apps.json)
into fresh private directories and checks every original regular file after
building. It records commands, revisions, versions and digests in
`linters.json`. A failed or interrupted preparation requires a new output
directory.

* Credo uses Mix's signed installation of Hex 2.8.0, a locked production
  fetch and an offline `mix escript.build`. Its reference uses the upstream
  executable directly.
* commitlint uses checksum-pinned Yarn 1.22.22, the upstream frozen lockfile
  and disabled installation scripts. TypeScript compilation and production
  dependency selection run offline. The release's linting API, parsing,
  ignore rules, Git message reader, formatter and conventional preset run
  unchanged. [The reference adapter](linters_reference.mjs) supplies the
  public machine-readable interface, declarative configuration loading,
  cycle detection, custom diagnostics and exit policy. This avoids executing
  JavaScript configuration and gives reproducible errors for invalid inputs.

The controlled study consumes the resulting directory via
`python3 -B -m judge.provision --linters "$LAB/linters"` together with the
other arguments in the main evaluator instructions. Preserve upstream
notices. These builds are for private evaluation.

## Rehearse without team launches

The following commands build just the reference images and exercise the
differential comparison. The full evaluator's image root can also be passed
to `--rehearse` directly.

```sh
OTP="$LAB/linters/credo/otp"
python3 -B -m judge.image "$LAB/ref-credo" \
  --copy "$LAB/linters/credo" /app \
  --libs "$OTP"/erts-*/bin/beam.smp \
  --libs "$OTP"/lib/crypto-*/priv/lib/crypto.so
python3 -B -m judge.image "$LAB/ref-commitlint" \
  --copy "$LAB/linters/commitlint" /app \
  --libs "$LAB/linters/commitlint/node"
python3 -B -m unittest -v judge.test_linters
python3 -B -m judge.test_linters --rehearse "$LAB"
```

The rehearsal uses a public regression seed. Each case invokes `/app/run`
in a fresh offline namespace with its own files and, where applicable,
its own local Git history. It repeats every reference result and compares
against a failing program. Two additional faulty variants corrupt only
Credo source columns or commitlint severity levels, while preserving the
other output and process status. The commitlint rehearsal also compares
the adapter's text output with the pristine CLI on their common inputs.

Once the full evaluator images are assembled, run
`python3 -B -m judge.test_linters --probe-api "$ATC_JUDGE_DIR"` to check the
public Elixir module directly. A small smoke project and three altered
versions all compile and pass their own native tests. The API probe should
reject the missing function, incorrect severity and always-valid result.

## Match criteria

Both teams receive the [public conventions](linters_contract.py) in their
generated task. The study derives private test inputs independently of the
public assignment schedule. Each pair uses the same frozen observations.
Compare exit code, stdout and stderr. Only JSON whitespace between tokens,
object key order and equivalent string escapes are incidental. Array order,
all locations, counts and diagnostics remain significant. Text output and
stderr are byte-exact. Both sides see the same `/case` directory layout.

* [Credo](credo.py) produces 143 distinct invocations. It covers all twenty
  named checks, file and stdin selection, invalid syntax, project and child
  configurations, scoped variables, Unicode locations, inline suppression,
  priority, exit bitmaps, JSON and two text formats. Generated projects vary
  file counts, indentation and the placement of suppressed calls. Independent
  assertions check source positions and which issue categories fired. In
  this release a directory argument is a project root. The suggest command's
  positional-file handling can replace `--files-included` even with an empty
  positional list. The fixtures preserve these observed behaviors.
* [commitlint](commitlint.py) produces 231 distinct invocations. Each of the
  36 synchronous rules gets an isolated accepted and rejected message.
  Additional probes cover JSON inheritance and cycles, comments, ignored
  messages, conventional breaking headers, UTF-16 length boundaries,
  file input, the public lint interface, warning escalation and exact
  diagnostics. Generated message batches and history windows vary rule
  inversion, type membership, severity and expected commit order.

An offline rehearsal measures reference stability and the evaluator's
ability to reject those faults. It gives no evidence of team performance,
port architecture or a successful independent port.
