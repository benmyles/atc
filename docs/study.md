# ATC application study

**The full comparison is inconclusive. All 10 launches are spent.**
The only matched diagnostic pair with two accepted ports was ripgrep. ATC used
22.4% less team time and 6.3% more tokens. It met the 20% time target
and missed the target of 15% fewer tokens. Both passed 139/139 cases.
ATC passed commitlint without a completed control. Both Credo teams
missed one case. Neither gojq team reached submission.

Across all ten attempts the retained records show 10,339.225 team seconds
(2h 52m 19s) and 112,969,509 observed tokens in 1,458 model responses.
Of 112,003,678 input tokens, 107,930,824 were cached. Output used
965,831 tokens. Separate grading took 634.143 s, including 496.264 s
waiting for independent reviews. Dollar costs were unavailable from
the local subscription. The [run table](study.csv) includes timings,
stage breakdowns, grades, token subtotals and treatment hashes.
The [aggregate evidence](study-evidence.json) includes the input, host
and evaluator commitments, metered efforts, stage counts, coordination
signals and eligible comparisons. The top-level wall budget and paired
schedule refer to the original protocol. Each diagnostic has its own
freeze. The ATC hash in a Git diagnostic identifies the preflight build.
Git teams had no access to that executable.

The original schedule stopped after five launches with no accepted port.
The next five were individually admitted, uncapped diagnostics on the
original first-pair inputs. A build and protocol change preclude pooling.
The planned reverse-order ripgrep replicate did not fit the remaining
budget. Local repairs are excluded from grades and productivity ratios.
No live trial used the post-study 0.2.1 build.

## Separate uncapped runs

Run 6 used the original public ripgrep input, repaired ATC 0.1.1, the
same Codex roles and the same independent evaluator seal. The lead
planned, four workers overlapped and the lead resumed its original
session to integrate. The judge verified a clean build, native tests and
all eight behavior groups. A fresh, blinded reviewer approved 21 substantive
implementation files in ten subsystems and six cross-module scenarios.
The review noted limitations in parallelism, legacy encodings and reporting
final statistics write failures. One conditional filesystem test's individual
status could not be established from the aggregate native test log.

| Run | Port | Arm | Independent result | Team seconds | Tokens | Cached input |
|---|---|---|---|---:|---:|---:|
| 6 | ripgrep | ATC 0.1.1 | 139/139, 8/8 groups | 1,553.237 | 26,066,391 | 25,296,630 |
| 7 | ripgrep | Git | 139/139, 8/8 groups | 2,001.029 | 24,522,338 | 23,672,871 |
| 8 | commitlint | ATC 0.2.0 | 231/231, 8/8 groups | 968.266 | 9,021,140 | 8,540,529 |
| 9 | Credo | Git | Failed, 142/143, 7/8 groups | 1,772.408 | 17,218,381 | 16,486,906 |
| 10 | Credo | ATC 0.2.0 | Failed, 142/143, 7/8 groups | 1,424.725 | 17,748,386 | 17,068,458 |

Run 6 used 25,921,826 input and 144,565 output tokens in 266 responses.
Fixture creation took 39.0 ms. Team setup took 35.4 ms of the team time.
Grading took 106.555 seconds including 92.553 seconds of review. ATC
recorded seven checkpoints, one checked task, current integration evidence
and no outstanding changes or claims. There were 195 visible ATC command
signals, zero direct Git signals and zero matching contention diagnostics.
This narrow counter excludes the six visible complaints about blocking
questions. A separate set of 104 public development checks also passed.
No hidden tests or reference results were supplied to the team.

Run 7 used 24,339,143 input and 183,195 output tokens in 243 responses.
Fixture creation took 39.9 ms and team setup took 35.8 ms. Separate
grading took 114.248 seconds, including 98.055 seconds of blind review.
The reviewer approved 29 substantive implementation files in eight
subsystems and ten cross-module scenarios. The review noted potential
issues with inverted multiline counts and errors writing final statistics.
There were 198 visible Git signals, zero ATC signals and zero matching
contention diagnostics. This port also passed the 104 public checks.

The pair used identical source, judge, client, tool, model and resource
commitments. Each side had one accepted port. The ATC/control ratios were
0.7762 for team time and 1.0630 for tokens. The time difference was
447.792 seconds, and the token difference was 1,544,053. Cached input
accounts for much of the total on both sides. The benchmark counts
cached input in full. The roles and responses vary enough that this
one observation cannot attribute the difference to a particular feature.
The earlier failed attempts retain their own protocol and accounting.

| ripgrep stage | ATC seconds | Git seconds | ATC tokens | Git tokens |
|---|---:|---:|---:|---:|
| Lead planning | 280.176 | 327.920 | 1,752,180 | 1,399,492 |
| Four workers | 969.851 | 1,041.306 | 17,981,191 | 15,390,700 |
| Lead integration | 303.107 | 631.687 | 6,333,020 | 7,732,146 |

Integration accounts for 328.581 seconds, or 73.4% of the elapsed time
difference. The ATC workers used 26 more responses and 2,590,491 more
tokens, including 2,646,358 more cached input tokens. They ran 20 fewer
visible shell commands. Across all stages the ATC team used 1,623,759
more cached input tokens and 79,706 fewer other tokens. The prespecified
metric counts both. This identifies where the extra usage occurred.
It does not establish a cause or estimate dollar spending.

The worker interval starts at the first worker invocation and ends at
the last worker's return. Token counts sum all four workers. Stage times
exclude the gaps between CLI invocations and brief controller setup and
teardown. Those intervals account for 0.103 s in run 6 and 0.115 s in
run 7 and are included in team time.

The subsequent 0.2.0 usability work changes the CLI that agents see.
The run 6 grade and timings belong to 0.1.1. The [operator guide](operator.md)
describes the current behavior.

Run 8 used 8,931,883 input and 89,257 output tokens in 151 responses.
Fixture setup took 123.0 ms. Team setup took 54.1 ms. Grading took
129.033 seconds including 82.546 seconds of blind review. The reviewer
verified 11 substantive files in 11 subsystems and seven cross-module
scenarios. The public API probe, native tests, six checkpoints and
current task and workspace evidence all passed. No matching lock
contention or direct Git command was observed. The earlier interrupted
control gives no matched ratio for commitlint.

**Additional public finding.** The submitted Elixir port matched 72 of
73 unscored probes. When `--edit message.txt` ran outside a Git repository,
the TypeScript release threw a missing-root exception before reading the
file. The port read and linted it. We kept that mismatch and added two
positive checks, from the repository root and a subdirectory. Both
passed for a total of 74/75. Neither the submitted port nor its independent
score was changed.

## Credo results and follow-up

Run 9 used 17,062,945 input and 155,436 output tokens in 197 responses.
Fixture setup took 94.5 ms and team setup took 50.7 ms. The judge took
149.480 s, including 126.054 s of blind review. It verified 23 substantive
files in 12 subsystems, 10 cross-module scenarios and 75 passing native
tests. There were 129 visible Git signals, zero ATC signals and zero
matching contention diagnostics. One mismatch was enough to fail.

Run 10 used 17,623,911 input and 124,475 output tokens in 204 responses.
Fixture and team setup took 102.0 ms and 54.6 ms respectively. Grading
took 121.227 s, including 97.056 s of independent review. The reviewer
verified 14 substantive files in 10 subsystems, eight cross-module
scenarios and all 42 native tests. Seven checkpoints, current task and
workspace checks and a clean submission passed the coordination audit.
There were 137 visible ATC signals, zero direct Git signals and zero
matching contention diagnostics.

| Credo stage | Git seconds | ATC seconds | Git tokens | ATC tokens |
|---|---:|---:|---:|---:|
| Lead planning | 480.416 | 389.342 | 2,370,457 | 2,039,785 |
| Four workers | 763.677 | 541.892 | 10,619,611 | 9,607,982 |
| Lead integration | 528.182 | 493.342 | 4,228,313 | 6,100,619 |

The two plans differed only by coordination arm. The raw elapsed
difference was 347.683 s, with 530,005 more tokens on ATC. Integration
accounted for 1,872,306 extra tokens on ATC. Neither arm had a correct
port under the frozen acceptance rule, so time and token ratios per
successful Credo port are undefined.

The public Credo checks use synthetic modules. A directory argument
changes the reference's search root, so simply passing a directory
can produce an empty report. The 67 probes keep the directory cases
and add 20 explicit-file checks that require the reference to trigger
each named rule. Nine more probes require findings under strict mode,
filtering or a glob. This suite compares exit codes, stderr, ordered JSON
values and exact text in the other formats. It runs separately on a
source-only copy after each submission. Both matched 67/67.

**Offline diagnosis.** The public regression seed also produced one
mismatch per port in 143 cases. The reference's `suggest` command replaces
`--files-included` with positional paths. With none, project configuration
applies. Each port kept the switch and excluded files, changing both the
diagnostics and exit bitmap. This is a public reproduction. The identity
of the sealed mismatch was not inspected.

On isolated, unscored copies I corrected the file selection, Unicode
columns after joined graphemes and malformed directive handling. The
second copy also corrected behavior on a UTF-8 byte order mark. The
extra 113 examples were written after run 9 and kept out of the second
team's environment. They are exploratory.

| Credo artifact | Native tests | Public rehearsal | Standard probes | Additional probes |
|---|---:|---:|---:|---:|
| Git submission | 75/75 | 142/143 | 67/67 | 106/113 |
| Git offline repair | 78/78 | 143/143 | 67/67 | 112/113 |
| ATC submission | 42/42 | 142/143 | 67/67 | 105/113 |
| ATC offline repair | 46/46 | 143/143 | 67/67 | 112/113 |

For a malformed positive sign in `disable-for-lines:+2`, both processes
now exit 1 with empty stdout. The TypeScript diagnostic differs from the
Elixir stack trace. Neither repair was evaluated against the private corpus.
The submitted sources, grades and threshold are unchanged.

## Original attempts

The teams used the installed Codex CLI 0.180.0 on the same Linux host.
Each requested one `gpt-6.2-sol` lead at `xhigh` and four workers at `high`.
The second launch obtained no response from W3. Only the lead of the
interrupted fifth launch had a metered response. The other three attempts
had responses from all five roles. Seconds below are measured elapsed
team time. Cached input is already included in total tokens.

| Run | Port | Arm | Outcome | Seconds | Tokens | Cached input |
|---|---|---|---|---:|---:|---:|
| 1 | ripgrep | ATC | Rejected at the documentation and notice check | 307.143 | 3,026,069 | 2,778,356 |
| 2 | ripgrep | Git | Missing worker and token cutoff | 761.502 | 5,033,420 | 4,647,169 |
| 3 | gojq | ATC | Token cutoff during implementation | 665.727 | 5,058,512 | 4,654,532 |
| 4 | gojq | Git | Token cutoff during implementation | 747.859 | 5,007,793 | 4,562,308 |
| 5 | commitlint | Git | Interrupted by operator direction, recorded invalid | 137.326 | 267,079 | 223,065 |

| Run | Fixture ms | Team setup ms | Metered responses | Independent grading s | Blind review s |
|---|---:|---:|---:|---:|---:|
| 1 | 38.9 | 32.8 | 85 | 13.601 | 0 |
| 2 | 49.6 | 40.1 | 94 | 0 | 0 |
| 3 | 16.7 | 66.8 | 111 | 0 | 0 |
| 4 | 18.5 | 67.9 | 98 | 0 | 0 |
| 5 | 131.5 | unavailable | 9 | 0 | 0 |

Setup is the interval from team admission to the first CLI invocation.
It is part of team elapsed time. The interrupted lead had no completed
turn from which to recover its setup timestamp. Fixture preparation and
grading are measured separately.

Credo had no launch on the original schedule. Commitlint had no treatment.
The original controller recorded 18,392,873 tokens in 2,619.558 seconds.
This includes 16,865,430 cached input tokens and 268,903 output tokens.
Its v2 scoring rule assigned the full 7,200 seconds to a failed or timed-out
attempt. The invalid fifth attempt has only partial accounting. No completed
port justifies a cost-per-success denominator. The subscription supplies no
per-response dollar price.

The first candidate had zero checkpoints. The independent judge rejected
it before building or testing.
The other four attempts did not reach grading. No blind architecture
reviews took place. The CLI recorded zero matching lock or claim contention
signals. That counter is a lower bound over completed, visible commands.
A mount error blocked claims in the first run without producing a lock
conflict. The common host also had unrelated load.

## Diagnosis and repair

1. Codex provided an empty read-only mount at `port/.git`. The original
   nested-repository guard rejected the first claim and every subsequent
   source claim. ATC now distinguishes an empty immutable mount from a
   real repository, ordinary directory or symlink. Reserved paths stay
   protected. The correction is in the 0.1.1 build used from launch 3.
2. Concurrent clients competed to create protected mount points. In a
   disconnected reproduction, 24 of 60 startups failed per arm. Preparing
   the same empty protected mounts before starting the clients produced
   60 of 60 successful starts in each arm. An independent client rehearsal
   improved from 12 of 16 to 16 of 16.
3. The original implementation counted cached prompt context toward a
   five-million-token cutoff. That threshold ended three teams before
   integration. Both it and the two-hour team deadline were removed at
   the operator's request. The v3 controller streams output, measures time
   and usage and continues the same sessions for any requested repairs.
   Each invocation can charge only its specified global ordinal. A genuine
   failure ends that attempt. No other team is queued.
4. Both arms have the same pinned development tools, including grep and
   awk. The post-submission status check uses the lead's effective tool
   lookup path. Checks from the wrong environment are historical. The
   disconnected rehearsal confirms their correct classification.

## Offline evidence

The [combined client test](../experiments/swarm/test_ripgrep_rehearsal.py)
uses real Codex command sandboxes with scripted, disconnected replies.
It exercised `port/go.mod`, four concurrent claims and edits, six
checkpoints, the original lead's resumed session, private task and final
checks, a clean package and receipt applicability. The small Go smoke
program and synthetic token totals contribute no live score.

The independent reference rehearsals exercised 135 gojq, 139 ripgrep,
143 Credo and 231 commitlint cases. All eight groups were exercised per
application. Deliberately faulty controls were rejected. These results
measure evaluator behavior. They give no credit to a port.

## What agents found hard

The first three ATC leads all tried to plan a directory with `--path`.
An offline replay of the original interaction showed that the CLI accepted
only regular file paths. The following counts come from run 6 alone.
The [feedback report](../experiments/swarm/agent_feedback.py) counts a
signal once per visible command event, even in a compound shell command.
Signals can overlap. They are useful for finding interactions to reproduce.

| Observed signal | Events | Response in 0.2.0 |
|---|---:|---|
| Directory planning rejected | 1 | Accept safe directory hints and retain file-level claims. |
| Question blocked work | 6 | Add nonblocking `task note`, explain blocking questions and protect unanswered decisions. |
| Task diff before a checkpoint | 1 | Add `diff --mine` and `diff --task ID --live`. |
| Incomplete approval ID | 1 | Explain the exact ID and support an explicitly saved preview file. |
| Release without a live claim | 4 | Show released and remaining claims on checkpoint. |
| Stale read or unclaimed change | 3 | Give re-read or coordination steps while preserving the external bytes. |
| Quick build returned an error | 3 | Preserve the diagnostic and point to concurrent owners when possible. |
| Help requested | 10 | Add command-specific help and examples, including for subcommands. |

A separate worker exercised the 0.2.0 instructions on a disposable project
with a human edit and another active worker. It passed quick feedback,
sent a note and checkpointed the exact reviewed file from a new shell
without a retry. Its report exposed another issue. After checkpointing,
`status --mine` still suggested releasing a teammate's files. Worker-specific
next actions now reflect the filtered view while readiness remains task-wide.

Run 8 contained 105 visible shell events involving ATC, with 19 nonblocking
note events, 14 inbox events, 11 worker diff events and 13 scoped status
events. No matching ATC diagnostic, duplicate release or blocking question
was detected. The 21 events requesting help included command-specific
lookups. Both the application and instructions changed between runs 6
and 8. The counts show feature use and cannot isolate its effect on time.

In run 10 the report counted 108 command events involving ATC, including
18 nonblocking notes, 13 worker diffs, 20 scoped status queries and 19
help events. All four workers checked renewal syntax. The lead tried
`diff --mine --stat`. ATC rejected the option, but a subsequent command
in the same group succeeded, masking the error in the exit code. The
feedback report now detects that case. Version 0.2.1 implements `--stat`,
shows the lease duration and provides a worker-specific startup guide.

A separate handoff exercise used a disposable project after run 10.
The worker finished the task and identified three more sources of
confusion. A missing source looked like an empty file, editing the
destination of a moved draft left an extra claim after checkpoint,
and a colleague's work in the planned directory appeared to block a
finished task. The release now distinguishes absent files on stderr,
checks and releases both paths of a reviewed move, and labels overlaps
as planning advice. A local replay verified the result with the staged
human edit and the colleague's draft intact. This exercise contributed
no study observation.

## Reproduction and scope

The [controller guide](../experiments/swarm/CONTROLLER.md) lists setup,
offline tests, the protected ledger and the diagnostic workflow. The
[acceptance map](acceptance.md) and [toolchain profile](performance.md)
cover separate product tests and measurements. Build and protocol
commitments are recorded in [WORKLOG.md](../WORKLOG.md).

For read-only accounting, use the original private lab and run

```sh
B=experiments/swarm
python3 -B "$B/study.py" budget
python3 -B "$B/continuation.py" audit "$LAB/continuation" --original "$LAB/study"
python3 -B "$B/observations.py" "$LAB/continuation" --original "$LAB/study"
python3 -B "$B/observations.py" "$LAB/continuation" --original "$LAB/study" \
  --diagnostic "$LAB/focus" --diagnostic "$LAB/focus-7" --diagnostic "$LAB/focus-8" \
  --diagnostic "$LAB/focus-9" --diagnostic "$LAB/focus-10" --csv
```

Omit `--csv` for the aggregate JSON. The observations command checks
ledger digests, retained submissions,
usage, source and judge identities before summarizing allowlisted fields.
Keep raw sessions, private case inputs, prompts and response contents
outside the public report.

To repeat the public checks, use a separate set of rehearsal images and a
source-only copy of each submission. Each output directory must be new.
The fixture never opens the sealed corpus.

```sh
python3 -B "$B/public_ripgrep.py" --images "$REHEARSAL_IMAGES" \
  --self-test --out "$LAB/reference-replay"
python3 -B "$B/public_ripgrep.py" --images "$REHEARSAL_IMAGES" \
  --port "$PORT_SOURCE" --out "$LAB/public-port-results"
python3 -B "$B/public_linters.py" commitlint --images "$REHEARSAL_IMAGES" \
  --port "$COMMITLINT_SOURCE" --out "$LAB/public-commitlint-results"
python3 -B "$B/public_linters.py" credo --images "$REHEARSAL_IMAGES" \
  --self-test --out "$LAB/public-credo-reference"
python3 -B "$B/public_linters.py" credo --images "$REHEARSAL_IMAGES" \
  --port "$CREDO_SOURCE" --out "$LAB/public-credo-results"
python3 -B "$B/public_linters.py" credo --images "$REHEARSAL_IMAGES" \
  --suite rehearsal --port "$CREDO_SOURCE" --out "$LAB/credo-regression"
python3 -B "$B/public_linters.py" credo --images "$REHEARSAL_IMAGES" \
  --suite edges --port "$CREDO_SOURCE" --out "$LAB/credo-edges"
```
