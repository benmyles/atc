# Local performance validation

[The profiler](../experiments/perf/bench.py) compares direct project commands
and the same commands through ATC in disposable Linux checkouts. It runs no
model sessions and consumes zero of the ten team runs. The small order and
warehouse applications exercise real compilers, package managers and tests.
They cannot establish productivity on the four full application ports.

## Reproduce

Use Python 3.12+, Git, Go 1.25+, Cargo, Jato 0.23+, Elixir with Erlang/OTP,
Node and npm on PATH. Choose a scratch volume with file cloning for Jato.
The profiler refuses a fallback to plain Cargo even after a successful test.
The TypeScript archive is the only fixture download. The fetch command checks
the SHA-512 integrity field in the fixture lock file. An existing verified
archive also works. Timed commands use offline package resolution.

```sh
LAB=$(mktemp -d /var/tmp/atc-profile.XXXXXXXX)
go build -trimpath -buildvcs=false -o "$LAB/atc" ./cmd/atc
python3 -B experiments/perf/test_perf.py -v
python3 -B experiments/perf/bench.py fetch "$LAB/cache"
python3 -B experiments/perf/bench.py run --atc "$LAB/atc" --cache "$LAB/cache" \
    --out "$LAB/profile" --samples 20 --iterations 5 --files 4096 --order interleaved
python3 -B experiments/perf/audit.py "$LAB/profile" --atc "$LAB/atc"
```

The last command independently recomputes timing distributions from
the complete interleaved journal. It checks the installed binary digest,
matching edits, expected failures, verification identities, reuse,
paired command order and checkpoint costs. The audit requires all four
projects and the large Go exercise.

To isolate the cost of waiting for a result, supply two local builds
that understand the current receipt format.

```sh
python3 -B experiments/perf/receipt_wait.py --before "$LAB/before" \
    --after "$LAB/atc" --out "$LAB/receipt-wait" --pairs 40
```

This command uses separate disposable checkouts of the same one-file
tree. The trusted recipe runs `true` at a pin. It primes each slot once,
then alternates the order of each pair and checks that every receipt
represents a new execution. The report includes median and p95 wall
time, CPU and receipt return time. A positive paired saving means the
second binary was faster. All observations remain in `samples.jsonl`.

The queue reader exercise compares two local schema 3 binaries at the
same history size. Use one short and one long history. For these
measurements the earlier executable was 0.2.1 and the later one 0.2.2.

```sh
for rows in 50 25000
do
    python3 -B experiments/perf/history_views.py --before "$LAB/before" \
        --after "$LAB/atc" --rows "$rows" --pairs 30 --out "$LAB/views-$rows"
done
```

The newer binary initializes a disposable checkout. Two real local
checks supply the task and workspace examples. The script expands only
the temporary SQLite tables to model a long history. No additional test
commands run for those rows. The script removes the entire fixture on
exit and retains just the executable digests, timings and resource data.
It warms both binaries, alternates their order and compares every
shared field in their replies, including the exact twelve jobs shown.
It checks the new branch, active-job and pagination fields separately.
This measures reading a queue. It says nothing about the time needed
to execute or store thousands of real jobs.

Use a new output directory outside any checkout. `--projects go rust` selects
individual toolchains. `--skip-stress` skips the large Go exercise.
`--native-only` runs just the direct commands and needs no ATC binary.
Failed runs retain their scratch directory and the completed samples. The
profiler removes its own scratch tree after a successful run. It never cleans
an existing project or output directory.

## What the profiler measures

| Project | Live command | Pinned command | Evidence |
|---|---|---|---|
| [Go](../experiments/perf/projects/go/atc.toml) | `go build ./...` | `go test -count=1 ./...` | Batch transfer atomicity and integer overflow |
| [Rust](../experiments/perf/projects/rust/atc.toml) | `jato dev test --workspace --offline --locked` | `jato cargo test --workspace --offline --locked -- --nocapture` | Two workspace members, an integration test and a fresh execution marker |
| [Elixir](../experiments/perf/projects/elixir/atc.toml) | `mix compile --warnings-as-errors` | `mix test` | ExUnit and Node asset tests, two locked npm dependency versions |
| [TypeScript](../experiments/perf/projects/typescript/atc.toml) | `npm run check` | `npm test` | Strict type checking, incremental compilation and Node tests |

Each pair starts from the same committed tree and applies the same single
source change. The ATC exercise includes a claim, reviewed checkpoint,
ordinary workspace checks, a task check and a final workspace check.
The profiler checks that the live Git index, HEAD and refs remain byte
identical. It copies both the ATC
and Jato executables into private scratch storage and records their hashes.
Live and verification commands have separate homes and build caches. Cold
means first use in an empty project environment. System page caches stay
warm. Warm samples repeat the same inputs. Interleaved measurements run the
two matching commands consecutively and reverse their order each repetition.
For cold verification, the direct command goes first on Go and Elixir, ATC
on Rust and TypeScript. Use `--order sequential` to run all direct samples
first for each project. Both orders keep the two command streams separate.
Managed request latency includes queueing, projection, required preparation
and input validation. Direct cold verification records installation separately.
Cold quick checks start with the live installation already available.
The direct quick checkout commits the edit. Direct verification and the ATC
live checkout leave it unstaged. Source bytes agree, though commands that read
Git status can observe this difference.
The cold and warm columns time the commands themselves. In the interleaved
pass, ATC initialization, task creation, start, claim, preview and checkpoint
added 347 ms for Go, 353 ms for Rust, 644 ms for Elixir and 441 ms for
TypeScript before the first private check.

The large Go fixture adds 4,096 tracked order files. Three clients try to
claim groups that overlap a fourth client's open reservation. After release,
the four clients claim disjoint files and run real Go builds in
parallel. Generated Codex events exercise the hook CLI separately, without
starting an agent. A second build wave runs while a pinned job runs Go tests.
The direct comparison starts four compilers together under idle and busy
conditions, with the competing tests in a separate checkout. ATC synchronizes
the workers before claiming, so their builds can start at different times.
Two equivalent requests must share one queued execution. Five source changes
exercise composition and verification. A child editor repeatedly exits after
writing, then the stop handler, replacement session, tracked read and reviewed
claim must recover the exact bytes. Finally, an independent task calls a
function provided by another task. The combined check must pass, the isolated
task must fail, the reviewed stack must pass and the earlier checkpoint must
still fail when replayed. These local checks cover observed interactions in
the fixture. A stopped editor exercises draft recovery separately from runner
fault injection.

`samples.jsonl` records exact argv, CLI latency, exit status, CPU, memory,
context switches and request identifiers. `report.json` records compiler
versions, profile contents, source hashes, cold and warm summaries, per-phase
timings, preparation reuse, logical disk growth and pin counts. Every sample
has a dedicated Linux subreaper. The reported wall time ends when the CLI
returns. A separate drain time includes waiting for detached descendants.
CPU sums waited processes, and peak RSS is the largest individual process
reported by Linux. For shared jobs, the process that drains the queue can
account for multiple requests. Use receipt timings for the execution itself.
In the latest profiler, `receipt_return` measures the interval from the
runner's finish timestamp to CLI exit. It includes receipt persistence,
the waiter's response to the commit, freshness checks and output. Both
ends of that interval use the host clock. The finish timestamp has
millisecond resolution. Command duration uses the monotonic clock.
Logical byte totals count a hard-linked file once within each fixture and
include Git, logs, dependencies and compiler artifacts.
Reflinks may occupy fewer physical bytes. Where Linux publishes pressure
stall counters, `pressure_pct` estimates the percentage of each invocation
with some runnable task waiting for CPU, or all active tasks stalled for
memory or I/O. Those counters cover the host and can be noisy on short calls.
The p95 is the nearest ranked observation. With fewer than 20 samples it
is the maximum. Treat these figures as local diagnostics on a shared machine.

## Local measurements on 2027-01-01 UTC

The host was an AMD Ryzen 9 7950X3D with 32 logical CPUs, 31 GiB of memory,
Btrfs scratch storage and Linux 7.3.11-300.fc45.x86_64. Tools were Python
3.15.3, Git 2.98.0, Go 1.27.5, rustc 1.103.0-nightly (543beefeb),
Cargo 1.103.0-nightly (02e765c49), Jato 0.23.3, Elixir and Mix 1.20.5,
Erlang/OTP 29 (ERTS 17.1.3), Node 24.24.0, npm 11.21.3 and TypeScript
5.9.3. Go used `GOMAXPROCS=2`, Cargo used `CARGO_BUILD_JOBS=2` and Erlang
used `ERL_FLAGS='+S 2:2'`. Each timing below is wall time in milliseconds.
Cold verification includes the separate direct installation where applicable.
Warm columns show **median / p95** of 20 observations.

Rehearsal exposed two problems in the verification environment. Jato created
a hard link to its executable, changing its inode change time and causing
an invalid receipt despite unchanged executable bytes. ATC now identifies
tools by content and mode, retaining stat data for process-local memoization.
Also, an installation key included the consuming check executable. Switching
between `mix test` and `npm test` could invalidate an otherwise identical
installation. ATC now computes that key from the preparer's inputs, tools
and environment. Both fixes precede the measured runs.

### Direct samples first

This pass used an earlier version of the profiler that always ran direct
samples first. Its scripts predate the order switch and per-invocation pressure
measurements. The ATC binary had SHA-256
`b9de20314222e917802c3d5e140c64f4b95acafa1a8c0b0184da2c2f9d132b6f`.
All 713 command invocations returned the expected outcome, including three
denied overlapping claims, a deliberate standalone failure and its replay.

| Project | Direct cold check | ATC cold check | Direct warm check | ATC warm check | Direct warm quick | ATC warm quick |
|---|---:|---:|---:|---:|---:|---:|
| Go | 5,421 | 5,669 | 127 / 131 | 318 / 396 | 123 / 131 | 130 / 145 |
| Rust | 842 | 1,117 | 89 / 92 | 342 / 425 | 111 / 120 | 122 / 131 |
| Elixir + Node | 782 | 1,237 | 480 / 519 | 909 / 1,276 | 293 / 311 | 935 / 1,505 |
| TypeScript | 1,668 | 2,229 | 907 / 1,126 | 1,060 / 1,479 | 411 / 478 | 475 / 728 |

Host load changed sharply after the direct Elixir measurements. During the
managed Elixir quick checks, a separate 10-second Linux pressure snapshot showed
30.13% CPU contention and 6.76% full memory stalls. The large quick-check
gap cannot be attributed to ATC alone. The follow-up pairs individual
invocations to reduce the effect of changes in load.

In the large Go checkout, median claim / release times were 66 / 33 ms idle
and 45 / 17 ms while the private runner was busy. Across five source edits,
the median checkpoint apply took 329 ms including 54 ms of composition.
Combined preview and apply took 388 / 467 ms. Private
input validation took 342 ms of a median 999 ms in the runner. The interrupted
editor exercise recovered all five drafts. The session retained 26 private
pins and grew from 98.76 MiB immediately after warming to 101.20 MiB at
completion, including compiler outputs, logs and history.

### Interleaved follow-up

This pass used the command above on a later ATC build with stricter checks
on installation outputs. Its binary SHA-256 was
`e22a38f52c88221aca00d3072f49fc620907faaea22d21508a2178b83a869ab9`.
The same 713 invocations had the expected outcomes. Builds and load
conditions changed between passes, so compare the two variants *within*
each pass. After these measurements, the profiler gained a timeout regression
and explicit termination of any surviving children of a timed-out command.

| Project | Direct cold check | ATC cold check | Direct warm check | ATC warm check | ATC final |
|---|---:|---:|---:|---:|---:|
| Go | 5,162 | 5,614 | 126 / 133 | 324 / 394 | 330 |
| Rust | 788 | 1,053 | 89 / 96 | 334 / 429 | 583 |
| Elixir + Node | 936 | 1,327 | 442 / 477 | 839 / 862 | 1,107 |
| TypeScript | 874 | 1,289 | 389 / 821 | 874 / 1,647 | 1,994 |

| Project | Direct cold quick | ATC cold quick | Direct warm quick | ATC warm quick | Paired warm overhead |
|---|---:|---:|---:|---:|---:|
| Go | 4,180 | 4,098 | 124 / 131 | 132 / 137 | 8.3 |
| Rust | 1,075 | 689 | 113 / 125 | 125 / 134 | 10.6 |
| Elixir + Node | 336 | 328 | 269 / 288 | 277 / 299 | 8.8 |
| TypeScript | 800 | 792 | 665 / 1,204 | 735 / 1,036 | 67.1 |

Paired overhead is the median of individual ATC minus direct times.
Median CPU pressure was 0.36% in both groups of Elixir quick calls. It reached
16.29% for direct and 15.02% for managed TypeScript quick calls. Even the
interleaved timing remains sensitive to other activity on the machine.

**Private verification took longer on all four projects.** The paired median
overheads were 201 ms for Go, 245 ms for Rust, 378 ms for Elixir and 477 ms
for TypeScript. The median wall time outside the runner itself ranged from
103 to 195 ms, including submission, queueing, waiting for the receipt and
checking applicability. The runner also fetches and checks out the revision,
checks its inputs and manages durable installation state.
Within the runner, the median time outside the five individually timed phases
was 58 ms on Go, 62 ms on Rust, 115 ms on Elixir and 115 ms on TypeScript.
That time includes work such as validating tools, opening logs and managing
the private checkout. Wall time includes those costs.

The following warm verification figures give median CPU time in ms and the
maximum observed RSS in MiB. The final column includes both the live and
private installations, compilations, Git objects and logs at the end of the
fixture.

| Project | Direct CPU | ATC CPU | Direct RSS | ATC RSS | ATC disk MiB |
|---|---:|---:|---:|---:|---:|
| Go | 169 | 246 | 87.7 | 87.2 | 96.28 |
| Rust | 118 | 230 | 67.5 | 67.9 | 340.68 |
| Elixir + Node | 558 | 786 | 100.9 | 103.0 | 2.21 |
| TypeScript | 512 | 848 | 113.5 | 121.2 | 79.91 |

The 20 warm Rust quick calls recorded 100 compiler hits and 40 skipped
test executables. All 23 private Rust checks produced distinct test markers,
including the final. Both npm-backed projects reused the installation on all
20 warm checks and installed again for the final. The Elixir asset exercise
also reinstalled twice on A → B → A, reused the unchanged installation across
profiles and verified the actual formatter behavior. That fixture grew from
0.70 MiB after the warm checks to 2.21 MiB after live builds and dependency
changes.

### Contention and recovery in the interleaved pass

Four workers each performed five cycles. The direct busy exercise completed
eight competing Go tests. The managed one completed thirteen and also ran two
queue clients. Those differences limit attribution of the timing gap. The
results describe the workflows under load. The final two columns are the
managed live command and release, each with 20 observations per condition.

| Condition | Direct build | Claim | ATC quick | Release |
|---|---:|---:|---:|---:|
| Idle | 234 / 306 | 64 / 123 | 236 / 268 | 28 / 63 |
| Busy | 176 / 269 | 50 / 95 | 232 / 338 | 21 / 44 |

The separate Codex hook fixture measured 44 / 85 ms before an edit and
31 / 54 ms afterward. Both queued requests retained distinct IDs and shared
one 677 ms execution after a median 2,662 ms in the queue.

Across five source changes, checkpoint apply took 337 / 448 ms including
56 / 152 ms of composition. Summing each edit's preview and apply gives
391 / 471 ms, or 457 / 528 ms including the claim. The following check took
883 / 1,076 ms overall. Its median
phase times were 45 ms queue, 65 ms fetch, 50 ms checkout, 0 ms preparation,
290 ms execution and 244 ms validation. The validation work on 4,096 extra
tracked files cost nearly as much as the actual Go tests.

All five interrupted edits survived. From stop to reviewed reclaim, including
the measurement wrappers, the median was 429 ms and maximum was 705 ms.
Private pins grew from one to ten after the five edits, twenty after recovery
and 26 after dependency tests. Disk usage grew from 98.76 to 101.20 MiB
after priming. The combined check passed in 804 ms. The isolated upper task
failed in 917 ms. After the reviewed dependency change, the stacked upper task
passed in 959 ms, the lower receipt stayed applicable and the original upper
checkpoint still failed in 662 ms.

### Separate coordinator recovery test

At 03:35 UTC on 2027-01-01, a newer in-progress coordinator build ran
the following local fault-injection test independently of both profiles.

```sh
go test ./internal/atc -run '^TestRecoverAmbiguousRunner$' -count=1 -v
```

The test timed `atc run` after each simulated process loss. Recovery before
dispatch took 188 ms including one execution of the pending job. When the
command might already have run, recovery took 26 ms and withheld verification
credit without retrying. Recovery after the result was recorded but before
the caller received a reply took 17 ms. Each case checked that the command
executed exactly once and that its diagnostic survived. These are individual
observations on the test build.

## ATC 0.2.0 with the revised agent workflow

The 2027-01-01 06:03 UTC run used binary SHA-256
`485c3ea48b24731a8236ae70ad17b6e6eaacd437e8bce1dc745a7f06e619ff2e`.
This build includes the extra overwrite checks, session validation and
reviewed approval file support. Tool versions matched the earlier
interleaved run. This run used 20 alternating warm samples per arm,
five source changes and 4,096 extra tracked files. All 713 invocations
had their expected outcomes, including three deliberate claim conflicts
and two failing dependency checks. A separate pass recomputed medians,
p95s and counts from the 127 groups of retained raw samples.

All timings are in ms. Warm columns show median / p95. The last column
of each table gives the median difference within pairs. The cold live
commands start after installing any required dependencies.

| Live quick | Direct cold | ATC cold | Direct warm | ATC warm | Paired overhead |
|---|---:|---:|---:|---:|---:|
| Go | 3,998 | 4,045 | 122.1 / 125.6 | 126.0 / 131.6 | 4.4 |
| Rust | 704 | 671 | 109.0 / 121.4 | 117.8 / 124.8 | 7.4 |
| Elixir + Node | 324 | 343 | 266.4 / 279.4 | 278.5 / 292.5 | 12.2 |
| TypeScript | 346 | 343 | 288.1 / 297.2 | 297.7 / 306.6 | 9.2 |

| Verification | Direct cold | ATC cold | Direct warm | ATC warm | Paired overhead |
|---|---:|---:|---:|---:|---:|
| Go | 5,218 | 5,338 | 123.3 / 129.0 | 314.0 / 315.4 | 191.3 |
| Rust | 761 | 1,055 | 86.4 / 89.6 | 333.0 / 350.5 | 247.2 |
| Elixir + Node | 876 | 1,271 | 431.6 / 446.0 | 845.7 / 856.7 | 404.4 |
| TypeScript | 813 | 1,293 | 333.8 / 340.2 | 773.7 / 800.2 | 439.5 |

Private checks still cost more time on every fixture. The much smaller
TypeScript quick overhead relative to the earlier run coincided with
lower host pressure. Its median CPU pressure was 0.206% direct and
0.185% managed. Timing differences across builds include changes in
host load. Only the within-run comparisons share each sampling window.

| Project | Direct / ATC warm CPU ms | Direct / ATC peak RSS MiB | ATC final ms | ATC disk MiB |
|---|---:|---:|---:|---:|
| Go | 168 / 245 | 87.7 / 87.8 | 341 | 96.29 |
| Rust | 114 / 223 | 66.7 / 66.5 | 495 | 340.69 |
| Elixir + Node | 545 / 633 | 102.9 / 104.9 | 1,197 | 2.22 |
| TypeScript | 439 / 732 | 113.6 / 122.2 | 1,344 | 79.92 |

The Rust quick calls recorded 100 compiler hits and 40 skipped test
executables. All 23 managed Rust checks executed tests, with no Jato
fallback. Both npm fixtures reused the prepared installation on all 20
warm checks and prepared again for the final.

Four concurrent agents completed 20 cycles in each condition. Median /
p95 claim, quick and release times were 55.0 / 101.2, 162.8 / 173.9 and
21.2 / 46.1 idle. Under load they were 40.2 / 76.1, 165.0 / 172.9 and
11.6 / 15.8. The busy runs completed seven competing tests in the
direct workflow and thirteen in the managed workflow. Two separate
managed queue requests shared one execution. That asymmetry and
differences in start times limit direct comparisons under contention.

The five larger edits took 239.6 / 289.4 for checkpoint apply, 288.1 /
337.8 including the matching preview, and 334.9 / 374.8 with the claim.
Subsequent checks took 647.1 / 655.2 overall, including a median 219 ms
of validation. All five interrupted edits survived. Median reclaim time
was 232.6 ms. The final fixture held 26 private pins and used 101.21 MiB.
The combined check passed, the isolated dependent task failed, and a
reviewed restack passed. Replaying the old task still failed as expected.

## ATC 0.2.1 and verification waits

The first 0.2.1 profile used SHA-256
`59e26da6cc0fed0d2f63e4ab5909acc0c5aeecfac58926c91f5b42eee76ffef6`.
It included source provenance checks and the schema 3 review bindings.
Before the last handoff changes, median paired warm overheads in ms
were as follows.

| Project | Live quick | Private verification |
|---|---:|---:|
| Go | 8.9 | 192.5 |
| Rust | 7.1 | 262.8 |
| Elixir + Node | 4.9 | 433.3 |
| TypeScript | 7.3 | 455.6 |

This run had 713 commands and 127 audited groups. The median larger
edit took 210.9 ms to apply, 238.9 ms including preview and 295.0 ms
including the claim. Median reclaim took 217.2 ms.

### Waiting for a committed receipt

The original waiter checked SQLite every 65 ms. A first attempt to
wake it on a Linux write notification often read the WAL before the
transaction committed. In a 24-pair development probe, median return
time rose from 55 to 86 ms. Grouping writes for 5 ms helped the median,
but a later 40-pair check found three long waits and a p95 of 92.8 ms,
compared with 82.8 ms under the old loop. The updated waiter checks
again after a short delay and backs off to 65 ms during inactivity.
Only a database read can establish that a receipt exists. Runner
recovery and polling continue if file notifications are unavailable.

The [paired script](../experiments/perf/receipt_wait.py) compared the
single notification attempt with backoff in 50 pairs. Median / p95
return time was 49.1 / 117.1 ms with a single opportunity to read the
commit and 43.8 / 69.0 ms with backoff. This comparison used the
intermediate binary `f027b9fe77229d7cb3f6d9e4c6f1fcfb6296b2cf18b81a1d04acba9513004476`
and the candidate below. Host load varied between experiments.

The final 40-pair comparison used these two builds of 0.2.1.

| Build | SHA-256 |
|---|---|
| Fixed polling after the handoff fixes | `c6399b86f4db31da76e58dc84f6caf461267572611ae6136829e0e99e1aa1b49` |
| Release candidate with notification and backoff | `84070a535ecd98c41ccc9dc7fc806bbeb073dd2d7ddfd0e4b755065843f6aa2d` |

| Minimal pinned check, ms | Fixed median / p95 | Candidate median / p95 | Median paired saving | Candidate lower |
|---|---:|---:|---:|---:|
| End to end | 183.6 / 191.4 | 173.3 / 187.2 | 12.2 | 35/40 |
| Receipt return | 43.8 / 55.0 | 30.3 / 37.3 | 12.8 | 38/40 |
| CPU | 62.6 / 71.8 | 64.2 / 71.0 | −1.6 | 16/40 |

The candidate traded a small increase in median CPU for lower median
latency in this exercise. The same mechanism handles a canceled request
while its coalesced peer is still running. It never approves a result on
a file notification alone.

### Four-toolchain release profile

Both builds above completed separate full interleaved profiles. They
used the same profiler sources, toolchain versions, initial trees, edits
and settings. Each run recorded 713 commands in 127 groups, with three
intentional claim conflicts and two expected dependency failures. The
journal audit checked all outcomes and recomputed the distributions.
The two runs were sequential. CPU pressure was higher during the second
run, so differences between whole profiles cannot isolate a code change.

This table isolates the interval after the runner finished on warm
verification jobs. Times are median / p95 ms. Pressure gives median
host CPU stall percentage while each managed command was active.

| Project | Fixed polling | Candidate | Fixed pressure % | Candidate pressure % |
|---|---:|---:|---:|---:|
| Go | 35.8 / 47.7 | 29.2 / 35.1 | 1.31 | 2.17 |
| Rust | 68.1 / 79.0 | 33.0 / 38.0 | 1.44 | 2.09 |
| Elixir + Node | 67.3 / 86.2 | 31.3 / 40.2 | 1.20 | 2.13 |
| TypeScript | 44.2 / 85.3 | 30.3 / 39.1 | 1.12 | 1.43 |

The tables below compare the release candidate with the direct command
in the **same sampling window**. Cold times are single observations.
Warm columns show median / p95 over 20 samples. Overhead is the median
of the 20 paired differences. All times are milliseconds.

| Live quick | Direct cold | ATC cold | Direct warm | ATC warm | Paired overhead |
|---|---:|---:|---:|---:|---:|
| Go | 4,987 | 5,159 | 153.8 / 167.6 | 164.5 / 196.5 | 12.7 |
| Rust | 800 | 761 | 127.7 / 143.8 | 135.4 / 149.5 | 8.1 |
| Elixir + Node | 410 | 408 | 334.5 / 352.4 | 338.6 / 378.9 | 7.7 |
| TypeScript | 370 | 376 | 327.4 / 341.8 | 337.4 / 353.0 | 7.9 |

| Verification | Direct cold | ATC cold | Direct warm | ATC warm | Paired overhead |
|---|---:|---:|---:|---:|---:|
| Go | 6,463 | 6,859 | 157.8 / 176.3 | 352.1 / 368.3 | 193.0 |
| Rust | 929 | 1,335 | 101.3 / 110.8 | 336.3 / 353.0 | 235.6 |
| Elixir + Node | 902 | 1,338 | 546.0 / 592.7 | 905.8 / 965.1 | 362.8 |
| TypeScript | 954 | 1,384 | 374.0 / 393.2 | 816.6 / 853.0 | 437.8 |

Returning the receipt sooner addressed only one part of the cost.
Private verification remained slower than direct tests in every language.
In the fixed polling profile, the corresponding median paired overheads
were 180.1, 248.7, 365.3 and 424.1 ms. Overall overhead went up on two
fixtures and down on two.

Setup sums initialization, task creation, start, claim, preview and
checkpoint in the first edit. CPU and RSS are for warm verification.
Disk counts logical bytes at the end of each managed fixture.

| Project | Setup ms | Direct / ATC CPU ms | Direct / ATC peak RSS MiB | ATC final ms | Disk MiB |
|---|---:|---:|---:|---:|---:|
| Go | 475 | 207 / 290 | 86.5 / 86.4 | 432 | 96.29 |
| Rust | 484 | 129 / 253 | 66.2 / 66.2 | 530 | 340.69 |
| Elixir + Node | 516 | 508 / 740 | 101.6 / 101.5 | 1,331 | 2.22 |
| TypeScript | 537 | 490 / 828 | 112.8 / 122.1 | 1,472 | 79.92 |

The Rust live checks recorded 100 compiler hits and 40 skipped test
executables. All 23 pinned Rust jobs executed tests with no fallback.
The Elixir and TypeScript projects each reused the prepared installation
on all 20 warm checks and prepared again for the final.

### Contention and recovery on the candidate

Four concurrent workers completed 20 cycles per condition. Times show
median / p95 ms. The busy scenario completed seven competing tests in
the direct checkout and twelve in ATC. Two queued managed requests
shared one execution. That difference and the timing of the claim barrier
limit conclusions about performance under equal load.

| Background | Claim | Live quick | Release |
|---|---:|---:|---:|
| Idle | 48.4 / 76.0 | 147.1 / 154.8 | 17.8 / 26.5 |
| Busy | 35.4 / 58.9 | 151.6 / 156.2 | 9.7 / 19.1 |

Synthetic pre-edit and post-edit hooks took 25.7 / 102.5 and 18.1 / 28.2 ms.
With 4,096 added files, five checkpoint applies took 203.8 / 239.1 ms,
237.1 / 272.3 including preview and 274.8 / 307.1 including the claim.
Median composition took 27 ms. The subsequent checks took 607.3 /
616.3 ms with median phase times of 19 ms queued, 40 ms fetching,
29 ms checking out, 0 ms preparing, 188 ms executing and 220 ms
validating the inputs.

All five interrupted edits survived. Reclaim took 212.4 / 218.1 ms.
The fixture ended with 26 pins and 101.21 MiB of logical files.
The combination passed in 623 ms and the isolated consumer failed in
472 ms. The reviewed restack took 138 ms. Its new tip passed in 603 ms
and the old tip failed again in 471 ms.

## ATC 0.2.2 after the six-hour review

The 0.2.2 candidate had SHA-256
`209f211fa19a74e55057a4903e2de56286da34de328cfc0da5444a5f22e976c5`.
The four-language interleaved run used the same tool versions, Jato
executable, profiler sources and initial trees as the last 0.2.1 profile.
The audit reconstructed 713 commands across 127 groups. The workflow
stress runs had finished before this measurement.

Cold numbers are single observations. Warm cells are median / p95
over 20 observations. For each pair, subtract the direct command time
from the ATC time. The last column shows the median of those differences.
Times are in milliseconds.

| Live feedback | Direct cold | ATC cold | Direct warm | ATC warm | Paired difference |
|---|---:|---:|---:|---:|---:|
| Go | 3,852 | 3,790 | 116.5 / 119.4 | 122.4 / 126.5 | 7.3 |
| Rust | 645 | 560 | 102.6 / 110.8 | 109.2 / 118.8 | 6.8 |
| Elixir + Node | 332 | 308 | 255.6 / 261.3 | 263.0 / 272.4 | 7.4 |
| TypeScript | 325 | 337 | 279.9 / 284.3 | 287.6 / 292.9 | 8.0 |

| Private verification | Direct cold | ATC cold | Direct warm | ATC warm | Paired difference |
|---|---:|---:|---:|---:|---:|
| Go | 5,059 | 5,212 | 122.0 / 126.2 | 278.2 / 282.3 | 155.8 |
| Rust | 779 | 1,106 | 82.0 / 84.1 | 279.6 / 285.0 | 197.0 |
| Elixir + Node | 500 | 1,068 | 414.5 / 421.1 | 714.7 / 719.2 | 299.6 |
| TypeScript | 467 | 1,223 | 322.7 / 330.1 | 722.5 / 736.7 | 399.9 |

Median CPU time for a warm private check includes the CLI and its
children. Peak RSS is the median of the largest individual process in
each sample. Disk figures cover logical file sizes at the end of the
ATC fixture. CPU pressure is the median host stall percentage while
that check was running.

| Project | Direct CPU ms | ATC CPU ms | Peak RSS MiB | End MiB | CPU pressure % |
|---|---:|---:|---:|---:|---:|
| Go | 166.8 | 244.5 | 86.8 | 96.3 | 0.15 |
| Rust | 109.9 | 221.1 | 67.9 | 340.7 | 0.35 |
| Elixir + Node | 536.1 | 753.3 | 101.0 | 2.2 | 0.10 |
| TypeScript | 424.6 | 720.8 | 118.0 | 79.9 | 0.11 |

The warm Rust live checks reported 100 compiler cache hits and
40 skipped test executables. Elixir and TypeScript each reused the
installation for all 20 warm checks. The independent audit verified the
command order, inputs, execution outcomes and recorded reuse.

Four clients shared a Go project in a separate contention exercise.
Times show median / p95 milliseconds for each operation. The competing
commands and claim schedules varied across conditions.

| Background | Claim | Live quick | Release |
|---|---:|---:|---:|
| Idle | 57.0 / 102.9 | 136.1 / 144.8 | 25.5 / 38.0 |
| Busy | 36.2 / 57.8 | 137.4 / 140.9 | 9.8 / 13.3 |

With 4,096 added files, the five checkpoint applies took
236.3 / 275.4 ms, or 332.7 / 366.8 ms
including the claim and preview. Subsequent checks took
588.0 / 594.7 ms. All five interrupted edits survived. Reclaiming
them took 210.6 / 213.8 ms. The fixture ended with
26 pins and 101.21 MiB in logical files.

The combined check passed in 610 ms even though the isolated consumer
failed in 480 ms. Restacking took 136 ms. The new tip passed in 608 ms
and the old tip failed again in 467 ms. The synthetic pre-edit and
post-edit callbacks took 28.9 and 18.7 ms at the median.

The median claim, preview and apply increased from 274.8 ms in the
0.2.1 profile to 332.7 ms here. The cold and warm direct commands also
changed across profiles. The measurements came from separate windows on
a shared host. The paired comparisons below alternate builds within
the same window.

### Queue reads and receipt waits

The queue exercise used 30 alternating pairs per command and history
size. Both builds agreed on every shared response field. It also checked
the active job counts, branch and pagination added in 0.2.2.
All times in the table are median / p95 milliseconds.

| Rows | View | 0.2.1 | 0.2.2 |
|---:|---|---:|---:|
| 50 | `jobs --limit 12` | 4.4 / 5.0 | 4.5 / 4.9 |
| 50 | `status --mine` | 17.4 / 18.1 | 20.9 / 22.1 |
| 50 | `next --mine` | 17.3 / 18.4 | 20.9 / 22.0 |
| 25,000 | `jobs --limit 12` | 108.5 / 110.6 | 4.6 / 5.0 |
| 25,000 | `status --mine` | 161.2 / 164.1 | 22.8 / 23.8 |
| 25,000 | `next --mine` | 163.0 / 166.1 | 22.8 / 24.2 |

A separate 40-pair run measured freshly executed checks of a one-file
private tree using the command `true`. Each arm used a fresh receipt for
each sample. Return time starts when the runner records completion
and includes the remaining work before the CLI exits.

| Measurement | 0.2.1 | 0.2.2 |
|---|---:|---:|
| Total wall ms | 138.8 / 163.3 | 140.7 / 168.9 |
| Return ms | 26.9 / 31.3 | 27.9 / 33.9 |
| CPU ms | 50.7 / 52.0 | 53.3 / 54.5 |

At 25,000 jobs, the median cost of listing twelve jobs fell from
108.5 ms to 4.6 ms. The two worker views fell from 161–163 ms to
about 23 ms. At 50 jobs the worker views cost about 3.6 ms more.
The minimal verification also cost a median 2.2 ms more per matched pair.

The two queue sizes and the one-file check are diagnostic workloads.
They cannot establish a change in time or tokens per successful port.
The [measured application study](study.md) ended before these fixes.

## Git LFS pin audit

Run the storage microbenchmarks locally with

```sh
go test ./internal/gitstore -run '^$' -bench='Benchmark(LFSAudit|AuditPins)' -benchtime=5x -count=2 -benchmem
```

The LFS fixture audits eight different commits that share one 8 MiB
object. Setup is outside the timed loop. Both variants inspect the
pins, check Git connectivity and hash the entire payload once per batch.
The second removes the derived object lists before timing, forcing a
fresh attribute and pointer scan for each revision.

On a Linux AMD64 Ryzen 9 7950X3D host with Go 1.27.5, the two five-iteration
runs took 6.55 and 6.69 ms per batch with the lists, and 37.46 and 38.25 ms
without them. Allocations were about 152 kB and 1.73 MB per batch,
respectively. The ordinary 13-pin batch took 2.79 and 2.74 ms.
These are warm local measurements. Each distinct payload still adds
read and hashing cost. These runs measure neither network transfer nor
a team's development time.

### Changes in 0.2.5

Import now batches attribute lookups within each pass. The final observation
still reads the current rules. In one local comparison, 500 untracked files
(half matched an LFS rule) and one tracked deletion caused 1,007 calls to
`git check-attr` on 0.2.4 and 7 on the development build. The same fixture
with 10 untracked files and one deletion went from 27 calls to 7. A shell
wrapper counted Git processes, which also adds to the measured cost. For
501 changes the elapsed times were 1.93 s and 0.25 s. Both builds reported
identical initial entries and left the Git index byte-for-byte unchanged.
These are individual observations on this host.

`TestLFSAdmissionAuditsSharedPayloadOnce` checks that one selection audits
a shared payload once across healthy task pins. Execution and the final
freshness check still validate the input independently. Warm runner slots
populate their own media cache for the selected revision so that Git LFS
checks can inspect the original payload even after ordinary cache pruning.

Identifying an available Git LFS helper adds work to a new process. In a
small local repository, 40 alternating pairs of `atc receipt ID --json`
calls measured median times of 12.07 ms before the change and 20.02 ms
after it with a 14,204,016-byte helper. Without the helper the medians
were 12.00 ms and 11.93 ms. Repeated lookups in one process can reuse the
existing tool identity cache.

### Request IDs in 0.2.6

The [history fixture](../experiments/perf/history_views.py) compares the
same JSON fields across releases and checks the added request IDs. With
one request per job, its ID must match the corresponding job ID in this
fixture. The shared-job regressions exercise distinct IDs and cancellations.
The table shows median / p95 milliseconds over 90 alternating pairs per
command on this host. Other local tests ran concurrently.

| Jobs | Command | 0.2.5 | 0.2.6 development build |
|---:|---|---:|---:|
| 50 | `jobs --limit 12` | 4.36 / 5.01 | 4.46 / 5.19 |
| 50 | `status --mine` | 29.62 / 31.90 | 30.27 / 31.88 |
| 50 | `next --mine` | 30.42 / 32.02 | 30.41 / 31.99 |
| 25,000 | `jobs --limit 12` | 4.37 / 5.03 | 4.62 / 5.07 |
| 25,000 | `status --mine` | 31.96 / 33.92 | 32.30 / 33.67 |
| 25,000 | `next --mine` | 31.89 / 33.63 | 31.91 / 34.17 |

Each history has two actual checks and synthetic finished jobs for the
remaining rows. The largest observed change in median time was 0.66 ms.
These timings include CLI startup and JSON output. They do not isolate
the cost of any one change or predict latency with many active requests.

### History lookup in 0.2.7

We ran the same [fixture](../experiments/perf/history_views.py) with
25,000 jobs, including two real checks, on the frozen builds used for the
[operational exercises](operations-usability.md). Times are median / p95
milliseconds across 50 alternating pairs per command.

| Command | 0.2.6 | 0.2.7 development build |
|---|---:|---:|
| `jobs --limit 12` | 5.61 / 7.44 | 5.73 / 8.64 |
| `status --mine` | 38.45 / 48.69 | 38.36 / 43.80 |
| `next --mine` | 38.68 / 44.95 | 38.46 / 45.91 |

Other checks ran on the same host. The largest median difference was
0.22 ms. The slower tail on `jobs` bears watching. These samples cover
finished history and CLI startup, with no claim about active queues.
