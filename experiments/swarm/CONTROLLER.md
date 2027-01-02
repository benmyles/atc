# Running the local port study

[BENCHMARK.md](../../BENCHMARK.md) defines the workloads and quality gates.
The [evaluator guide](judge/README.md) covers image provisioning, rehearsal,
the private corpus and blind review. Use Python 3.12+, a recent Git,
Bubblewrap with unprivileged namespaces and the installed Codex CLI. We
tested Codex 0.180.0 on Linux. Keep the lab and binary outside working
checkouts. Use the same operating-system account throughout this assignment.

**Ten live team launches total.** Check the ledger before doing any work.
Only `run` can issue a team. It accepts exactly one global ordinal. Time
and tokens are measured until submission. There is no automatic next team,
deadline, aggregate token ceiling or fixed number of repair rounds.

## Prepare without spending a launch

From the repository root, prepare a private lab, freeze the binary and
collect the public sources. For a continuation use the existing lab and
its pinned binaries.

```sh
umask 077
export TMPDIR=/var/tmp
B=experiments/swarm
python3 -B "$B/study.py" budget
LAB=$(mktemp -d "$TMPDIR/atc-study.XXXXXXXX")
ATC_BINARY="$LAB/atc"
go build -trimpath -buildvcs=false -o "$ATC_BINARY" ./cmd/atc
python3 -B "$B/fixtures.py" fetch --cache "$LAB/cache"
```

Provision a separate set of rehearsal images at `REHEARSAL_IMAGES` as
described in the evaluator guide. These tests use local data and temporary
ledgers. The client tests serve synthetic Responses events over loopback
inside disconnected namespaces with no sign-in or inference requests.
The [combined rehearsal](test_ripgrep_rehearsal.py) covers the first claim
on `port/go.mod`, four simultaneous workers, their checkpoints, a resumed
lead, native checks, packaging and a separate status audit. It compiles a
small Go program solely to exercise the controller.

```sh
STUDY_TEST_IMAGES="$REHEARSAL_IMAGES" ATC_JUDGE_DIR="$REHEARSAL_IMAGES" \
  STUDY_CACHE="$LAB/cache" STUDY_ATC="$ATC_BINARY" make offline
```

## New paired study

For an untouched allowance, the default schedule has four pairs and the
preselected reversed ripgrep repeat. Export `ATC_JUDGE_DIR` as the absolute
path to the separately provisioned private judge. Install the blind review
queue. Only the judge generates hidden case seeds. Seal once on a new
evaluator. For existing blocks, check its preflight and reuse the seal.

```sh
python3 -B "$B/study.py" plan "$LAB/study" --runs 10 --seed 71
"$B/judge/grade.py" --freeze "$LAB/study/plan.json"
"$B/judge/grade.py" --preflight
python3 -B "$B/study.py" preflight "$LAB/study" \
  --cache "$LAB/cache" --atc "$ATC_BINARY"
```

Preflight verifies archives, prompts, tool hashes, target images, judge
seal and public seed coverage. It probes the CLI model catalog, required
flags, sign-in status and both command policies. The private `freeze.json`
binds tool versions, resources, source trees, ATC build, policies and
data digests. Changed inputs stop admission.

Only for an authorized real evaluation, this command spends the first
launch of a fresh study. Inspect the result and resolve any failure before
issuing a different ordinal. Replaying this command never starts ordinal 2.

```sh
python3 -B "$B/study.py" run "$LAB/study" --ordinal 1 \
  --cache "$LAB/cache" --atc "$ATC_BINARY"
```

Check `judge/grade.py --pending` during evaluation. Give each independent
reviewer only the anonymous packet. Use `--respond` as documented in the
evaluator guide. Preserve failed grades and incomplete attempts. Never
provide a team with held-out observations or another team's implementation.

## Separate diagnostic after a failure

The operator stopped the original studies after five launches. Their v2
plans are read-only. The original two-hour team deadline and five-million-token
ceiling apply only to interpreting historical evidence. Those plans cannot
be resumed by the v3 controller.

For the requested diagnostic, retain the initial ripgrep public fixture
seed, verify the input tree and compare the evaluator seal with the first
launch. The new freeze includes a digest of the earlier ledger charges.
Use the repaired ATC build. The commands below prepare only one case.

```sh
python3 -B "$B/study.py" plan "$LAB/focus" --case ripgrep --arm atc --seed 71
python3 -B "$B/study.py" preflight "$LAB/focus" \
  --cache "$LAB/cache" --atc "$ATC_BINARY"
```

Only for the authorized sixth launch, use

```sh
python3 -B "$B/study.py" run "$LAB/focus" --ordinal 6 \
  --cache "$LAB/cache" --atc "$ATC_BINARY"
```

The diagnostic reports the application grade as `accepted`. Its score
requires both acceptance and a clear coordination audit for
`diagnostic_passed`. Preserve the original failure. No speedup verdict
or pooled score is possible across protocols.

## What each team receives

Each team gets fresh role homes, Git database, working tree and writable
copies of the same offline caches. The base is the judge's read-only target
image. An external Git directory at `/work/history` lets the control commit
within its write roots. The initial commit includes identical `TASK.md`,
`.gitignore` and `atc.toml` files. The upstream `reference/` tree is mounted
read-only outside both Git bases, preserving its upstream symlinks. Only
`port/` may contain the deliverable. Private verification and independent
evaluation have no reference implementation.

The team has the same pinned shell utilities in either arm, including
`grep` and `awk`. The original `rg` and `jq` are absent. The controller
prepares empty read-only protected mounts for `.git`, `.agents`, `.aws`
and `.codex` under the writable roots before starting concurrent clients.
It verifies mount identities and emptiness before omitting only these
synthetic directories from the submission. Each process has private
`/tmp`. For commitlint, both arms receive `MIX_OS_CONCURRENCY_LOCK=0` and
a role-specific `MIX_BUILD_ROOT` through `ERL_FLAGS`. This keeps Mix from
requiring TCP locks inside the disconnected command sandbox. The lead and
its status audit share the same relative build path.

Only treatment gets `/managed/atc` and `ATC_STATE_DIR=/state`. The lead
initializes ATC and can assign all collaborators to one task with disjoint
claims. The generated profiles provide live quick checks and the native
acceptance commands. The two-hour path leases are renewable with
`atc --as LABEL renew`. Expiry preserves a draft and never stops inference.
Workers checkpoint their edits. The lead checks tasks and final integration.
An offline status audit with no sign-in uses the same effective tool lookup
path to verify current receipts and record remaining drafts or claims.

## Isolation and measurement

The installed CLI runs in an outer Bubblewrap mount and process namespace.
Only the client has its existing sign-in mounted read-only. The controller
does not load or copy credentials. The operator's home, other role sessions,
evaluator and development checkouts stay outside the mount. The CLI reaches
its model over the host network. The command permission profile disables
network access, denies the session directory and limits writes to the port,
working caches, temporary directories, team home and any treatment state.
These controls assume a trusted CLI and host.

A `gpt-6.2-sol` lead at `xhigh` plans the port. Four simultaneous workers
at `high` implement their assignments. The same lead resumes to integrate.
Placing `REWORK` on its own first line followed by assignments resumes the
same four workers and then the same lead again. Both arms disable prior
memories, extra subagents and web search. Only initial invocations receive
creation-only flags. The role configuration applies throughout.

The controller streams events to private files and reconciles independent
rollout usage with the CLI. It checks thread identities, settings, context,
model, effort, service tier, permissions and response IDs. Codex 0.180.0
can report cumulative usage on resume. Each response counts once, including
cached input and reasoning subtotals. The local subscription provides no
per-request dollar price. Missing or inconsistent telemetry prevents a
valid comparison. A worker failure stops the attempt.

The clock includes team setup, tools, coordination, checks, repairs and
submission. Record fixture construction, judging and review separately.
The evaluator's published limits on individual test and build commands
apply after the team finishes.

## Accounting and recovery

The ledger is `~/.local/share/atc/benchmarks/atc-ports-v1.sqlite` under the
operating-system account's home. A different directory, `HOME` or
`ATC_STATE_DIR` cannot grant new launches. A lock excludes concurrent
controllers. Each durable debit precedes inference. An ambiguous charge
remains spent. Account separately for any previously authorized launches
that took place outside this ledger.

```sh
python3 -B "$B/study.py" budget
python3 -B "$B/study.py" audit "$LAB/study"
python3 -B "$B/study.py" score "$LAB/study"
```

After an interruption, check `budget`. For a charge with no result, invoke
`run` on the same frozen plan and ordinal. The controller checks the prefix,
preserves a torn tail separately, then reconciles a completed row or records
an invalid attempt. Recovery returns without launching another team.

The study retains `plan.json`, `freeze.json`, `started.json`, `results.jsonl`
and per-attempt artifacts. Keep raw `telemetry/` private. It can contain
prompts and source. Use `usage.json`, `receipt.json`, `result.json` and
aggregate reports for accounting. Report every failure. Use measured time
and tokens per success. Undefined ratios stay undefined. Missing treatment
evidence or a suspected direct Git action requires review and prevents a win.
Command counts are lower bounds because scripts can hide individual calls.
Paired scoring returns 0 for a descriptive win, 1 for a missed target and
2 for incomplete or inconsistent evidence.

The read-only observations report includes `stages` for complete teams.
For each parallel worker round the duration spans the first start to the
last finish. Usage sums the four independent streams. Resumed lead and
worker stages use each response once. Controller gaps remain part of
total team time. A timeout or interrupted team has no stage estimate.
Use `--csv` for one row per attempt. The file includes measured team
time, fixture and setup intervals, separate grading and review times,
aggregate usage, stage costs and the application outcome. Blank fields
mean unavailable or inapplicable. An interrupted, invalid attempt has no
score. The CSV still shows its measured time and partial usage. See the
[completed run table](../../docs/study.csv) for this assignment.

## Reading the original two builds

The [continuation command](continuation.py) preserves the seed-71 suffix
when a build changes at the first pair boundary. Creating an eight-run
plan there would repeat the first pair and omit the preselected repeat.
New compatible v3 continuations require a specific `--ordinal` for each
launch. Keep the earlier controller stopped. For the historical plans,
use the following read-only commands.

```sh
python3 -B "$B/continuation.py" audit "$LAB/continuation" --original "$LAB/study"
python3 -B "$B/continuation.py" score "$LAB/continuation" --original "$LAB/study"
python3 -B "$B/observations.py" "$LAB/continuation" --original "$LAB/study"
```

Append `--diagnostic "$LAB/focus"` to the last command after the separate
diagnostic. Include `--diagnostic "$LAB/focus-7"` after its matching Git
control, then any later diagnostic directories in ledger order. The
report compares consecutive opposite arms only when application, fixture
seed, files, team, input, host and judge commitments match. These are
descriptive, separate observations. The report validates ledger order and retained artifacts,
keeps each build and protocol distinct and includes cached token subtotals.
A partial journal or a failed team can never produce a study win.

## Learning from command mistakes

After an ATC attempt closes, classify its visible command diagnostics
without printing shell commands, prompts or file contents.

```sh
python3 -B "$B/agent_feedback.py" "$LAB/study/ripgrep-1-atc"
```

The local report reads the explicit job's CLI events after checking
the receipt digest. It counts each signal at most once per command
event. A shell pipeline may contain more than one operation. Scripts
can hide calls and quoted examples can trigger a signal. A help lookup
or failed quick build alone cannot establish a usability problem.
Reproduce each suspected misunderstanding with synthetic data. Improve
the command or explanation, then test both the correction and the cases
that should still be refused. Keep live builds and grades immutable.

### Individual usability sessions

For a separately authorized, unscored exercise, keep each fresh session's
closed `Meter.finish()` result in `receipt.json` beside its original
`telemetry/` directory. Keep directories private (0700) and files private
(0600). Compare the baseline first, then the candidate in the same order.

```sh
python3 -B "$B/agent_feedback.py" --individual "$LAB/before1" "$LAB/after1"
```

This reads existing files only. It checks the telemetry digest, role,
model, effort, CLI thread and usage against the one-turn receipt. Duplicate
threads are refused. Output follows argument order and contains counts
only. Verify the saved files, remaining claims, actual note recipients and
applicable checks separately. A nonzero quick command can be intentional.
A note with no inbox can be intentional too. Keep individual exercises
separate from the ten team attempts and their score. See the
[first set of observations](../../docs/agent-usability.md) and the
[operational exercises](../../docs/operations-usability.md).

Individual signals also distinguish restore previews and applications,
mount refusals, historical checks, resource releases and continued inbox
pages. A refusal can be the expected result. Check the unchanged
generation and the actual command outcome separately. In particular, a
successful historical check can coexist with a failed workspace final.

### Public linter rehearsals

After submission, use `public_linters.py` with separate public rehearsal
images and a source-only copy of a linter port. The default examples and
the extra Credo `--suite edges` set have independent input digests.
`--suite rehearsal` uses only the public regression seed. None of these
commands reads the private corpus or changes the accepted result. The
[study report](../../docs/study.md) lists exact invocations and the
differences between submissions and unscored repairs.
