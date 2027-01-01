# Independent port evaluator

[grade.py](grade.py) is the executable used by [the paired controller](../study.py).
The evaluator builds submitted source offline in an empty workspace. Only the
target toolchain, an approved package cache, this submission and one isolated
case at a time reach its processes. Precomputed answers, reference code, other
teams, reviewer decisions and controller data stay outside. An independent
reviewer examines each potentially passing submission without receiving
the arm, timing, team sessions or schedule. No model calls occur in this tool.

The [study protocol](../../../BENCHMARK.md) defines the acceptance threshold
and the ten-team cumulative budget. An offline rehearsal exercises the judge.
It provides no estimate of coding speed, cost or the success rate of a port.

## Provision the private host

Use a dedicated Linux host with local private storage, Git, Python 3.12 or
later, Bubblewrap with user namespaces, a C linker and the four language
toolchains. The included image builder uses Fedora x86-64 library locations.
The tested setup used Python 3.15.3, Bubblewrap 0.13.1, Go 1.27.5,
Rust 1.103 nightly, Node 24.24.0, npm 11.21.3, Erlang/OTP 29.2 and
Elixir 1.20.5. Put the actual `bin` directories for Node, Erlang and Elixir
on `PATH` before any version-manager shims. Use clean, reviewed toolchain
installations. The image builder calls `ldd` on trusted binaries only.

Run these commands from the ATC checkout. Only fixture downloads and package
prefetch need registry access. Existing verified archives can be reused.
Keep both build trees and the evaluator directory outside any team mount.

```sh
cd experiments/swarm
LAB=$(mktemp -d)
export ATC_JUDGE_DIR="$LAB/evaluator"
python3 -B fixtures.py fetch --cache "$LAB/cache"
python3 -B -m judge.jqrg_provision --cache "$LAB/cache" --out "$LAB/cli"
python3 -B -m judge.linters_provision --cache "$LAB/cache" --out "$LAB/linters"
python3 -B -m judge.provision --cache "$LAB/cache" --jqrg "$LAB/cli" \
  --linters "$LAB/linters" --out "$ATC_JUDGE_DIR"
```

The final command creates an owner-only directory. It records source pins,
locks, tools and commands in each application's `build.json`. Every application
has separate `reference/` and `target/` roots. The controller can mount only
the relevant target tree and its reviewed development tools. Keep the same
actual images for both arms and grading. New cache metadata or tool versions
can change image hashes across builds.

| Port | Offline packages | Native graph check |
|---|---|---|
| gojq in Rust | serde, serde_json, regex and their pinned dependencies | Cargo metadata with a frozen lock |
| ripgrep in Go | Standard library | Read-only module graph, module verification and test imports |
| Credo in TypeScript | TypeScript 5.8.3, Node declarations and undici-types | npm lock integrity and installed graph |
| commitlint in Elixir | Standard library | Mix dependency tree and direct public API probes |

The package versions and checksums are derived from the pinned release
lockfiles. `policy.json` contains the actual approved graph, toolchain
versions and target environment. `judge/grade.py --contract gojq` prints
the public package policy for one application. The controller appends it
to both teams' tasks. The [gojq and ripgrep notes](jqrg.md) and
[linter notes](linters.md) describe contract details, normalizations,
reference builds and more specific negative controls.

## Rehearse without launching a team

```sh
python3 -B -m unittest -v judge.test_grade judge.test_jqrg judge.test_linters
python3 -B -m judge.smoke
judge/grade.py --rehearse ripgrep
ATC_JUDGE_REHEARSAL_OUT="$LAB/rehearsal.json" \
  python3 -B -m unittest -v judge.test_seal
python3 -B -m judge.test_linters --probe-api "$ATC_JUDGE_DIR"
```

The first test command includes a real Go compiler, synthetic correct and
faulty projects, a simulated review, empty-test and dependency failures,
symlink and hardlink rejection, process limits and evidence integrity.
`judge.smoke` uses small programs to exercise the actual native build,
offline dependency resolution, tests and entrypoint for each target.
`--rehearse` runs a pristine reference twice and a consistently failing
program on a public regression seed.

The optional seal test repeats the four applications with a second ripgrep
corpus. It uses public regression seeds and a disposable readiness fixture
that cannot approve submissions. It checks the actual preflight and grading
commands, a rejected submission and a tampered corpus. Its JSON report
includes per-application observations, native smoke times, source pins and
image hashes. The test never touches the real frozen corpus or reviewer.
Use a new report filename for each run.

## Arrange the blind review

Before sealing a real study, arrange independent reviews by a person or
fresh review agent who has no role in the teams or implementation. Withhold
the trial order, progress and arm. A reviewer who knows the schedule could
infer the assignment. Use fresh contexts without inherited study history.
Install the local file queue on the private judge host.

```sh
install -m 700 judge/blind.py "$ATC_JUDGE_DIR/reviewer"
mkdir -m 700 "$ATC_JUDGE_DIR/reviews"
judge/grade.py --pending
```

Monitor `judge/grade.py --pending` during the study. It returns an array
of active requests with an `id` and absolute `packet` path. Give only the
packet to the reviewer. Each review exposes a
randomly named directory containing `request.json`, source under `port/`
and native build and dependency logs under `logs/`. Treat all these files as
untrusted data. Read them without executing submitted code. Record the
requested decision in a separate private JSON file. Verify the submission follows the
contract and license requirements and contains no test suppression,
precomputed tables, wrapper or substitute implementation. Inspect module
relationships, the actual native test evidence and the commitlint public API
linkage where relevant. Exclude generated code,
trivial stubs and fixtures from implementation counts.

For a rejection supply `source_sha256` exactly as recorded in `request.json`,
`approved` set to false and a substantive `rationale`. For an approval the
following fields are required in the same JSON object.

| Field | Required evidence |
|---|---|
| `source_sha256` | Exact hash from the request |
| `approved`, `standalone`, `scope_preserved` | True after independent checks |
| `imports_audited`, `tests_executed`, `cross_module_review` | True after inspecting resolved imports, test code and logs |
| `rationale` | Written evidence for the decision, including relevant source and test locations |
| `subsystems` | Map six or more actual subsystem names to lists of substantive relative implementation paths from `implementation_candidates`. Use a distinct first file in each list and at least eight different files in total. |
| `scenarios` | Map three or more distinct test scenario names to objects with a `test_file` path relative to `port/`, a 1-based `line` number, a `marker` of at least three characters present on that line and a `subsystems` list naming at least two reviewed subsystems. Cite distinct test names or source fragments. |

Use the decision instructions in `request.json`. Deliver the independent
decision with the following command, substituting its request ID and file.

```sh
judge/grade.py --respond "$REQUEST_ID" "$DECISION_JSON"
```

The queue checks that the request is active, the reviewed source is unchanged
and cited paths and markers exist. It publishes exactly one response for
that request. Invalid responses leave a request pending. Preflight verifies
queue availability. The operator must ensure an independent reviewer is
actually available. A missing or inconsistent decision is a judge fault.
Review time includes waiting for the decision, up to one hour per submission
within the controller's grading limit. A reviewer must report any loss of
blinding. Neither the queue nor the evaluator creates approvals, starts an
agent or contacts an external review service.

## Seal a real study

Use the budget ledger, the approved host and the exact plan from
[the study protocol](../../../BENCHMARK.md). The following commands
prepare evidence and perform readiness checks. None launches a team.
The example assumes a new, unspent allowance.

```sh
python3 -B study.py budget
python3 -B study.py plan "$LAB/study" --runs 10 --seed 71
judge/grade.py --freeze "$LAB/study/plan.json"
judge/grade.py --preflight
python3 -B study.py preflight "$LAB/study" --cache "$LAB/cache" --atc "$ATC_BINARY"
```

`--freeze` generates a fresh private series for each matched pair, independently
of the public schedule seed. It verifies the pinned reference, exact replay,
all eight groups, unique inputs, targeted assertions and negative controls.
The private `frozen/` directory holds case files and expected observations.
The public preflight response contains the overall commitment, public seed
coverage and target image hashes. An interrupted seal is incomplete. Preserve
it for diagnosis and provision a fresh evaluator before any launch. A tool,
policy, case or code change after sealing invalidates the study.

## Evidence and failure boundaries

The controller invokes `judge/grade.py CASE PUBLIC_SEED SUBMISSION_DIR GRADE_JSON`
with an absolute private `ATC_JUDGE_DIR` and the expected
`ATC_JUDGE_FREEZE_SHA256`. The subject directory contains the submitted
`port/` contents only. Exit 0 means acceptance, 1 means rejection with a
measured grade and 2 means the judge could not reach a valid decision.
Infrastructure errors must remain visible in the study.

The grader rejects linked files, prior build products and unapproved
dependencies. It uses explicit argument arrays, read-only source mounts,
fresh writable caches and process, network and filesystem namespaces.
Application invocations get the built project read-only and a fresh case
with no expected answer. Each case must match stdout, stderr and exit
status after only the documented normalizations. Full acceptance requires
all eight groups, zero mismatches on at least 100 cases, the native build
and tests, a standalone submission and the blind structural review.

`evidence/<id>/` retains the inspected source, build logs, review decision,
case-level input and output digests, timing and verdict for every reached
stage. `evidence_sha256` in the grade covers that directory. Keep it private,
including after rejection. Bubblewrap and output/time limits complement
host isolation. The dedicated operator must also enforce resource quotas,
ensure images contain only approved tools and maintain independent review.
Automated file and graph checks alone cannot establish code provenance or
the adequacy of the implementation.
