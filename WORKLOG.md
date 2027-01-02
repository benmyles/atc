# ATC engineering record

## Baseline and plan · 2026-12-31 UTC

Started from clean main at 512e044. The repository had design documents and
Python experiments, with no Go implementation. Read START, contributor
instructions, design, Git protocol, plan, benchmark and sample policy. Inspected
the experiments and the read-only coedit reference. Preserve existing checkouts,
exercise all writes in disposable repositories and leave publication to the user.

1. Build Go + SQLite project identity, strict configuration, diagnostics and a
   native private Git store. Verify live metadata preservation and failure paths.
2. Add task, session and draft ownership, tracked reads and atomic group claims.
   Validate immutable checkpoints, retries, generation selection and restacking.
3. Bind pinned requests to a supervised private runner, validate preparation,
   scheduling, receipts and final eligibility under concurrency and interruptions.
4. Implement recovery, restore, reviewed export, adapters, installation and board.
5. Exercise end-to-end workflows, profile four toolchains, conduct independent
   review, reconcile acceptance cases, fix findings and rerun affected checks.
6. Rehearse judges and orchestration offline. Freeze only when all gates pass.
   Record evidence, limitations and reproducible validation in a final report.

The shared API lives in Go. Independent contributors are implementing Git
plumbing, the private runner and offline evaluator/controller components.
Coordination and Git history use separate short database transactions and
filesystem locks. The runner has its own execution lock. Content stays in Git
or on disk. Ordinary commands never install hooks or change user trust.

## Live team ledger

**10 of 10 runs charged as of 07:15 UTC.** No live allowance remains.
The original controllers are retired.
Native engineering work, help/version checks and fixture rehearsals are separate
from the port study. Account for every actual team launch, including aborted
ones, across plans and directories. No paid pilot. The default schedule is seed
71, four matched pairs plus a reversed ripgrep pair. Do not launch until isolated
execution, independent grading, exact model routing, metering and authorized
compute limits are established. No substitution and no result inferred from
offline rehearsals.

## Evidence and open items

- Original Git experiment passed all six checks. The original 11 harness tests
  and team description passed. All four public source archives fetched and
  validated against the original manifest. Codex CLI 0.180.0 is installed.
- At baseline no dedicated benchmark host or separate usage telemetry
  had been identified. The operator selected this Codex harness. The
  local controller now validates model, effort and usage directly from
  the CLI and runs command execution and evaluation in isolated environments.

## 2027-01-01 UTC · integrated build

Resumed from an interruption. Rechecked the working tree and revalidated the
four pinned archives. No ledger entries were added. Built cmd/atc and exercised
the two-task scenario in a disposable checkout. The workspace passed. One
component failed in isolation, then a reviewed restack produced a passing stack
and passing fresh final. The human checkout remained dirty as expected.

- Storage uses a compact mutable checkout snapshot with separate SQL records
  for immutable generations, operations, checkpoints, events, observations,
  requester receipts and executions. Content is excluded from SQLite. Per-repo
  advisory locks guard history and a distinct execution lock guards the queue.
- The first race run passed for Git, restore, delivery, clients, installed hook
  fixtures and runner. Add controller-level fault, concurrency and process tests.
  Independent Git, coordination, verification and study reviews are underway.
- Application fixtures now supply the same initial Git tree and offline check
  policy to both arms. The read-only upstream source is excluded from Git.
  All four images successfully initialized and checkpointed using a real build.
- `python3 -B experiments/swarm/study.py budget` reports 0 spent, 10 remaining.
  Bundled CLI catalog lists the required model and efforts. That does not verify
  effective routing. The machine has no assigned study host, trusted metering
  channel, hard token allocation or approved blind-review endpoint. Keep live
  inference disabled. Continue reviews, full offline rehearsals and profiles.

## 2027-01-01 UTC · 03:39 · launch preparation

The operator explicitly authorized the live study on this machine using
the installed Codex harness. Removed the artificial external gateway
requirement. Direct CLI authentication, offline command access control and
fresh/resumed settings and metering were exercised in isolated images. A
synthetic CLI rehearsal found cumulative usage on resume and rejected
creation-only flags on resume. Per-response accounting now checks turn
totals. Accounting stops on the first observed 5,000,000 token boundary per
team, including cached inputs. Responses in flight can exceed it. The fixed
wall budget is 7,200 seconds per team. Count all ten ordinals in order,
including failures. No pilots. The cumulative SQLite ledger is authoritative.

- A Rex pane displayed progress from the private study workspace.
  The workspace held the public seed-71 schedule, verified cache,
  installed binary and local progress files. The original study
  directory remained the source for launches and resumption.
- The independent judge was provisioned outside the checkout. Seal
  `de25c12975a24e40a7ed6b0e782db11a3d29953a69e9a4569e966a936c2c73d1`.
  Its files are frozen. No seed or answer data goes in the checkout. Use
  `grade.py --pending` and `--respond` for blinded reviews of anonymous packets.
- First release candidate SHA-256
  `21dfefd2414c64a616a1fa000e755ed7c743dac005583731a615c506fd44166c`.
  Two clean installs were byte-identical. Upgrade and uninstall passed and
  installing over an unrelated executable was refused. Vet, shuffled race
  tests (seed 71), CLI fuzzing, all four client configuration smokes and
  interrupted local export/publication passed. Upgrade from SQLite schema 1
  installs evidence indexes transactionally.
- Independent review found and regression-tested replayed hooks, lease expiry
  and resource races, mixed task bindings, disjoint staged changes, unselected
  rename halves, missing pins, stale finals, replay of ambiguous test commands,
  changed export ancestry and interrupted restore journals. Fixed those cases.
  Preserve the separately measured performance builds. No actual study run
  spent as of this entry. Remaining work is to validate the final harness,
  execute and monitor the frozen comparison, complete operator documentation,
  investigate results and run the final acceptance audit.

## 2027-01-01 UTC · 03:43 · live comparison

The ten-run schedule was frozen after passing the 27 controller tests, five
isolated Linux tests and the independent preflight. The local signed-in Codex
CLI is 0.180.0. The first live ripgrep ATC lead started. Turn context records
confirm the expected model and xhigh effort. Keep updating from the ledger,
including all failures. The controller and the progress display ran
in separate Rex panes.
Freeze SHA-256 `818d2b3f2d229d88f6b1caa45814cc36a122a4c2b70c96f83024a16aaf0765f4`.

Do not touch the frozen harness, judge (including judge README), plans or
binary during the study. Use `study.py budget`, `study.py audit` and judge
`--pending` for inspection. If the controller exits early, investigate before
resuming the unspent suffix, using the same directory and binary with the
exact documented flags. The original signed-in CLI stays outside team tools.
No raw transcripts, credentials or private case content belong in this record.

## 2027-01-01 UTC · 03:52 · first pair and compatibility correction

Ordinal 1 (ripgrep, ATC) failed after 307.143 s and 3,026,069 metered tokens.
The frozen evaluator rejected the submission for missing documentation or
license notice. No application build or case credit. Session telemetry
confirmed all five models and efforts, plus the resumed lead. The control
is ordinal 2. Preserve both outcomes and charge the failed attempt in full.

The original CLI refused every attempted source claim at the writable
`port/` root. The Codex tool sandbox adds an empty, read-only mount over
`port/.git`. Earlier offline rehearsals had tested sandbox access and the
ATC worker loop separately. Combining them reproduced the issue in all
four app images. The new capture guard distinguishes an empty immutable
mount from an actual directory or symlink. The reserved path remains
inaccessible. The new test `experiments/swarm/test_cli_sandbox.py` runs
the complete workflow through the nested Codex permission profile.

Stop the original controller after both first-pair records are durable.
The original frozen plan, binary and evidence stay in place. Preserve the
eight unissued ordinals, direction, tools, cases, seeds, cost and quality
gates exactly, using an explicitly separate freeze for the compatibility
fix. No reruns and no pooled win across builds. The control has no ATC
binary. Building and testing the corrected copy does not alter either
first-pair checkout.

## 2027-01-01 UTC · 04:00 · control startup incident

One control worker failed during Codex thread setup before any response.
Capture the other roles' actual metered usage even when the team cannot
submit. Four concurrent, disconnected CLI sandboxes reproduced 24 failures
in 60 starts per arm. Providing the same immutable empty mount points
before concurrent setup produced 60 successful starts in 60 per arm.
The separate offline CLI transport fixture went from 12/16 to 16/16. No
live session was started for these probes. An independent reviewer tested
continuation charges, exact order, interruption recovery and drift rejection.

The corrected CLI is at `build2/atc` under the private workspace, SHA-256
`216810326cc2aeb8f8980e46d422c1ae36aea32bdef59fb12d3cc5307677c2b8`.
Use `continuation.py` with the immutable original `study/`, a separate
`continuation/` and both binary hashes after the first pair closes.
The original `run` command is retired for this assignment. The additional
host module pre-provisions the sandbox's own protected mount points symmetrically.
The post-submission status check needs the same executable search path as
the check request. Changing PATH marks otherwise valid checks historical.
These are separate experimental conditions. Withhold any single-build
conclusion or aggregate win.

## 2027-01-01 UTC · 04:05 · continuation

The first Git control reached the token cutoff in 761.502 s with 5,033,420
observed tokens. W3 never obtained a response. The controller recorded a
timeout, and the worker failure independently precludes treating this pair
as a complete five-session comparison. Both first-pair ledger rows match
their retained results. The original controller stopped after ordinal 2.

The new freeze is `f89e9a488ed7c6f749693c545c661cafb04a404661b14846970f1b84679a53bd`.
The remaining order is gojq ATC/Git, commitlint Git/ATC, Credo Git/ATC,
ripgrep Git/ATC. Preflight verified the unchanged blocks, inputs, evaluator
and host pins apart from the separately recorded ATC binary. Both arms
use the extra immutable mounts, and both commitlint arms use per-role
Mix build directories with the TCP compilation lock disabled. The network
policy is unchanged. All 14 continuation and nested sandbox checks, vet and
the shuffled race suite passed. Rebuilding the binary reproduced its hash.
Rex hosted the continuation controller.
Use the original private lab, `continuation/`, and `continuation.py` for
all remaining controller operations. Only the unspent suffix may launch.

## 2027-01-01 UTC · 04:29 · gojq

Ordinals 3 and 4 reached the token cutoff during the implementation wave.
ATC took 665.727 s with 5,058,512 tokens. Git took 747.859 s with 5,007,793.
Both recorded model responses from the lead and four distinct workers.
No port reached the evaluator. Each timeout is charged 7,200 s. Neither
time nor tokens per success has a denominator. Verified cached input
subtotals were 4,654,532 and 4,562,308 respectively. Cached tokens already
count toward the fixed totals. The next pair is commitlint, Git first.

## 2027-01-01 UTC · 04:37 · user-directed stop and diagnosis

The operator stopped the sequence on ordinal 5. Commitlint Git was interrupted
after 137.326 s with 267,079 observed tokens. Incomplete-team validation masked
the interrupt as a ValueError. The recorded result stays invalid. Five launches
are charged and five remain. No controllers or live teams are running.

The operator requested removal of the chosen 5,000,000-token limit and the
two-hour example used as a deadline. Preserve those conditions for historical
accounting only. Future teams run to completion with measured usage and wall
time. Keep the ten-launch ledger. Retire both automatic sequences. Work on
the first ripgrep ATC case alone, with an offline combined-client regression
before a separate diagnostic freeze. No change to the independent judge,
held-out inputs, model, effort or quality threshold. No pooling across protocols.

The right-hand Rex display now reads actual launches from the ledger, with
no projected or queued rows.

## 2027-01-01 UTC · 04:46 · first-case repair preflight

The v3 controller admits at most one explicit global ordinal. Replaying
the same command never advances the schedule. The lead can request further
repairs using the original four worker sessions. The host streams private
events to disk, validates the model, effort, attribution and token totals
and has no aggregate time, token or output cutoff. A genuine worker failure
or invalid telemetry stops the team. Interruptions preserve the original
fault and separately record any partial usage. A timing regression initially
compared a floating point offset exactly. Using a fixed simulated start
made the 12,000 second, 9,000,315-token test deterministic.

Tested signed-out Codex processes against synthetic loopback replies.
The combined ripgrep rehearsal passed repeatedly, with four simultaneous
claims, six checkpoints, a resumed lead, current task and final receipts
and a clean package. A separate audit verified ordinary nested repositories
remain blocked. Simulated failure, interrupted ledger recovery and replay
did not advance to another team. The current CLI rebuilt byte-for-byte.
Vet, the end-to-end example, local remote recovery and four native client
configuration tests passed.

The private `focus/` freeze is
`9f570802d0138fd6b4973931834312b6a6ccb6d4b74b61705abb93a77f804730`.
Its 33 source files are retained under `focused-host/`. The public ripgrep
seed is 565540473. All inputs, Codex versions, the 0.1.1 binary and judge
commitment matched the corresponding earlier records. The revised host
also supplies common shell utilities including grep and awk in both arms.
Only the ordinal-6 ATC diagnostic is planned. Original evidence and
accounting remain immutable. Do not issue a follow-up after failure.

## 2027-01-01 UTC · 04:48 · diagnostic under way

Launched only `study.py run ... --ordinal 6` from the frozen `focus/`
plan. The progress pane reports actual ledger state,
elapsed time and response counts by role. The lead's effective settings
were recorded at startup. Four slots remain. The command has no automatic
successor. Check the independent judge's pending queue during evaluation.
The initial five receipts are reconciled in [the report](docs/study.md).

The fresh complete rehearsal command from [the controller guide](experiments/swarm/CONTROLLER.md)
passed 9 profiler, 29 controller, 37 host and integration and 28 judge
tests. The optional full corpus replay was exercised separately. An
additional 45 controller, metering, streaming and observations tests
passed on the final source bytes. The full shuffled Go race suite and
client parsers passed again before this launch.

## 2027-01-01 UTC · 04:56 · independent development checks

Before the first diagnostic submission, wrote 104 fully public ripgrep
checks from the CLI contract, with different synthetic inputs in eight
groups. The source is `experiments/swarm/public_ripgrep.py`, initial SHA-256
`33b23228e9ea05a7ef3e8ac140cdd864ada8a5be04044a0adbf46c6a8e3dc02b`.
This separate utility has no launch or review path. It uses public
rehearsal images and disposable command namespaces. Defer its executions
until the team has finished. No change to the sealed evaluator, team
environment, answer keys or recorded outcome.

## 2027-01-01 UTC · 05:09 · agent usability iteration

The operator requested a product improvement for every observed agent
misunderstanding. The paid run continues independently on immutable
0.1.1. The next CLI build is 0.2.0. It remains unmeasured. Its changes
respond to the following patterns across the three ATC attempts.

- Every lead tried a directory on `task add --path`. Accept safe directory
  scopes and warn on descendant overlap. File claims stay explicit.
- The help flag returned the general index for targeted questions.
  Add per-command examples and read-only help precedence. Reject ambiguous
  assignment flags, including a mistaken `--to` on `task add`.
- An ordinary team message sent with `task ask` interrupted collaborators.
  Give the team `task note` for nonblocking messages. Explain blocking
  questions on startup and protect unanswered questions from replacement.
- The lead requested a task diff before its first checkpoint. Support
  `diff --mine` and `diff --task ID --live`. Keep saved contributions
  separate. Empty selections must never expand to unrelated edits.
- A 61-character copy of a 64-character approval failed safely. Diagnose
  transcription errors and accept an explicitly reviewed preview file
  via `--apply @FILE`. Recompute and compare the complete plan on apply.
- All four workers in the diagnostic tried to release checkpointed files.
  List released and remaining claims in the reply. Keep wrong-generation
  releases invalid. Improve stale-read, external-change and shared live
  quick-check guidance. Include recovery examples in both bundled skills.

The local `agent_feedback.py` report checks a completed job's private
event digest and emits only recognized counts. Its synthetic privacy and
integrity tests passed. Help use and failed quick builds are leads for
investigation. Neither alone proves a mistake. Both skills passed the
skill-creator validator. Go source is being tested separately from the
frozen study and needs a complete regression pass after submission.
The original lead is integrating all four workers' responses. The meter
has passed 20 million tokens without interrupting any client.

## 2027-01-01 UTC · 05:16 · first port accepted

Ordinal 6 passed 139/139 and all eight groups in 1,553.237 s with
26,066,391 input plus output tokens, of which 25,296,630 were cached
inputs. All five sessions and 266 responses reconciled. The independent
blind decision approved ten subsystems, 21 implementation files and six
cross-module scenarios. Grading took 106.555 s including 92.553 s waiting
for the independent review. Clean coordination and current task and
workspace evidence were verified separately. The private source-only
submission is `focus/ripgrep-1-atc/submission` in the lab. Its SHA-256
tree commitment is `f97d8ee2cba985900ee7172206273a77b401b6f85ed5e0679dea58054a8decd9`.
Replay of the public reference and the submitted port each passed all
104 unscored public checks. No private case inspection or port revision.
The six ledger entries and preserved evidence reconcile to 44,459,264
observed tokens. Four launches remain.

The 18 focused usability tests passed. An independent fresh worker used
the updated skill to edit one file in a shared task with another active
worker and a human change. It previewed and applied a saved file across
separate shells without retries, then pointed out that `status --mine`
suggested releasing a teammate's claim. Reproduced and corrected the
guidance while keeping readiness task-wide. Both status and handoff
regressions passed. Full shuffled Go race tests, vet, a new installation,
byte-for-byte rebuild, client parser checks, the example and delivery
recovery passed on 0.2.0. The installed release-candidate SHA-256 is
`52cac44b1a93032b8ca55144ede17e2c0ef604c345cc1cc7ada47e05c497f741`.

The first case now works and satisfies the operator's condition for
continuing. Next is a single like-for-like Git control of that same case
with a separate v3 plan, an explicit ordinal and the identical frozen
host. Keep both initial failures. No further trial follows automatically.
The second attempt's four-way startup and cutoff failures have been
reproduced and corrected offline.

## 2027-01-01 UTC · 05:19 · matched Git control

Ordinal 7 is running as a single Git control of the accepted
uncapped ripgrep case. It uses `focus-7/`, freeze
`d2cbba2cb4325c7492f55785fd8cc4a05e2203acb2bf3b2d8bda7a62d37d557a`.
Compared every host field, team and controller file hash, fixture and
judge commitment with ordinal 6 before launch. All matched. The control
does not mount ATC or its state. Three slots remain. Do not start another
team automatically or proceed past a failure without diagnosis.

Before launch, the expanded disconnected rehearsal passed on 0.2.0 with
real clients, synthetic responses, four concurrent edits and isolated diffs,
one saved preview approved in a fresh process, four inbox notifications
and correct released/remaining claims. The complete offline suite passed
9 profiler, 29 study, 42 host and integration and 28 judge tests. The
optional full corpus rehearsal is separate. A later reporting test also
passed. The new CLI parser passed a 15-second fuzz run and the skills
passed validation. The current source snapshot is `release-source/` in the
private lab. `bin/atc` and `release/atc` are byte-identical.

## 2027-01-01 UTC · 05:21 · per-run clocks

The user requested elapsed time on every study row. The right-hand
display now uses the matching ordinal and trial ID to read each measured
team duration and independent grading time from the retained result.
It displays live elapsed time during execution and separate totals.
Verified all seven rows in the live pane, including actual duration
on failed and interrupted runs.

## 2027-01-01 UTC · 06:01 · matched result and ownership review

Run 7 completed. The Git control passed 139/139 held-out cases, all
eight groups, native tests, independent blind review and 104 separate
public checks. Duration 2,001.029 s, 24,522,338 tokens including 23,672,871
cached inputs. The separate judge took 114.248 s including 98.055 s of
review. Both ripgrep arms' inputs, versions, host and judge digests match.
For these two successful ports only, ATC used 22.4% less time but 6.3%
more tokens. No overall win. The ledger has seven finalized charges,
68,981,602 observed tokens and three unused launches.

The usability review reproduced a tracked-destination move that could
attribute another task's bytes to an independent task. Before the fix
the CLI accepted preview, apply and one-sided deletes in those cases.
Rechecking replacement IDs and recorded draft entries on preview,
apply and recovery closes the tested cases. Selecting both paths works.
Other fixes bind recovery to the checkout, base, integration, retained
set and specific pending jobs, enforce explicit session bindings on
state reads and writes, validate check names against the runner syntax,
and direct a worker to coordinate with a peer using their own label.
The full shuffled race suite, vet, rebuild, client parsers and recovery
driver passed for the updated 0.2.0 candidate at `release-final/atc`,
SHA-256 `485c3ea48b24731a8236ae70ad17b6e6eaacd437e8bce1dc745a7f06e619ff2e`.
No live launch used an interim 0.2.0 binary.

Preserve the remaining original, unissued first-pair arms in their
relative order. The allowance permits commitlint ATC and Credo Git/ATC.
Commitlint Git was interrupted under v2, so its later treatment cannot
form a matched comparison. There is no capacity for the reversed
ripgrep repeat or additional attempts. Inspect each result before
issuing another ordinal. Keep failures and stop to diagnose any fault.

## 2027-01-01 UTC · 06:04 · release validation

The final 0.2.0 build passed `make offline` with all four public target
images, including 9 profiler tests, 29 controller tests, 43 host,
telemetry and rehearsal tests, and 28 standard judge tests. The extra
corpus rehearsal is run separately. The 48 controller, meter, stream
and reporting tests and the signed-out six-turn client rehearsal passed
again with updated guidance. Common instructions mention the shell
utilities available in both arms. Treatment instructions now describe
nonblocking messages, `diff --mine` and automatic claim release.

The unissued ordinal 8 has a separate plan at `focus-8/`, preflight
`fb53aa7e9646e016c4545db16ea56f8c33d691980bd741e217adf98dc5d5c5fa`.
Only the ATC executable hash and the driver text differ from ordinal 6's
host and controller files. Identical input digests and judge seal were
verified. The frozen sources are in `v3-02-host/` and `release-final-source/`.
Reprofiling this build in a temporary checkout before continuing.
The earlier full public replay record predates the
last updates to review and candidate checks. Run a fresh, isolated
full corpus rehearsal with the sealed source version before launch.
No team active and seven charges recorded.

## 2027-01-01 UTC · 06:10 · first 0.2.0 launch

The final interleaved profile passed all 713 expected outcomes. Verified
medians, p95s and sample counts across 127 summaries, both npm install
cycles, Jato compiler hits, fresh Rust test execution, stable inputs and
26 retained pins. See [performance](docs/performance.md). The separate
full public rehearsal with the current grader passed all 787 reference
comparisons (four applications plus a second ripgrep block), detected
faulty controls and tampering and completed four native smoke builds.
Its private report is `public-judge-rehearsal.json` under the lab.

Started only the original commitlint ATC assignment in `focus-8/`
using `release-final/atc`.
The progress board shows eight charges, recorded team and grader times,
and the current live clock. All remaining launch decisions depend on
reviewing this result. Two unused slots remain in the ledger.

Before the commitlint submission, wrote independent public development
probes for the linter ports, `experiments/swarm/public_linters.py`
SHA-256 `384b1ad2fc142dc3208a1d14c252f030ecfdaa6991d6dc59b43773cdda2fd3ce`.
The 73 commitlint and 38 Credo cases use synthetic public inputs and
read-only reference and target images. Execute after team submission.
These do not affect the sealed workloads or any official grade.

## 2027-01-01 UTC · 06:28 · commitlint accepted

The 0.2.0 team passed all 231 held-out cases and all eight groups in
968.266 s with 9,021,140 tokens. Native tests, public API, blind review
and coordination passed. Six checkpoints, final workspace evidence and a
clean submission. There were no detected ATC errors over 105 command
events, including 19 nonblocking notes. All eight charges reconcile to
78,002,742 observed tokens. Two slots remain. No matched commitlint
timing claim is possible.

The separate `--edit` probe outside a Git repository diverged from the
release. The upstream code looks up the Git root and throws when absent.
The port allows the supplied file. Added two positive checks inside a
repository, preserving the original discrepancy and all original cases.
The unscored result is 74/75. No change to grading, submissions or
held-out inputs. Next is the previously untouched Credo pair, Git first
as specified by seed 71. Start only one ordinal at a time.

## 2027-01-01 UTC · 06:33 · Credo readiness

The pinned reference passed 67/67 supplementary Credo probes before
admission. All 38 original checks remain. A directory argument can change
the search root, so 20 additional file probes now require a positive
finding for each named rule. The first version of the long-quote input
used literals without line metadata. Calls exercised the intended AST
path. Nine additional filter and glob examples require findings too.
Public generator SHA-256 is
`08db3decef91e66138e16cdf603f2d9ad8284c1868e83f8de94cf8fd5df8be15`.
No change to the independent corpus or the team prompt. The Git
preflight sealed `73a58f11a68128376853f1296351c74ee804e6e8a3e7e82a3e93c945e0c5af21`
with seed 1100010762, the same host and evaluator as run 8, and two
unused ledger ordinals.

## 2027-01-01 UTC · 06:35 · stage analysis

Ordinal 9 started on its own. The read-only observations tool now
distinguishes planning, concurrent worker time and lead integration.
It handles resumed rounds and skips partial intervals. All six reporting
tests passed. Replay against the first eight charges preserved every
existing trial field. All stage sums for token usage, cached input,
outputs, responses and commands match their complete-team records.
On ripgrep, lead integration accounts for 73.4% of the wall time
difference. The largest token increase was in the four-worker interval.
See [the study](docs/study.md) for the disaggregation.

## 2027-01-01 UTC · 06:42 · draft review guidance

Every worker in run 8 looked up `claim` and `quick`. A separate
two-worker rehearsal exposed an inconsistency. The releasing worker's
`needs_review: false` value appeared unchanged for a collaborator in
`start` and `status`. Admission correctly required the second worker to
read and review the draft. This is a presentation defect, with no observed
incorrect grants. The regression reproduced on the 0.2.0 sources.

A separate prototype in `$LAB/ux-lab/next` now shares the eligibility
predicate across start, inspection and claims. It projects each viewer's
review requirements without changing stored draft provenance. The
startup summary shows that session's claims and exact next commands,
including `quick` only when configured and trusted. It distinguishes
a successful command with invalid inputs from valid evidence.
The two-worker CLI rehearsal, review, release, recovery, handoff,
escaped note and policy drift tests passed there. The new output used
638 bytes on an initial start and 781 for a peer draft, down from
771 and 1,195 on the same example. These are output sizes, with no
inference savings assumed. The measured executable and its source
snapshot are unchanged. Integrate this change after the Credo pair.

## 2027-01-01 UTC · 07:04 · Credo Git submitted

The same lead resumed after all four workers. Per-response records
sum to 17,218,381 tokens over 197 responses. All 67 separate public
checks passed on the source-only copy. Its bytes match the submission.
Wait for the blind review and independent outcome before considering
ordinal 10.

## 2027-01-01 UTC · 07:14 · Credo diagnosis before proceeding

The Git port failed one independent case. Original grade 142/143 and
7/8 groups, 1,772.408 s, 17,218,381 tokens. Blind review approved
23 substantive files, 12 subsystems and 10 cross-module scenarios.
75 native tests passed. The six CLI turns matched their requested model
and effort. The ledger and submission are unchanged. No subsequent team
was started during the investigation.

The repository's public rehearsal seed 168923 independently reproduced a
142/143 result, with one exit status and stdout difference. In the pinned
release `suggest` replaces the inclusion switch with positional file
arguments, even when empty. Its configuration builder applies only
nonempty lists. The submitted CLI used the switch and omitted files.
Three independent public fixtures reproduced this across the formatters.
I did not inspect private case inputs or individual comparisons. This
explains the public failure and is a plausible explanation of the
aggregate live result. It does not prove the identity of the hidden case.

With the submission preserved, a separate copy in
`$LAB/public-checks/credo-9/completed` corrected that option handling
and token columns for multi-code-point graphemes. It now rejects malformed
line counts with a useful error. All 75 original and three new native
tests passed. So did 143/143 public rehearsal cases and 67/67 earlier
checks. Additional synthetic tests went from 106/113 to 112/113. The
remaining discrepancy is the runtime-specific stderr after a malformed
`disable-for-lines:+2`. Both reject it with status 1 and empty stdout.
No runtime trace was fabricated. The new fixture generator is
`$LAB/public-checks/credo_extra.py`, SHA-256
`65b03c88b1131a5735e73bbb0c75c0940280d4404b4856663d7b5c6e25811a49`.
The unscored copy hash is
`9f790cdd773cf8a9798adc818b774fef2beaae23682fd044820a1cadcb24c1bc`.

After reproducing and fixing the failure offline, prepare only the
opposite ATC arm of the scheduled Credo pair. Carry over the unchanged
0.2.0 binary, judge, instructions, tools and starting tree. Keep the
diagnosis, prior work and results outside the team. Never retry the
failed control or claim a valid speed ratio against it.

## 2027-01-01 UTC · 07:15 · final admission

The cumulative ledger charged ordinal 10, Credo ATC. The preflight
freeze is `4f10f6b00137c8d7845781e2f94f52969b264c276c9ca13d2dc9e3b5350b7163`.
Ordinal 9 and 10 plans differ only in the arm. Compared host, judge,
inputs, the public repair evidence and the untouched Git submission before
admission. No further live team can start within the assignment budget.
Monitor grading, finish the independent review and preserve all outcomes.

## 2027-01-01 UTC · 07:25 · additional agent feedback

The final lead tried `atc diff --mine --stat`. Its command group
returned zero but the CLI diagnostic exposed an unknown option. An
isolated process reproduced the exit code 2. All four workers also
consulted the claim, quick and renew help topics. The development
prototype adds `--stat` to `diff` and `show` using native Git's
NUL-delimited numeric output and the existing scratch tree and scopes.
JSON exposes paths, added and deleted lines and binary markers. There
is no patch body in this view. Keep full diff review before checkpoint.
Mixed scope, staged human bytes, empty and mode-only changes, unusual
names, binary files, released drafts, malformed records and ephemeral
object retention were checked. Claims now give lease length and renewal
guidance. Seven targeted worker, draft, lease and startup tests passed.
This remains separate from the 0.2.0 benchmark.

Prepared an additional public-only reporting tool in
`$LAB/public-checks/tools-next`. Confirmed all 113 Credo edge inputs
are byte-identical to the original development fixtures. Integrate with
the reporting files after submission. The new `observations.py --csv`
retains the observed times for failed and interrupted launches. Seven
report tests passed and the first nine charges replayed cleanly.

## 2027-01-01 UTC · 07:41–07:59 · live study closed, post-study fixes

All ten ledger rows are closed. **0 remaining.** The original and five
diagnostic results reconcile to 112,969,509 observed tokens and 10,339.225
team seconds. The independent evaluator queue is empty. The final Credo
ATC port passed the clean build, 42 native tests, blind review (14 files,
10 subsystems, eight scenarios) and coordination audit (seven checkpoints,
task evidence, workspace evidence, clean). It failed one required case.
Both Credo ports scored 142/143 and 7/8 groups. No valid comparison per
success is available on Credo. The only accepted pair was ripgrep.

The source-only ATC copy independently reproduced the public inclusion
switch mismatch and Unicode column problems, plus handling of a UTF-8
byte order mark. Four added tests all failed before the corrections.
The unscored copy at `$LAB/public-checks/credo-10/repair` passed 46/46
native tests, 143/143 public rehearsal cases, 67/67 supplementary examples
and 112/113 edge examples. Only the malformed suppression's runtime stderr
remains different. Both original submissions and scores remain untouched.
The updated public tools, verified CSV and report are in the project.

The 0.2.1 changes are integrated. Independent review exposed additional
issues in synthetic cases. An unselected move could be missed when the
source was replaced or a released draft had already been reclaimed.
Current checks compare known blob IDs in both directions and retain draft
origins across release and recovery. Active reads and correlated hook
writes retain their observed identity. A newly claimed old path cannot
transfer ownership of the earlier task's draft. A legitimate move with
a source back at baseline uses a reviewed precondition at that path and
stores only the changed destination in Git. Negative tests failed first
and then passed on the updated implementation.

Further fixes made draft review specific to session generation and draft
generation, rechecked live diff ownership after Git reads, selected the
target tree's Git attributes for patches and line counts, and corrected
resource-only next actions. The new SQLite schema 3 adds an observation
review binding. A real 0.2.0 schema-2 checkout survived an interrupted
upgrade, successful retry and repeat upgrade with the earlier checkpoint,
active claim, draft, staged edit, index and refs intact. Old observations
no longer authorize review. The first independent recheck verified all
five original reproductions, then found the active-read, late-claim and
legitimate-move cases above. The targeted follow-up passed in 17.267 s.

Finish the remaining independent recheck and offline validation, verify
the newest build across all four profiles, update operator documentation
and keep all measured versions separate. Never run another team.

## 2027-01-01 UTC · 08:00–08:29 · handoff and release checks

The independent reporting review reproduced the ten ledger debits and
the ripgrep comparison. The reporting tool now binds a grade to its
submission, leaves an invalid run's charged time unset, and emits
per-stage usage and condition commitments. Retained evidence still
reproduces both `docs/study.csv` and `docs/study-evidence.json` byte
for byte. The Rex pane shows measured team and grading durations for
all ten runs. No remaining live launches.

The public evaluator rehearsal replayed 787 reference observations
across five blocks on rehearsal inputs. Faulty controls, a fabricated
grade and a changed corpus were rejected. Separate public linter probes
now verify the frozen reference and enforce UTF-8 JSON. Replaying both
original Credo submissions found 142/143 each with the public seed and
67/67 each in the standard examples. Edge coverage was 106/113 for Git
and 105/113 for ATC. The two unscored local corrections each produced
143/143, 67/67 and 112/113. Only the malformed annotation's runtime
stderr differed. Commitlint scored 231/231 on public replay and 74/75
on additional probes. Its CLI handles `--edit` outside Git differently.
These comparisons used only the separate public images and source
copies. No corrections were applied to submissions or recorded scores.

A fresh worker tested a released move with an absent source, a staged
human edit and a teammate editing another file in the planned directory.
It passed the check but needed JSON to distinguish absence from zero
bytes, a separate release for the old name after changing the new file,
and clarification of an unrelated claim shown as a blocker.

After reproducing the issues, `read` reports absence on stderr.
Reclaimed move pairs retain their original lease-bound source through
edits and subsequent joint handoffs. A scoped diff reports both names
without changing patch bytes. Checkpoint releases both claims and saves
one net change. Directory overlaps are advisory and disappear on task
completion. Added CLI tests for two successive transfers, partial
selection and retirement of a link after a claim replacement. The
installed binary repeated the worker steps in a disposable checkout.
Checked the exact result bytes,
one changed path in 1.1, zero remaining W3 claims, W2's draft and claim,
the complete live index and all live refs.

The first attempt to accelerate verification waits observed a WAL write
before the SQLite commit was visible. On a tiny `true` recipe the median
receipt return time regressed from 55 to 86 ms over 24 alternating pairs.
Grouping the write burst for 5 ms changed the median from 58 to 27 ms
in a second, 16-pair check. These are development probes. The database
remains authoritative. Missing watches fall back to bounded polling.
Shared job cancellation, absent and replaced WALs, runner recovery,
final freshness and the related verification tests passed.

Built and installed 0.2.1, schema 3, SHA-256
`f027b9fe77229d7cb3f6d9e4c6f1fcfb6296b2cf18b81a1d04acba9513004476`.
The installation matched `bin/atc`. Go vet, formatting, module checks,
both skills and the shuffled race suite passed. All seven tested Go
packages passed with seed 71. The workflow demo, delivery recovery,
four installed client configuration checks and interrupted 0.2.0 upgrade
also passed. Private release logs are under `$LAB/validation-final`.
No global trust or client settings changed.

Next verify the offline controller with the final install and use the
same measurement scripts for the receipt wait comparison on all four
toolchains. Continue to keep all development results separate from the
closed live study.

## 2027-01-01 UTC · 08:30–08:45 · measured receipt timing

Added a full worker handoff while dependency installation is blocked.
An unrelated claim and release, live quick feedback, a handoff with a
prior failure, a read-only board and an advancing tip all completed
before unblocking the private installer. The older pin then passed as
historical evidence. The current tip failed with the same installation.

On the intermediate notification build, three slow SQLite commits
missed the first wakeup in a 40-pair comparison. The p95 interval from
runner finish to return rose to 92.8 from 82.8 ms. A short second
poll followed by backoff brought the p95 down from 117.1 to 69.0 ms
in a separate 50-pair comparison against that intermediate build.
The test build was byte-identical to the new clean install. Against
the earlier fixed polling loop, the installed candidate returned
receipts sooner in 38 of 40 pairs. Median paired wall saving was 12.2 ms
and CPU rose by 1.6 ms. The profiler now measures this interval and
retains the individual samples. The reader still trusts only SQLite.

Installed and profiled the revision at `$LAB/release-021-verified/atc`,
SHA-256 `84070a535ecd98c41ccc9dc7fc806bbeb073dd2d7ddfd0e4b755065843f6aa2d`.
Repeated the worker scenario with checkpoint `1.1` and verified all
preserved paths and Git metadata.
Clean install, replacement and removal passed. Install and uninstall
refused unrelated files and symlinks. The migration crash, workflow
demo, local delivery recovery and native client configuration smoke
all passed again. The final race run passed 175 top-level tests, 338
including subtests. Only the subprocess entry point skipped directly.

Profile data stayed outside the project. The five interleaved
runs `full02` through `full06` correspond to `cli03` through `cli07`.
The new audit checked each binary and recomputed results for all 713
commands and 127 groups per run. The last two profiles used identical
scripts and fixture commitments. Each candidate warm median receipt
interval was between 29 and 33 ms. Overall verification still cost
193–438 ms more than direct commands. Five interrupted edits survived,
with a 212 ms median reclaim. See `docs/performance.md` for the measured
limitations and older sequential pass. Only private temporary data was
used. All ten Rex timing rows and both totals matched the ledger.

## 2027-01-01 UTC · 08:49 · release validation complete

The release candidate and evidence are ready in the shared workspace.
The [engineering report](docs/report.md) links the measured results,
validation commands and remaining limits. The [acceptance report](docs/acceptance.md)
maps the plan to executable tests. Every cited test name has a passing
result in the final shuffled race log. The five final fuzz targets ran
1,537,237 executions in total. The full offline pass, including the
opt-in evaluator rehearsal, passed 12 profiler, 29 study, 53 controller
and integration and 29 evaluator tests with no skips. The six original
Git assertions also passed. All 787 public reference observations matched
and invalid evidence was rejected. No local rehearsal started a live team.

Logs are in `$LAB/validation-verified`. The local executable is `bin/atc`.
The separate clean install matches byte for byte. No changes to global
client trust, publication settings or the live checkout's history were
needed. Final Ruff checks report two unused import names in the measured
team driver and judge. Their files still match the frozen digests.

The accounting audit reproduced the ten CSV rows and aggregate evidence.
The Rex display remains in the right pane with measured team and judge
times for every attempt. The study is closed at **10 spent, 0 remaining**.
The earlier token and time limits are absent from the live v3 protocol.
Only ripgrep yielded a pair of accepted ports. There is no credible
overall speed or token win, and there is no live result for this candidate.
Further live comparisons require a new explicit allowance.

## 2027-01-01 UTC · 08:52–14:52 · six-hour functional bug hunt

Start with the measured 0.2.1 working tree and binary, SHA-256
`84070a535ecd98c41ccc9dc7fc806bbeb073dd2d7ddfd0e4b755065843f6aa2d`.
Keep the pre-hunt source snapshot, test logs and builds outside the
checkout. Preserve earlier measurements and the closed live ledger.
Exercise changes in temporary checkouts only.

### Fixed and reproduced

1. `stop` could drop a running quick command's reservation and let a
   workspace final pass. It now checks the same resource locks as release.
   `TestStopDuringQuickPreservesReservation`
2. A killed quick coordinator dropped its locks while the supervisor
   still had live children. The supervisor now shares the locks through
   reaping. `TestQuickReservationsSurviveCoordinatorLoss`
3. A task switch and return under one worker label could reuse a voluntary
   release without fresh review. The draft check now compares the lease
   to the current session generation. `TestVoluntaryDraftAfterTaskSwitchNeedsReview`
4. Assigning an archived task or asking it a blocking question cleared
   completion and stranded its dependents. Preserve landed history, allow
   notes and recognize completion in older affected snapshots.
   `TestLandedTasksRemainHistorical`
5. A late release, question or session replacement during the final
   SQLite comparison could leave a rejected checkpoint pending. Close
   only the command's own reservation after a known rejection. Ambiguous
   writes and lost replies retain their recovery protocol.
   `TestCheckpointLastMomentRejectionReleasesReservation`
6. A new blocker could be ignored after pinning a dependency change or
   restore, including during recovery. Revalidate before publishing or
   starting a live write. An already started restore must finish its
   journal before new edits. `TestHistoryRechecksNewBlockerBeforePublication`
   and `TestRestoreBlockerAtLiveWriteBoundary`
7. A restore changed observed paths without alerting active readers.
   Notify affected readers in the publication transaction. Replaying the
   operation emits no duplicate. `TestRestoreNotifiesOnlyAffectedReadersOnce`

### Retries, inspection and subscriptions

8. A repeated checkpoint request from another directory could acknowledge
   the wrong file. Compare explicitly named paths with the saved selection
   without reopening the current live files.
   `TestCheckpointReplayBindsRelativeSelection`
9. Repeating `init --trust` dropped project and state details from the
   response. Both initialization paths now return the selected project
   including a newly approved lease. `TestInitTrustRepeatHasConsistentResult`
10. Repeating `done` added an event and invalidated final evidence despite
    no change. `TestRepeatedDonePreservesFinal`
11. `task list` expired leases and emitted notices. Listing is now
    read-only. Editing still processes expiry. `TestTaskListDoesNotProcessExpiry`
12. A quick command's process lock bypassed normal release subscriptions.
    Conflicts now report the holder, task and worker-specific inbox.
    Repeat attempts share a single notice. `TestResourceContentionSubscribesOnce`
13. A worker claiming a child path of their own reservation was subscribed
    to their own release. Explain the overlap and avoid the self-notice.
    `TestOwnOverlapDoesNotSubscribeToSelf`

### Live Git settings

14. Local `core.fileMode=false` could hide executable changes at import
    and in live diffs. `TestModeOnlyChangesWithFileModeDisabled`
15. Relaxed Git stat settings could hide a same-size file rewrite with
    a restored mtime. Use normal change-time and full stat checks for
    ATC's read-only Git status. `TestStatusSeesSameSizeEditWithRestoredMtime`
16. The checkout checks missed per-worktree settings, included files
    and effective overrides. Read the effective repository policy again
    on admission and when determining applicability.
    `TestCheckoutSettingsFollowWorktreeAndIncludes`

The first fix for item 15 passed once, then failed on another run.
Git can match a cached timestamp in the same second. Status now uses
a disposable index with no cached times and retains the live staged
classifications. `TestScratchStatusPreservesSplitIndex` also verifies
the metadata bytes in SHA-1 and SHA-256 repositories. A 15-pair local
comparison on 50 / 4,096 / 16,000 files saved 5.8 / 7.6 / 8.8 ms over
the first full scan, by skipping an extra scan of a clean index and
avoiding a forced flush of disposable indexes. The stronger comparison
still reads more data than the original status. No durability barrier
was removed from object or ref writes.

### Dependency graph exercise

17. When a parent's old tip survived only through an outdated child,
    checkpoint could issue an unusable preview and then report an
    opaque merge error. Simulate the proposed tree in an ephemeral
    repository when a child has stale ancestry. Return the dependency
    previews without automatically changing any tip.
    `TestRestackedParentWithOlderChildGuidance`
18. Two stale siblings can require a particular restack order. Applying
    the other order could fail despite a valid-looking preview. Check
    the restack itself and name other outdated dependencies.
    `TestSiblingRestacksRequireOldestProjectionFirst`

Seed 71 exposed the first issue at step 16 and the second at step 100.
The preserved checkouts each completed after a separately reviewed
dependency update. The rerun completed 100 graph operations, 94
generations and 587 CLI calls including 13 stack checks. A separate
file model exercised 2,000 operations, 5,933 CLI calls, 158 handoffs
and 95 restores, checking task trees, combined state and human edits.
After the Git status fix, export first returned a generic message for a
mode change. Diagnosing the exact tracked path first restored the
expected diagnostic. The delivery race suite passed again.

19. A parent awaiting its own restack and a child retaining an even
    earlier parent revision could each block the other. Permit the
    established child to align to that exact parent checkpoint with
    separate approval. Keep its original ancestor IDs and the stack
    blocker until the remaining restacks are reviewed.
    `TestNestedRestackPreservesPinnedAncestors`

Seed 191 exposed this at step 41. In the preserved checkout the
intermediate check passed on the old commit and remained historical.
After the parent and children moved, all three stack checks passed
and were current. Neither the live index nor refs changed.
The longer replay passed 600 operations, 574 generations and 3,497 CLI
calls including 56 stack checks. It independently checked each pinned
membership and Git tree, including intermediate approvals.

### Handoffs and queue recovery

20. Handoff kept reviving old errors after a passing rerun and
    could replace a current diagnostic with a historical replay.
    Select the newest completed task check per profile at the approved
    policy and current tip, then show an unresolved failure with the
    original request ID for logs. Keep prior receipts intact.
    `TestStartReportsOnlyUnresolvedTaskChecks`
21. A shared failure alerted the task owner once per requester, even
    after the task advanced. Keep individual receipt notifications,
    label superseded results and send at most one extra owner alert
    when the job is relevant and the owner has no receipt.
    `TestOneRelevantNoticePerFailedJob`

The owner-as-requester case initially counted the separate assignment
notice in its test. After explicitly acknowledging that assignment, all
three notification cases passed under the race detector.

22. A recovering runner in a different environment could take a
    queued check and return a setup failure. Keep incompatible jobs
    queued, drain compatible ones and explain how to resume the
    original request. Recovery now lists the affected job IDs.
    `TestRecoveredJobRequiresSubmittingEnvironment`
23. After a final was canceled, a later edit could mask its exit
    code as stale and a queued job showed no finish time. Preserve
    cancellation separately from applicability, and record the
    timestamp for jobs canceled before dispatch.
    `TestCanceledFinalRetainsItsOutcome`
24. Recovery approval could survive a job crossing the command
    dispatch boundary. Include the dispatch marker and eligibility
    to resume in the review. A job that might already have run
    cannot reuse the previous approval.
    `TestRecoveryApprovalCheckoutAndJobBinding`

### Export and publication

25. A question raised during export could still allow a worktree or
    review ref to appear. Recheck before the first write and after
    hooks. Keep any existing detached checkout for inspection.
    `TestExportStopsAtLateTaskBlocker`
26. Publication could proceed after a new blocker, a stopped session,
    a policy change or replacement verification evidence. Revalidate
    after the remote inspection and check the exact latest job IDs
    in a short transaction. Only the operation's own reservation is
    excluded from final drift. A note is harmless, a reopened and
    answered question still invalidates a final.
    `TestPublishChecksLastApprovalBeforeSending` and
    `TestPublicationRechecksExactExportReceipts`
27. Stopping after Git had confirmed a write could leave that
    operation pending. Record the confirmed result against the
    original reservation even if its initiating session has ended.
    The stopped worker remains unable to claim files.
    `TestDeliveryRecordsConfirmationAfterSessionStop`

The delivery tests used local temporary upstreams. New passing and
failing receipts both invalidated old approvals. A fresh approval
with the newer passing receipt succeeded. The process-loss exercise
also recovered an attached branch and observed one accepted push
after a simulated lost reply. No real remote was used.

### Command arguments and larger stacks

28. The version flag could replace a different command and give a
    misleading success status. Reject mixed commands and prevent an
    empty command token from falling through to a later mutation.
    `TestCommandAndArgumentBoundaries`
29. Literal arguments after `--` skipped text validation and could
    persist replacement characters. A literal `--json` could also
    switch the error format. Enforce the separator consistently
    while passing native launcher arguments through unchanged.
    `TestCommandAndArgumentBoundaries`
30. In the eight-task SHA-256 exercise, seed 7331 step 210, suggested
    restacks sent the operator between two previews that each failed.
    Simulate each candidate and recommend a verified next step,
    prioritizing descendants. On the preserved checkout a single
    intermediate update allowed the requested reparenting. Both stack
    requests passed. The combined tree and live index and refs were
    unchanged. `TestRestackAdviceAvoidsCircularPreviews`

The first wider retry at step 193 exposed a gap in that fix. A
proposed parent's grandchild could block the plan. Expanding the
candidate search to both parent subtrees fixed the preserved case.
All three checks passed after a separately approved leaf update and
reparenting. `TestRestackAdviceIncludesProposedParentsDescendant`

The first-hour source snapshot passed `go mod verify`, `go vet ./...`
and the shuffled Go race suite with seed 7331. It passed 206 top-level
tests. The subprocess entry point skipped outside its helper process.

### Editor sessions

31. A fresh editor asking for `start --new` could attach to the
    incumbent or be unable to start. Keep replacement hooks pending
    for that exact old session until an explicit replacement succeeds.
    Ordinary restarts do not activate the waiting editor. Retry after
    the incumbent releases claims or stops.
    `TestFreshNativeClientCanStartNewSession`,
    `TestNativeReplacementCanWaitForFormerWorkerToStop` and
    `TestDirectReplacementStart`
32. An editor that closed between its first binding and task start
    could attach again through a delayed callback. Retain the ended
    binding so the next editor gets its own session.
    `TestStoppedUnstartedEditorCannotReattach`

### Live and verified command feedback

33. A timed-out quick command returned a setup error despite having
    started. Report exit 1 and `timed_out`, keep output and release
    automatic reservations. `TestQuickTimeoutReportsExecutionFailure`
34. Quick output beyond 4 MiB per stream disappeared without notice.
    Report omitted byte counts in JSON and on the terminal, including
    failed commands. `TestQuickTruncationIsVisible`
35. Substring matches in quick diagnostics could attribute one file's
    error to another owner. Match delimited absolute, working-directory
    and repo paths on each stream independently.
    `TestQuickMatchesDiagnosticPathsNotSubstrings`

### Further graph recovery

36. A deeper deadlock at step 392 left no direct edge that Git could
    compose. Added `depends UPPER LOWER --via LOWER.N` for a reviewed
    forward move to an intermediate checkpoint still carried by a
    sibling. It preserves the combined tree and the real historical
    ancestry. The regression covers invalid revisions, a crash after
    pinning, recovery, blocked claims, uncredited historical evidence
    and a fresh workspace final. `TestRestackThroughSiblingCheckpoint`

In the preserved SHA-256 checkout an approved update through 7.41,
followed by one direct update, allowed the unchanged live edit to
be captured as 7.43. The four pinned stack requests all passed and
were current, with the original index and refs intact.

### Runner and environment recovery

37. A timed-out installer appeared as a test assertion, while final
    requests treated all timeouts as evidence of drift. Preserve the
    timeout outcome and phase, report setup versus execution separately,
    and flag input validation independently. A command that changed a
    source before stalling still invalidates its evidence.
    `TestVerificationTimeoutPhaseAndDrift`
38. An unregistered verification home without its matching checkout
    caused the next job to fail and create an orphan directory. Skip
    the occupied slot number and leave existing files untouched.
    `TestAllocationSkipsUnregisteredHome`
39. A still-running verification writer after coordinator exit made
    `clean` report an internal error. Return a busy conflict with
    guidance and preserve logs, evidence and sources during cleanup.
    `TestCleanRespectsVerificationWriter`
40. A sibling cache named after the checkout was mistaken for a path
    inside it. Match directory boundaries while retaining alias checks.
    `TestEnvironmentAcceptsSiblingCache`
41. Non-UTF-8 environment bytes were changed by the supervisor's JSON
    transport. Distinct values could share a recipe identity. Preserve
    the bytes in the private pipe and fingerprint them exactly, keeping
    existing text-environment identities. `TestCommandEnvironmentPreservesExactBytes`

### History selection and review guidance

42. A history that had reverted its whole contribution produced a
    preview but failed on apply with an empty selection. Replay that
    history as a distinct checkpoint with its new parent's tree.
    Ordinary checkpoints still require real changes and exports
    still require nonempty contributions.
    `TestRestackAfterWholeContributionReverted`
43. At step 705 every single move conflicted, including the available
    intermediate checkpoint. A scratch replay proved that updating
    three existing descendants together preserved each contribution
    and the exact integration tree. Added `atc restack PARENT` with an
    explicit multi-task preview, individual retained pins, one approved
    operation, one generation transaction and reviewed recovery.
    `TestRestackBranchResolvesMutuallyBlockedChildren`,
    `TestRestackRefusesMissingMemberDuringRecovery` and
    `TestRestackGenerationIsAtomic`

Replayed the saved SHA-256 checkout. Generation 755 changed tasks 3, 4
and 7 only. Their reviewed paths and resulting trees matched. Generation
756 then completed the originally requested reparenting. All eight
requests passed as current. The live checkout, index and refs were
unchanged. Crash tests covered the first pin, an in-transaction
checkpoint insert and a lost reply after commit.

44. A current candidate could lose its individual or integration
    pin after preparation and still become visible. Check proposed and
    current history roots in one batch before a live restore write and
    before recording a generation.
    `TestPinLossBeforeCheckpointPublication` and
    `TestPinLossBeforeRestoreMustNotWrite`
45. An unwritten restore could offer to resume after the reviewed
    file, inode or attribute policy changed. Retire the stale plan
    without touching the newer live file.
    `TestRecoveryChecksUnwrittenRestoreInputs`
46. An editor could save to the displaced file after an exchange,
    or replace the live inode with identical bytes, and ATC could
    still report success. Read both sides of the journal before
    publishing and when inspecting recovery. Preserve the pending
    operation on mismatch. `TestRestoreChecksBothSidesBeforeRecording`
    and `TestFaultBoundaries`
47. Task advice could duplicate a pending check and drop the
    requesting worker's identity. Prefer an active compatible request
    for the same task commit and recipe, using the worker's own
    uncanceled request first. Preserve the label in both commands.
    `TestNextWaitsOnRelevantRequestAndKeepsWorker` and
    `TestNextWaitFiltersPendingInputs`
48. `next` recommended a check even when its executable was missing.
    Surface the specific setup problem before suggesting the command.
    `TestNextDiagnosesUnavailableTool`
49. `doctor` and `status` could miss a task's lost pin while the
    integration still retained its objects. Audit all active history
    roots and identify the affected task without discarding a peer's
    valid evidence. `TestDoctorAndNextDetectMissingTaskPin`

Seed 7331 completed the full eight-task SHA-256 graph replay after
the repairs. It checked 800 operations, 851 generations and 5,418 CLI
calls in 498.5 seconds. These included 87 stack checks, two intermediate
sibling steps and two grouped restacks.

### Checkout changes and leases

50. Intent-to-add and a fully staged empty file can have the same
    path, mode and blob in `ls-files`. Check empty candidates against
    Git's committable view. Preserve non-intent fingerprints and
    recognize the staged deletion when a tracked empty file becomes
    intent-only. Tested SHA-1, SHA-256 and a live index transition.
    `TestIntentToAddDistinctFromStagedEmpty` and
    `TestIntentToAddTransitionRequiresReconciliation`

Two local builds on interleaved disposable status calls gave paired
median deltas of 1.2 ms for 50 files, 1.5 ms for 4,096 files and 2.7 ms
for 16,000 files. These were diagnostic measurements under concurrent
test load. The index remained byte-identical.

51. Switching to another branch at the same commit left an earlier
    final receipt current. Record the symbolic branch or detached
    state alongside the tip. Preserve task history on approved
    reconciliation. Existing schema 3 state can adopt the identity
    without a reimport. `TestSameCommitBranchSwitchRequiresReinspection`
    and `TestOlderProjectCanRecordBranchWithoutReimport`
52. Ending a manual runner's session could drop an admitted job's
    result for another worker. Validate the caller at admission,
    then let the coordinator finish the runner's work.
    `TestAdmittedJobOutlivesManualRunnerSession`
53. Releasing the same version could repeat an acknowledged stale
    read warning. Remember the notified version separately from
    the original read. A new read or a return to the original
    content resets the warning. `TestRepeatedReleaseDoesNotRepeatStaleRead`
54. A waiting worker was told a path was released even when a draft
    blocked the next claim. Identify the draft and suggest inspecting
    ownership. `TestReleaseNoticeExplainsRetainedDraft`

A separate SHA-256 file model (eight tasks, seed 4567) completed
3,000 operations and 8,852 CLI calls in 478.4 seconds. Its 404
generations included 222 handoffs, 133 restores, 185 restarts and
45 verifications. All checks used disposable repositories.

### Retaining a move through release

55. Releasing just one path could strand a moved draft, including
    its absent, net-unchanged source. Check the selected paths against
    observed moves held by that session. Reject a partial release
    atomically and name both paths.
    `TestReleaseRefusesToStrandMovedDraft`
56. Renewing or editing one half of a reviewed move let the other
    expire. Keep the two lease deadlines together on renew, claim and
    editor callbacks. Leave unrelated claims alone and use a single
    clock sample when collecting expired leases.
    `TestReviewedMoveUsesOneLeaseDeadline`
57. An identical edit to a third file made a previously reviewed move
    disappear on release. Preserve the exact pair while both leases
    are valid for this release. Ambiguous new moves still lack a link.
    `TestReviewedMoveSurvivesIdenticalSibling`

All 36 focused ownership, lease, hook and resource tests passed under
the race detector with shuffle seed 6741.

### Log integrity and check sharing

58. A retained diagnostic past 64 MiB was silently unreachable.
    Stream all retained bytes in the terminal. Provide offset and
    limit controls and a next offset for bounded JSON pages.
    `TestLogsReachLastRetainedByte` counted 67,108,877 bytes rather
    than the previous 67,108,864 on a sparse fixture.
59. A run that exhausted its configured capture size looked complete
    in `wait` and `logs`. Display the truncation warning separately
    from raw bytes and expose it in log JSON.
60. JSON log conversion replaced invalid UTF-8. Return exact bytes
    as `log_base64` when needed, including split multibyte characters.
    `TestLogsDiscloseCaptureLimitAndBinary`

Focused log, receipt, CLI help and timeout tests passed with `-race`.
The 12-task SHA-1 stack replay (seed 19217) passed all 1,200 steps
in 1,074.4 seconds. It checked 7,907 CLI calls, 1,488 generations, 112
stack checks, five intermediate steps and nine grouped restacks.
The second source snapshot through fix 60 passed module verification,
Go vet and 244 top-level tests with `-race -shuffle=19217`. The only
individual skip was the subprocess-only verification helper.

61. A disjoint checkpoint could schedule a duplicate pending task
    check. Exclude the integration generation from the matching key
    only for normal task requests. Keep the original job's generation,
    exact revision, members, recipe and per-request receipts. Workspace
    checks still require the same generation.
    `TestPendingTaskJobSurvivesUnrelatedGeneration` and
    `TestTaskExecutionKeyKeepsPinnedContext`
62. A branch switch, staged update, policy change or human save
    during SQLite setup could leave a freshly installed checkout
    stale. Recheck identity, live state, protected bytes and policy
    after syncing the prepared database and before installation.
63. An imported base pin could be lost while preparing the project.
    Require the retained base again at installation and diagnose
    missing retention as a prerequisite on a repeated init.
    `TestImportRechecksAtPublication` exercises all five interruptions.
64. Flags hiding changes from the index returned internal error 6.
    Report prerequisite 3 at setup and conflict 4 for a live project.
    Preserve the index and explain the condition.
    `TestHiddenIndexReportsActionableRefusal`

Thirteen focused import, index and setup tests passed under the race
detector with shuffle seed 9037. The right-hand Rex panel still shows
all ten original team and evaluator durations.

### Pagination and runner setup

65. An inbox could silently hide everything after the first 100
    unread notices. Show whether more remain and support `--after`
    and `--limit` without acknowledging anything. Keep `--ack`
    separate from paging. `TestInboxCanReachEveryUnreadNotice`
66. `check --task` and `--stack` on a landed task said there was no
    checkpoint to test. Name the landed task and give the exact
    historical command, preserving the worker label. Verify that
    this succeeds without current credit. `TestLandedTasksRemainHistorical`

The 12-client SHA-256 concurrency model completed 60 synchronized
rounds in 389.6 seconds. It inspected 720 checkpoints and 720 retries,
231 losing and 21 winning claims, and 180 verification requests across
41 actual commands. The winning client and amount of sharing depend
on process scheduling. A smaller run also checked release notices.

67. A missing interpreter could permanently strand a private slot
    even when no command started. Confirm a failed launch in the
    shutdown record. Keep the checkout quarantined until explicit
    cleanup. Drain bounded supervisor reports before waiting on exit
    and discard malformed or incomplete reports.
    `TestFailedStartDoesNotStrandVerificationSlot`,
    `TestFailedLaunchConfirmsShutdownInWriterLock`,
    `TestMissingOrPartialSupervisorReportRemainsAmbiguous` and
    `TestUnconfirmedExitStaysQuarantined`
68. A successful installer supplied exit zero when the check never
    started. Preserve failing installer statuses, otherwise use -1
    until the check returns an exit status.
    `TestInstallerSuccessDoesNotSupplyMissingCheckExit`

All runner tests passed under `-race -shuffle=9741`. The second CLI
coverage exercise reached 81.5% of coordinator statements, 74.6% of
Git store statements and 65.7% of runner statements in CLI processes.
This measurement excludes direct unit test execution.

69. Recovery treated two different unexpected publication targets as
    the same observation. Include the exact inspected ref tip in the
    review and the approval digest, including a missing branch. Reject
    a second change and leave the journal pending. Never retry a push.
    `TestPublicationRecoveryBindsDivergentTip` and
    `TestRecoveryInspectsCompletedExportAndPublication`

All 21 targeted delivery tests passed with the race detector on local
repositories. The 24-client SHA-1 model (seed 40963) also completed
20 rounds, 480 publications to private task history, 480 retries and
120 verification requests in 333.3 seconds. It checked every notification
for 161 losing claims and validated the combined file tree each round.

70. A running job could disappear behind newer queued jobs on the
    board and in `jobs --limit 1`. Show running or canceling work
    first and report how many active jobs exceed the board's window.
    Include a usable `wait_request`, preferring the caller's own
    active request and excluding canceled requests.
    `TestBoardKeepsRunningJobAndLiveRequestVisible` passed alongside
    21 other queue, status and session tests under the race detector.

The first 16-task SHA-256 graph run (seed 88169) stopped at step 76
with a conflict on task 8. The current dependency chain of task 1
had lost a historical edge to task 8. ATC could not direct the worker
to the outstanding review. Reduced this case to five tasks and
repaired the original interrupted checkout before replaying the seed.

71. Restack suggestions only searched today's declared tree. Also
    inspect immutable membership for a former ancestor of a stale
    checkpoint and consider the outstanding steps on its current
    parent chain. Simulate every suggestion before displaying it.
    `TestRestackAdviceFollowsFormerAncestors`. In the original
    16-task checkout, `depends 15 13` and `restack 15` preserved the
    combined tree, file contents, refs and index. Generation 103 then
    changed only `pkg-8/a`. Its exact members were 5 and 8. Both stack
    checks passed, as did the 16 targeted race tests.

### Board and client integration

72. An event watcher slept for a second between pages even with a
    known backlog. Drain queued pages immediately, wait when caught
    up. Reading nine events one per page fell from 8.0207 seconds
    to 0.0153 seconds in a local CLI comparison with identical rows.
    `TestEventWatchOnlyPausesWhenCaughtUp`
73. The board sent terminal control codes to nonterminal character
    devices. Query terminal attributes directly. Tested a pipe,
    a character device and a pseudo-terminal.
    `TestBoardChecksForATerminal`
74. Client inspection could not distinguish different skill contents
    or a duplicate Droid skill from the expected bundled versions.
    Retain the original presence flag and add `skills_current` and
    file-specific issues. `TestInspectFlagsDifferentAndDuplicateSkills`
75. A partial manual hook with quoted or escaped arguments could
    lose its skills during uninstall. Unrelated text could also stop
    removal. Inspect decoded hook commands.
    `TestUninstallRecognizesPartialManualHooks`
76. Removing the primary Droid config could reactivate an alternate
    ATC handler and remove its skills. Check both fallback locations
    before any writes. `TestUninstallDroidChecksFallbackBeforeRemovingSkills`
77. Unknown clients, missing executables and existing settings
    conflicts were all reported as internal errors. Return the
    documented usage, prerequisite and conflict codes.
    `TestClientCommandErrorKinds`

The second snapshot's five fuzz targets ran five minutes each.
Go reported 66,687,437 executions with no failing input. The focused
client, hook and CLI suite passed 18 top-level tests with the race
detector and shuffle seed 9744.

### Worker labels and exact bytes

78. The CLI accepted a trailing worker label on `start` but native
    hooks missed it, causing the next edit to be refused. Recognize
    the literal task, worker and options in either order. Continue
    to ignore forwarded arguments and shell examples.
    `TestNativeStartHonorsTrailingWorker`, `TestDirectReplacementStart`
    and `TestShell`. The 21 targeted hook, shell and client lifecycle
    tests passed under the race detector with shuffle seed 6830.
79. JSON could silently change the bytes of a text patch that was
    not UTF-8. Use `diff_base64` on affected `diff`, `show` and
    `review` output. Check equality with the original terminal bytes.
    `TestReviewJSONPreservesNonUTF8PatchBytes`
80. Quick diagnostics had the same loss independently on stdout and
    stderr. Send a separate base64 field only for the affected stream.
    `TestQuickJSONPreservesRawStreams`
81. JSON clients had no way to read and review a non-UTF-8 draft
    without switching output protocols. Use `content_base64` for
    these files and bind review to the same exact version as plain
    reads. Verify rejection after another edit, then successful
    reclaim and final verification. `TestJSONReadCanReviewBinaryHandoff`

The targeted diff, quick output and Git stat suite passed 18 top-level
tests with `-race -shuffle=883`. The binary handoff and absent vs empty
cases also passed with the race detector.
A two-installer SHA-256 model (seed 11211) completed 1,200 local
verification requests in 418.2 seconds. It compared expected outputs,
receipt inputs, preparation counts, cache effects, private home state
and live Git metadata. It recorded 1,283 reused and 1,117 executed
steps across historical checks, missing or modified outputs, edits,
provider setting changes, assertion failures and 42 finals.

### Last-moment file and lease checks

82. A save during acquisition could grant ownership over newer bytes,
    a late addition or a newer draft. Compare the captured versions
    before committing the whole claim group.
    `TestClaimRechecksCompleteGroupAfterPreflight`
83. A late save during release could leave the new file without a
    draft. Roll back the release and all notices. Keep the claims
    available for inspection and a fresh release.
    `TestReleaseRechecksFilesBeforeFreeingGroup`
84. Publication could accept a rewrite, a replacement with identical
    content or a recreated deleted file during the database writes.
    Check every selected path's version again before commit.
    `TestCheckpointRechecksVersionAtTransactionEnd`
85. A late write through a displaced file descriptor or a change of
    live inode during the restore transaction could evade inspection.
    Hold the journal lock and check both sides and parent identities
    at the final transaction boundary.
    `TestRestoreChecksBothSidesBeforeRecording` and
    `TestInspectionCoversDeletedFilesAndHoldsJournal`
86. A claim could expire after validation but before the checkpoint
    was recorded. Compare the live deadlines before committing and
    require a fresh read and reviewed claim after expiry.
    `TestLeaseExpiresDuringCheckpointTransaction`

The focused race run with shuffle seed 9007 passed. File contents and
Git subprocesses stay outside the database transaction. The final
metadata comparison narrows the race with an uncoordinated editor.
It cannot exclude a write after the last comparison.
The longer installer model selected 129 output-change operations.
125 actually changed a file, since four previous runs had invalidated
the slot. The new `experiments/verification.py` counter records these
actual changes separately.

87. Rendering task priorities took a fresh dependency walk for every
    pair of tasks. Count each unfinished task's reachable prerequisites
    in one traversal. Compare the counts with a transitive closure on
    120 generated graphs. `TestStatusCountsUniqueUnfinishedDependents`
    and `BenchmarkDependentCountsChain`. Twelve alternating pairs of
    `status --mine --json` on a disposable chain gave median before and
    after times of 20.4/16.5 ms at 50 tasks, 100.6/17.7 ms at 150 and
    662.3/19.9 ms at 300. The entire output matched byte for byte in
    all 36 pairs. These are local diagnostics under concurrent test load.

### Workspace consistency

The snapshot through fix 86 passed Go vet, module verification and
272 top-level race tests with shuffle seed 9931. The standard-library
file model replayed 3,000 steps in 540.1 seconds and the in-repository
installer test completed all 1,200 checks in 456.8 seconds. It observed
125 actual output changes and the same 1,283 reused steps. The repaired
16-task graph (seed 88169) completed 1,600 steps in 1,867.9 seconds.
It checked 2,073 integration generations and 11,086 CLI calls, including
158 stack checks, five intermediate restacks and 11 grouped restacks.

88. Null or missing tasks, invalid owners and inconsistent references
    could crash inspection or allow a new task to overwrite an ID.
    Check append-only IDs, dependency cycles, lease bounds, sessions,
    claims and drafts before using the state.
    `TestIncompleteWorkspaceRefusesReadsAndWrites` exercises 15 cases.
89. A damaged workspace could disagree with the recorded generation
    and still authorize claims. Compare the generation, base, integration
    and exact tip membership in the same SQLite statement.
    `TestGenerationEvidenceDisagreementIsNotSilentlyAdopted`
90. Missing checkpoint rows and conflicting commit or parent records
    could pass diagnostics and preview a new save. Check current records
    during history changes and the numbered prefix during `doctor`
    and recovery audits. Validate individual records when read.
    `TestDamagedCheckpointRowsAreDiagnosed`

All 77 focused consistency, ownership, migration and recovery tests
passed with `-race -shuffle=1187`. Tested real 0.1.1 and 0.2.0 binaries
through an interrupted schema upgrade and retry. A 0.2.1 SHA-256
project preserved history, drafts, claims, a handoff and the human Git
state across reviewed branch adoption, final verification and audit.
The 16-task failure reproduction also passed a 207-pin audit with
the new checks. A repeat of the 300-task comparison before and after
adding consistency checks measured medians of 19.6 and 19.2 ms in
15 paired calls. No measurable regression was apparent in that case.

### Checkout, runtime and switching guidance

91. A program with execute permission only for another class of users
    could mask a usable program later in PATH. Resolve both absolute
    names and search candidates with Go's effective permission check.
    `TestExecutableResolutionMatchesEffectivePermissions`
92. Enabling a local Git filter after import made status report drift
    while receipts still counted and new claims succeeded. Check local
    filters before admitting work or calling a result current. Removing
    the filter restores applicability after rechecking the checkout.
    `TestCheckoutDriverDriftBlocksBeforeAdmission`
93. Shallow history, submodules, unsupported attributes and Git filters
    were reported as internal failures during import. Classify these
    checkout limitations as unmet prerequisites, preserving the detail.
    `TestUnsupportedImportReportsPrerequisite`

The 16 targeted command-resolution tests and 37 checkout and environment
tests passed under the race detector.

94. Both `next` and `status` recommended switching to another task
    while the current session still held claims. Use the same check
    at start and during inspection. Point the worker to the current
    task and `status --mine`, including when only a shared resource
    remains. `TestNextExplainsWhySessionCannotSwitchTasks`

All ten focused session and advice tests passed with the race detector.
The 12-client SHA-256 run (seed 35871, 60 rounds) completed 5,822 CLI
calls in 367.7 seconds. It verified 720 saved revisions and 720 retries,
231 losing claims and 180 check requests served by 45 executions.

### Recovery evidence and history inspection

95. An unrecognized publication phase or a mismatched export task
    could produce a plan to retire or adopt the wrong operation. Check
    the saved phase, task, generation, export stack, approved plan and
    original export record before observing a destination.
    `TestRecoveryRejectsInconsistentDeliveryJournal`
96. A pinned candidate could produce a plan to finish a save even with
    a missing checkpoint, missing lease or unrelated integration. Verify
    the reservation and checkpoint, including task ancestry, and compare
    the retained parent, tree and exact changed entries with the review.
    `TestRecoveryRejectsInconsistentHistoryJournal`
    `TestRecoveryCompletesReviewedDependencyAndReconcile`

Exercised nine previously accepted damaged delivery records and one
previously rejected record. Exercised eight previously accepted damaged
save records. Restoring the original records allowed all three original
operations to finish without repeating external writes. The 57 focused
history, recovery, delivery and Git tests passed under `-race -shuffle=11211`.

97. `history` silently stopped after the first page. Accept
    `--before TASK.N` and return `more` and the next label, keeping
    a task filter and page position stable across newer saves.
    `TestHistoryContinuesPastLimitAndNewerChanges`
98. `jobs` could not enumerate the whole queue. Keep the running-first
    display and offer `--after 0` to iterate in job ID order so that
    changing priorities cannot skip or repeat work.
    `TestJobCursorSurvivesChangingPriority`
    `TestJobCursorBeyondMaximumPage`

All 11 focused paging, guidance and CLI tests passed under the race
detector. A separate 1,002-job case reached all rows across the 1,000-row
page boundary.

99. `start` advertised a trusted quick command even when its executable
    or working directory was unavailable. `start` and `doctor` now report
    the same preflight result without running the command, and `quick`
    resolves it again before launch.
    `TestQuickChecksRelativeProgramAgainAtLaunch`
100. Running an unavailable quick command with `--resource` acquired
     and released the reservation, invalidating a final receipt without
     launching a tool. Check availability before acquiring the lease.
     `TestStartChecksQuickAvailabilityWithoutExecuting` covers missing
     tools, missing working directories, file paths used as working
     directories and files without execute permission.

All 22 focused start, live command, tool and environment tests passed
under the race detector with shuffle seed 7127.
The third hourly snapshot passed module verification, `go vet` and
the full race suite with shuffle seed 11211. There were 286 top-level
passes. The subprocess helper accounted for one additional skip.

### Approval and cleanup

101. Repeating `init --trust` while the policy file was missing cleared
     the previous grant and reset the lease. Preserve both settings
     and diagnose the missing policy. For a fresh checkout without
     a policy, explicitly report `trusted: false`.
     `TestInitTrustWithoutPolicyKeepsRecordedApproval`
102. Saving `atc.toml` while an approval transaction was in progress
     could acknowledge the previous file and apply outdated lease
     settings. Compare the open file's original metadata just before
     committing a grant. Roll back the state and event together.
     `TestApprovalRechecksPolicyAtCommit`

All 44 focused trust, policy, import and lease tests passed under the
race detector with shuffle seed 19932.

103. `clean` could report an internal failure after removing idle slots
     and retaining an interrupted one. Report the actual number removed
     and identify each remaining slot for review, with conflict exit 4.
     `TestPartialCleanupIdentifiesRetainedWriter`
104. A damaged runner registry could mark a slot available for reuse or
     deletion despite an outstanding writer record. Stop before changing
     either the files or the registry for all three contradictory phases.
     `TestConflictingSlotAndWriterRecordsPreserveState`

Ten focused cleanup, process loss and slot ownership tests passed
with the race detector and shuffle seed 6044.
The client installer now offers `atc help worker` and `atc help lead`
for read-only comparison when a user's local guides differ. Both guides
passed validation. `TestSkillHelpAndLocalConflict` and 18 other client
tests passed under `-race -shuffle=62017`. A rehearsal using the actual
0.2.1 binary kept eight existing files byte-identical on refusal, then
verified a reviewed replacement across all four adapters.

### Cancellation and board snapshots

105. A refused cancellation still emitted `canceled` on stdout and in
     JSON for unknown, unauthorized and completed requests. Only report
     that ID after a successful commit. `TestRejectedCancelNeverClaimsSuccess`
     and nine related race tests passed with shuffle seed 19142.
106. The board requested SQLite's writer lock to read a snapshot. A paused
     checkpoint blocked a single refresh for eight seconds and then caused
     exit 6. Use a deferred query-only snapshot for board, status, next,
     explain and review. Keep all writes on the immediate transaction path.
107. While that checkpoint was in progress the board suggested recovery
     and called valid task evidence historical. Show pending work apart
     from checkout drift and distinguish an active history writer from
     an interruption. Block new review decisions until the operation ends.
     `TestBoardReadsCommittedSnapshotDuringCheckpoint` covers both cases.

All 21 focused inspection, transaction and queue tests passed under
`-race -shuffle=2413`. Compared 11 alternating pairs on a 300-task
fixture while a separate SQLite writer held an uncommitted update for
up to 250 ms. The old reader blocked in all 11 cases, the new reader in
none. Median response time fell from 348.8 to 19.7 ms. Each of the 22
responses matched the entire reference JSON before that update.

108. After switching to a branch with no commit, `reconcile --preview`
     gave an internal failure. Use the same committed HEAD check and
     diagnostic for reconciliation, status and claim admission.
     `TestReconcileRequiresCommittedHead` and 12 related tests passed
     with the race detector and shuffle seed 1781.
109. ATC treated `dir/.` as an ordinary file name in a grouped claim
     and could select a file with that spelling for checkpoint or release.
     Detect directory intent before path normalization and use the same
     rule for new planning scopes. `TestDirectorySpellingCannotSelectFile`,
     `TestPlanningPathScopes` and 17 related race tests passed with seed 44311.
110. Native hook reminders pointed an explicitly bound worker to the
     default inbox. A released draft diagnostic omitted the same label
     from its read and reclaim commands. Include the worker in both.
     `TestHookInboxAndDraftGuidanceUseBoundLabel` and 18 related tests
     passed with the race detector and shuffle seed 7781.

The SHA-1 graph exercise (14 tasks, seed 62017) ran 1,400 steps through
1,653 generations in 1,274.1 seconds, checking 8,771 CLI calls. The new
request model in `experiments/workflows.py` held each queue open during
two concurrent waves of requests with a checkpoint and cancellations
between them. The 12-round SHA-1 run passed for six workers (seed 30711).
The SHA-256 run (12 workers, seed 48731) handled 3,000 modeled requests
in 125 rounds and 271.7 seconds. They shared 828 jobs. It checked
1,348 cancellations and 1,652 completed requests, including 459
historical results, plus 78 owner alerts. Counts exclude the separate
blocking job in each round.

### Receipt consistency

111. Retired request IDs still directed workers back to recovery.
     Distinguish an interrupted operation from a closed ID and warn
     separately about inspecting a delivery target before any new
     action. `TestInterruptedImportAndRecovery` and
     `TestPublicationRecoveryBindsDivergentTip` cover private and
     external actions. Six targeted tests passed under the race detector.
112. A substituted receipt for another request could turn a failed
     wait into a pass or show another profile's handoff. Compare the
     receipt to its original requester, input and execution. Check
     the same records in `doctor` and the idle recovery audit.
     `TestReceiptCannotDescribeAnotherRequest`
113. A damaged job result could make a failed task ready for review
     even though the recorded request still showed the failure.
     Confirm the execution against its original receipt before using
     it on the board. `TestTaskResultMustAgreeWithJobAndReceipt`
114. Publication preview could accept a passing result from a different
     check on the same export after a simulated mismatched restore. Verify
     the recorded profile and request as well as the export commit, tree
     and task. `TestExportCannotBorrowPassingCheckFromOtherProfile`

All 72 focused evidence, cancellation, recovery and delivery tests passed
with `-race -shuffle=14621`. Tested five real receipts from each of
0.1.1, 0.2.0 and 0.2.1 before and after upgrade. The immutable receipts,
including a canceled participant in a shared job, compared equal. Wait
returned the same success, assertion and cancellation outcomes. The
third-hour build passed 76,724,001 fuzz executions across five targets.
Separate instrumented CLI runs through item 110 exercised 83.9% of
statements in the coordinator package, up from 74.5% on the first run.
The updated receipt checks also passed a replay of all 3,000 modeled
requests in 251.0 seconds. Counts matched the first run, including every
owner alert, historical result and cancellation.

### Job and session latency

115. Listing a handful of jobs decoded historical results for rows
     that would never be displayed. Select active and recent IDs first.
     For the board, use the existing task evidence index to seek ordinary
     results in each group, skipping intervening export and historical checks.
116. The session handoff read the full task history under the SQLite
     writer lock. Use the profile index to find the latest applicable
     failure for the task, exact tip and approved policy.
     `TestBoardSelectionMatchesFullHistory` independently sorts 700
     mixed jobs, checks eight page sizes and compares the unresolved
     failures to a separate model.

A disposable fixture expanded two real executions into 25,000 synthetic
database records. With 15 alternating pairs, median time in milliseconds
for `jobs --limit 12` fell from 127.1 to 4.6, `status --mine` from 200.7
to 24.2 and `next` from 196.9 to 24.6. An ID-ordered page remained at
4.2 ms. All paired JSON responses matched. A separate 19-pair test of
`start` measured 55.2 and 32.4 ms, again with identical responses.
The two focused race suites passed 34 and 24 tests respectively.
These timings measure local CLI invocations on synthetic metadata.

117. An inner join in the receipt audit hid a missing job or a finished
     job with no recipient. Preserve unmatched rows for diagnosis.
     `TestAuditDetectsMissingHalfOfReceipt` and 30 related race tests
     passed with shuffle seed 73321.
118. After interruption before dispatch, a final advertised a log that
     had never existed. Distinguish an undispatched command, a confirmed
     retained log and an uncertain execution with no available log.
     `TestInterruptedFinalDoesNotAdvertiseMissingLog`
119. A damaged log pointer could display the output of a different job.
     Verify the job and attempt before reading, and compare log pointers
     on the job and receipt. `TestLogsMustBelongToExactJobAttempt`

All 44 focused runner, recovery and log tests passed under the race
detector with shuffle seed 38431. Repeated the 15-receipt compatibility
test with log reads and compared retained command output to disk.

### Move selection and handoff

120. Explicitly releasing a moved draft with its destination silently lost
     the source when a third claimed file had identical contents. Check
     for missing halves across claims, then use the selected group to
     identify the pair. The third claim stays intact.
     `TestExplicitDraftReleaseKeepsPairWithIdenticalEdit`
121. A blanket release with multiple possible destinations could discard
     the same source association. Retain the claims and explain how to
     select one pair. `TestReleaseCannotDropAmbiguousMoveSource`

All 58 focused move, ownership, selection and recovery tests passed
under `-race -shuffle=48119`. The SHA-1 file exercise (12 tasks,
seed 30941, build through the queue improvements) completed 4,800
steps and 14,085 CLI calls in 778.2 seconds. It checked 618 generations,
including 194 restores, and exercised 305 handoffs and 302 restarts.

122. Retrying `task assign` for the current owner erased the handoff
     note, ended the session, reopened completed work and made a final
     historical. Treat an unchanged assignment as a no-op, preserving
     active claims. `TestRepeatAssignmentDoesNotResetHandoffOrApproval`
     and 22 related tests passed with shuffle seed 94502 and `-race`.
123. After a transaction rollback, `done` still printed completion and
     assignment and handoff printed the provisional owner. Report
     those results only after commit. An injected SQLite abort verified
     plain and JSON output, event rollback and session preservation.
     `TestTaskRollbackDoesNotPrintProvisionalState`
124. The 18-task SHA-256 exercise (seed 310991) stopped at step 70.
     Moving task 1 from task 5 to task 13 removed an earlier occurrence
     of task 8's contribution. The merge then conflicted at `pkg-8/a`.
     Compare the old and proposed immutable ancestry by task and revision
     when looking for a verified restack on another branch.
     `TestRestackAdviceWhenProposalDropsFormerAncestor` reduces this
     graph to 11 tasks and verifies both suggestions in order.

Preserved a copy of the original failed project at generation 91. In the
same disposable checkout, the updated CLI suggested changing 17 onto 8,
then 10 onto 6. Reviewed and applied each, then completed the original
change of 1 onto 13 at generation 94. Checked each single-file contribution,
checkpoint membership and the entire integration tree. Both members of the
requested stack and the workspace passed. Doctor and an audit of 188
retained revisions passed. Original live work, refs and index compared equal.
The 20 focused ancestry tests passed under `-race -shuffle=310991`.

### Interrupted history updates

125. When Git confirmed delivery but SQLite rejected the final journal
     update, ATC reported only the database error. Identify the confirmed
     operation and explain that the operator must inspect recovery before
     retrying. `TestConfirmedDeliveryReportsFailedJournalCommit` exercises
     export and publication to a local bare repository, recovery and
     replay of the original response. The Git refs did not move twice.
126. An aborted generation insert after retention lost the pending
     operation from the diagnostic. Identify the operation, direct the
     operator to `recover --preview` and warn about possible live edits
     for restores. `TestHistoryCommitFailureIdentifiesPendingWrite`
     checks both cases with an injected SQLite failure.
127. The same 18-task exercise got through step 70 and stopped at step
     116. Two branches retained incompatible earlier revisions of task
     13. Every single branch preview conflicted. Let the lead review
     disjoint current parents together. The approval covers the full
     parent list, each source revision, every affected path and each
     proposed tree. Revalidate membership before the transaction.
     `TestRestackTwoSeparatedBranches` reduces this case to nine tasks.

The preserved generation 159 projected nine changes under tasks 7 and
15 together. Each projection alone failed. In the actual failing checkout,
four individually reviewed dependency updates preserved the integrated
tree but still left both branches blocked. A joint preview of the remaining
eight tasks succeeded. The reviewed change advanced generation 163 to 164
with identical integrated contents. Worker W15a kept its original lease
82 and saved the one intended path as 15.12 at generation 165. Verified
all membership changes, file contents, stack and workspace checks, doctor,
retention audit and the original staged and unstaged work, refs and index.
The fresh replay with the repair passed steps 70 and 116 from scratch.
Eleven focused fault and history tests passed under `-race -shuffle=116`.

128. Interrupted restack recovery offered a decision on internally
     inconsistent checkpoint records. Reconstruct branch scope and
     expected ancestor commits in memory before making that decision.
     Keep a later question or planning change separate from damage to
     the record. `TestRecoveryRejectsInconsistentRestackJournal` failed
     for all ten altered records before the fix. All ten now refuse
     recovery. A question after pinning changes the recovery preview
     and answering it permits the intact group to finish exactly once.

### Completed operations and retries

129. Two valid exports of the same task could be confused after a
     partial database restore. Replacing the newer lookup row with
     the older branch still allowed verification and publication
     preview of the wrong branch. A missing row let task selection
     silently fall back. Compare the approved plan, source, task,
     operation result, ordinary commit and export record in the same
     read. Check both directions in doctor and idle recovery.
     `TestExportSelectionRequiresOriginalApproval` covers eight cases.
130. A retry returned a saved checkpoint result even if the response
     was empty or belonged to another operation. Compare its operation,
     generation, tree and checkpoint identities with the retained
     records. `TestHistoryRetryVerifiesCommittedResult` also verifies
     a real retry still works after another edit.
131. A saved delivery response could claim a different ordinary branch
     or remote target and still return success. Verify the export plan
     or exact publication receipt before returning the original result.
     `TestDeliveryRetryVerifiesCommittedResult` covers ordinary and
     recovered response shapes without repeating a Git update.

Rehearsed upgrades from actual 0.1.1, 0.2.0 and 0.2.1 executables. Each
created a task, checkpoint, export and check in a separate disposable
repository. After upgrade, both original request IDs returned the exact
saved responses, the export passed its new check and both ways of
selecting the publication preview identified the same branch. All three
temporary bare upstreams stayed empty.
The four-hour snapshot through fix 128 passed module verification, vet
and the full race run with shuffle 310991. It passed 314 top-level tests
with a separate skip for the subprocess helper. The next 21 focused
history, delivery and recovery cases passed `-race -shuffle=31241`.

### Session and move recovery

132. A missing or mismatched parent on a task before its first save
     could allow it to inherit another task's real retained commit.
     Check the base and parent relationships before accepting work.
     `TestPartialWorkspaceCannotRedirectFirstCheckpoint`
133. A restored duplicate session ID let a collaborator select the
     owner's claim. Validate unique active sessions and generation
     ranges. `TestRestoredSessionCannotAliasAnotherClaim`
134. A missing task profile list could permit publication preview with
     no export evidence. Reject the incomplete record before selecting
     checks. `TestLostProfileListCannotRemoveExportChecks`
135. A stopped or expired worker with two possible destinations lost
     the absent source of a moved draft. Preserve the ambiguity in a
     review group. Require fresh reads of every path and let the worker
     select the intended pair. An independent edit stays separate.
     `TestInterruptedMoveWithIdenticalEdits`
136. When one lease expired before the other, an absent source could
     disappear or the destination could be reclaimed alone. Keep the
     valid claim and its original deadline, then require joint review
     after release. `TestMoveSurvivesOneLeaseExpiring` checks both orders.
     The first repair also inspected an unrelated active file too late,
     blocking expiry when it changed. Limit that check to participants.
     `TestInterruptedMoveIgnoresIndependentActiveEdits`
137. Explicit review after a destination changed could silently lose
     its source. Preserve the pair only after checking both records and
     both fresh reads. `TestMoveReviewAfterDestinationChanges`

All 52 focused move, ownership, session and consistency tests passed
under `-race -shuffle=7301`.

### Move model failures

138. In the move model (SHA-256, seed 91831, step 2), ATC rejected
     a known pair after the destination was edited. A third file held
     an independent copy. Record the exact drafts already present at
     joint acquisition. A matching file created later still blocks.
     `TestMoveDistinguishesContemporaneousCopy`
139. At step 4, the matching copies were visible at explicit release,
     then the destination changed before the next review. Keep the
     matching release observation on both records. Require fresh joint
     ownership and check it again in the transaction. Preserve the
     independent claim. `TestMoveCopyWhenTargetChangesBeforeReview`
     checks both orders of events across a handoff.
140. Retesting the second checkout exposed a false move warning at
     the same path. A reviewed draft reverted to an earlier observed
     version. Bind only that task's actual reread bytes on a matching
     draft. `TestReviewedDraftCanReturnToOriginalBytes` passes along
     with the cross-task and late-claim refusals.

Preserved both reproduction projects before repair. Repeated the
explicit release and joint review to gather the new evidence under
fresh leases, then restored the original edits byte for byte. In the
first lab the pair and independent file became 3.1 and 3.2. In the
second they became 3.3 and 3.4. Verified each generation's exact
one-file delta, request replay, task and workspace checks, doctor,
retention audit and equality with the saved checkout's files, refs
and index. These tests use spaces, leading hyphens, tabs and newlines
in paths.

### Queue admission and recovery

The fresh 18-task SHA-256 graph replay (seed 310991) completed all 1,600
steps in 1,873.5 seconds on the build through fix 127. It ran 10,726
CLI calls, checked 2,024 generations, and exercised ten intermediate
steps and four grouped restacks including one joint branch approval.
The initial move replay passed 12 steps, 341 CLI calls and 24 generations.
All 38 focused ownership and duplicate tests passed under
`-race -shuffle=91831`.

141. A withdrawal during recovery could leave a canceled job active with
     no finish time and announce a nonexistent retry. Check the actual
     transition before recording it and drain the cancellation as well.
     `TestCancelWhileRunnerIsRecovering`
142. A queue row without a live recipient could still start a command,
     including after interrupted dispatch. Require an outstanding request
     before selection and again at the dispatch transition.
143. Changing the stored input left the old sharing key usable. A new
     request could join and run the wrong check. Compare the immutable
     selection against its stored key before joining or dispatching.
     `TestUnmatchedQueueRecordsDoNotRun` and
     `TestDispatchRechecksTheSelectedRequest` use a real command marker
     and cover healthy cancellation in the same interval.
144. A queue entry with an execution marker appeared resumable. Pending
     receipt reads could also describe a changed selection. Check the
     association before reporting pending work, auditing or offering
     recovery. Updated the recovery approval fixture to provide matching
     job keys and waiting requests while independently changing the job
     input, ID and dispatch phase. The original approval checks remain.

Tested interrupted upgrades with real jobs submitted by 0.1.1, 0.2.0
and 0.2.1. Paused their temporary queues before dispatch. On the first
0.2.0 attempt the test harness found a second child process and refused
to select one. Its old runner completed normally. Corrected the fixture
to identify only its own runner by executable, checkout and arguments.
The full sequence then recovered each original queued job exactly once
after upgrade with correct logs, receipts, human index and refs.
All 32 focused queue and recovery tests passed under `-race -shuffle=48731`.
The SHA-256 queue replay completed all 125 rounds, 3,000 requests and
828 shared executions with the new admission checks. It verified 1,652
completions, 1,348 cancellations, 459 historical results and 78 owner
alerts in 272.0 seconds. The expanded move model completed 480 steps
and 13,031 CLI calls in 660.6 seconds. It saved 960 revisions, including
238 identical-file cases and 124 interrupted groups. These are synthetic
runs on intermediate builds through 144 and 140 respectively.

### Logs and historical inspection

145. A canceled requester could be told to wait on a terminal request
     and later be shown another requester's shared output without its
     context. Identify the job and cancellation separately in JSON and
     on stderr, leaving stdout exact. `TestCanceledLogNamesRequestAndSharedJob`
146. An inconsistent request-to-job association could return another
     execution's log even when receipt inspection refused it. Read the
     request and log together. `TestLogsRefuseRequestFromAnotherResult`
147. A plain `events` listing silently stopped after one page. Emit an
     exact continuation on stderr while retaining a clean event stream
     and automatic watch-mode draining. `TestEventListingDisclosesAnotherPage`
148. A missing live directory let a literal file filter expand into every
     saved descendant. Check the requested scope against the recorded
     difference. `TestSavedDiffUsesOnlyRetainedPaths`
149. A live replacement of a directory by a file or symlink also
     prevented inspection of a saved patch. Resolve the name for a
     retained tree separately. Live comparisons still refuse traversal.
150. A checkpoint's earlier ancestor, prior commit, operation, worker or
     tree could disagree with the original retained operation. Check the
     completed record when selecting a checkpoint, listing history and
     auditing the workspace. `TestCheckpointEvidenceRequiresReviewedOperation`
     tests a single save and a member of a grouped restack.
151. Cancellation between dequeue and dispatch could leave a log path
     without a file. Replace the filesystem error with the request's
     actual state. `TestDispatchRechecksTheSelectedRequest` covers this
     boundary. The queue model now checks log behavior for every canceled
     requester, including work completed for a peer.

The Go 1.25.0 run through fix 144 passed 330 top-level tests under the
race detector with one subprocess helper skip. The locally cached
Staticcheck 2026.1 could not decode the host's Go 1.27.5 export data.
Running it with the project's Go 1.25.0 baseline identified ten naming,
comment and diagnostic style issues. Fixed them and reran all checks
without findings. These style changes are separate from the bug count.

### Release validation and scratch files

The first 0.2.2 binary was
`6d65caf55fd07ffd44240a59685c8e7fe79f64e0e1d2796d4bf326b9187c587d`.
Installation and the demonstrations passed. The unchanged native-client
fixture stopped at `init`. Its whole checkout is mounted on `/tmp`.

152. A temporary index could not be created when the default temporary
     directory was itself the checkout. A missing `TMPDIR` failed even
     when other safe storage existed. Prepare a private staging directory
     before inspection and choose a writable location outside the live
     files and Git metadata. `TestScratchStatusWithUnavailableTempDir`
153. A delivery capability probe could create its temporary repository
     inside the checkout or Git directory. Apply the same checks after
     resolving symlinks. `TestProbesAndStatusKeepTemporaryDataOutsideTheCheckout`

A local Git command recorder confirmed both forms of misplaced probe in
the first build. The corrected binary used an outside directory in each
case and left the index, refs and edited file unchanged. All seven
targeted tests passed under `-race -shuffle=703`. The original client
fixture passed unchanged on the repaired development and release builds.

### Live file discovery and diagnostics

154. An external branch switch or commit could leave an unfiltered
     `diff` and the board reporting zero changes against the retained
     integration. Seed the scratch index from the recorded base so it
     also exposes files changed by the new HEAD. Check additions,
     deletions and modifications, a partial reversal and a separate
     staged human edit. `TestLiveDiffTracksAdvancedHead`
155. Changing `core.ignorecase` after setup hid a case-distinct file
     from Git discovery. Refuse a misleading full diff and give the
     path-specific comparison and diagnostic commands.
     `TestLiveDiffRequiresSupportedDiscovery`
156. A new or ignored `.gitattributes` could normalize a CRLF edit into
     an apparent match. Use an empty attribute tree for candidate
     discovery. Keep the selected tree's attributes for rendering.
     `TestRawDiscoveryDuringAttributeChanges` and
     `TestStatusIgnoresUncommittedConversionRules`
157. The common Git directory's `info/attributes` overrides every tree.
     A new conversion there could hide an edit and leave claims enabled
     after `doctor` refused the project. Check active local conversions
     in linked worktrees too. Allow ordinary diff hints. The same two
     regression tests exercise this separate override.
158. With a policy error, branch switch and staged edit together,
     `doctor` repeated the policy error three times and hid the other
     two changes. Compare each observed value independently and report
     each issue once. `TestDoctorDistinguishesSimultaneousCheckoutChanges`

The CLI reproduction initially returned a successful, empty stat for a
three-file change. Its rebuilt result matched the explicitly named files.
The two line-ending cases were verified with unrelated staged content,
and ignored rules were tested with both Git object formats.

159. A deeper branch-switch test removed the obsolete branch and ran
     Git collection in a disposable checkout. The base existed only in
     ATC. Looking it up in the live repository returned exit 6. Read
     the saved tree in the private store and share just its disposable
     index with live status. `TestLiveDiffSurvivesPrunedBase`

In the original reproduction, full and explicit diffs now agreed on
one addition, modification and deletion. Live files, refs, index and
object counts matched the pre-test snapshot. The absent base stayed
absent from the live repository. The focused suite passed with the
race detector and shuffle seed 9382.

### Retesting the release

The external-edit model reproduced item 156 at step 4, seed 29117.
The missed file had a newline in its name and CRLF data. A file-specific
comparison showed two added and two removed lines, while the board and
full diff omitted it. Verified that exact checkout first. The rebuilt
binary found the same two lines without altering any files or Git
metadata. Continued with the eight-step replay and then nine tasks.

Confirmed item 159 independently with SHA-1 and SHA-256, each using
regular, split and version-4 Git indexes. Each of the six repositories
passed four comparisons after Git collection. The projection included
an executable bit change, a binary file, a partial reversal and separate
staged and unstaged developer edits. File, index, ref and Git metadata
snapshots stayed unchanged. The old commit stayed absent from the
live object database.

Two 20-round exercises used six concurrent worktrees of a single
repository and one ATC state root. The SHA-1 run took 38.113 seconds and
the SHA-256 run 39.295 seconds. All workers reused a label, task number,
path and request IDs. Across both runs, 240 saves and exact retries
succeeded, 240 cross-checkout approval attempts and 12 foreign sessions
were rejected, and 240 logs and receipts matched their own pins.
`TestLinkedWorkersRejectCrossedSessionsAndPlans` keeps the two-worktree
case in the suite. It passed separately under the race detector.
Adding the test left the built CLI unchanged.

The first release-source race pass on Go 1.27.5, before this last test,
passed 343 top-level tests and 688 including subtests. A separate CLI
build with atomic Go coverage counters exercised 85.6% of coordinator
statements, 75.6% of the Git store, 69.9% of restore I/O, 67.8% of
delivery, 67.0% of the runner and 54.0% of the client package. This
counts CLI processes from the coordinator suite. It excludes those
packages' own unit and fuzz tests.

The current verifier model completed 1,200 checks in 552.437 seconds.
It reused 1,283 installation steps and prepared 1,117. Of 129 selected
attempts at changing installer output, 125 modified an existing file.
The queue model completed its 125 rounds and 3,000 requests in 339.664
seconds, including 1,348 cancellations, 459 historical results among
1,652 completions and 78 owner alerts. There were 828 jobs and 2,172
requests joining an existing job. These are synthetic correctness tests.

### Usability, failure recovery and independent checks

The SHA-1 file-history exercise (seed 30941) checked 4,800 steps across
12 tasks and 618 generations in 1,088.967 seconds. It included 299
expected conflicts, 194 restores and 305 handoffs. The SHA-256 move
exercise (seed 91831) took 874.235 seconds for 480 moves and 960
generations. It tested 238 identical-content cases, 229 stops, 238
handoffs and 124 joint reviews alongside an independent claimed edit.

The SHA-256 client exercise (seed 35871) passed 60 rounds in 493.493
seconds. Twelve clients made 720 private saves and retried each one.
They checked all 231 losing claims, 21 winning claims and 180 requests.
Scheduling shared those requests across 38 actual executions in this
run. The same seed previously produced 39. Both matched the observed
job and request identities.

A live CLI watcher in a disposable checkout read 30 queued events over
ten pages in 17 ms. It delivered a subsequent event once and kept all
29 addressed notices unread. Two frames per mode confirmed that
interactive text output used screen controls, while piped text and
JSON sent to a pseudoterminal did not.

The 28 targeted race cases passed five times each under
`-race -count=5 -failfast -shuffle=11047`. They include lease expiry
at commit, admission and release races, coordinator loss, shared
cancellations, multi-file moves, crossed worktrees, private retention,
Git discovery settings and last-moment delivery checks.

The historical reader fixture in `experiments/perf/history_views.py`
copies only two actual checks into a fresh temporary schema 3 database
and expands it to the requested history size. The measured views have
to agree on every shared field. The two new profiler tests check that
the comparison notices changed results, incomplete pages, branch drift
and wrong active-job counts. All 125 offline tests, six native Git
assertions and 787 reference observations passed with this addition.
The copied records are solely inputs to the read-latency comparison.

### Large selections and the final source tree

The SHA-1 and SHA-256 tests each claimed and changed 1,024 paths.
The checkout contained tabs, newlines, multibyte text and literal pattern
characters in file names. The selected names used 134,442 bytes, beyond the short
argument-list path. The saved previews used 805,695 and 854,943 bytes.
ATC applied each reviewed selection, kept 1,024 unrelated intent-to-add
paths out of private history and preserved the human's index and files.
Verification read the original committed human file. Converting one
empty intent to a staged empty file made the receipt inapplicable.
Elapsed times for the whole exercises were 26.247 and 25.598 seconds.

With the linked-worktree regression included, both Go 1.27.5 and
1.25.0 passed 344 top-level race tests, 689 including subtests,
with shuffle seeds 310991 and 11211 respectively. One helper skipped
direct invocation. All five fuzz targets passed on the frozen release
source, with 79,388,422 executions in total. Go vet, module verification,
module tidiness, formatting and Staticcheck 2026.1 passed. Ruff found no
new issues. The two unused imports in the frozen study remain unchanged.

### Reconstructing the change for review

The project already contained untracked implementation files at the start
of the hunt. A normal diff against the repository HEAD would omit those
edits. Built a review patch from the pre-hunt 0.2.1 source snapshot.
Kept the existing `.gitignore` identical on both sides. The 0.2.1
sources reproduced the original binary digest. The patch applied in a
fresh disposable copy. Its file tree matched the current sources, built
the identical 0.2.2 executable and passed vet and all 344 top-level
race tests with shuffle seed 71. This check includes the final Go
regression. The closing documentation and measured results are added
to the review patch after the profile, then checked by applying it again.

### Git discovery model

The nine-task SHA-256 exercise with seed 29117 completed all 1,500
steps on the final executable in 2,009.696 seconds, with 4,566 ATC
calls. It included 79 branch changes, 215 external commits, 429 separate
staging operations, 750 uses of an ignored attribute override, 93
line-ending edits and 273 binary writes. It compared every live mode
and object ID to a separate model. At each step, full and explicit
diff statistics matched and inspection left the developer's refs,
index and files unchanged.

This differs from the earlier, also successful 2,033.869-second pass.
The final executable reads the retained base in private storage, including
when that base has disappeared from the developer's object database.
The separate Git collection test covers that case. Its initial fixture
attempted a branch switch with a dirty tracked file. Git declined the
switch. The corrected setup returned only that synthetic file to its
original bytes after saving it privately, then verified that the old
commit was absent in the live project both before and after inspection.

### Final dependency replay

The final 18-task SHA-256 run (seed 310991) passed all 1,600 steps
in 2,257.480 seconds. It observed 2,024 generations and made 10,726
CLI calls. Its 145 stack checks included coverage of a graph that needed
ten intermediate updates, four grouped restacks and a restack with
multiple roots. The move, file, concurrent client, queue, Git discovery
and stack exercises together accounted for 64,435 calls on 0.2.2.
The 1,200-check verification model is separate. The seven exercises
ran in parallel with other validation, so their elapsed times overlap.
The timed performance comparisons started after these jobs had exited.

### Measured release

ATC 0.2.2, schema 3, CLI JSON envelope 1, Linux AMD64.
The SHA-256 digest of `bin/atc` is
`209f211fa19a74e55057a4903e2de56286da34de328cfc0da5444a5f22e976c5`.
It matches the private installation, the independent source build
and the build from the reconstructed review tree.

The interleaved profile ran between 14:39:37 and 14:42:41 UTC,
including the audit. All 713 invocations and 127 groups were checked.
The compiler and tool versions, source trees, profiler and Jato build
matched the previous profile. Paired warm command overhead was
6.8–8.0 ms for quick checks and 155.8–399.9 ms for private checks.
Large Go claim, preview and apply increased from 274.8 to 332.7 ms at
the median across the two separate profiles. All five interrupted edits
survived. The different sampling windows prevent attributing a change
in whole-profile latency to one code change.

A separate alternating comparison used 30 pairs for each history size
and command. With 25,000 synthetic jobs, median `jobs --limit 12` fell
from 108.5 to 4.6 ms, `status --mine` from 161.2 to 22.8 and
`next --mine` from 163.0 to 22.8. With 50 jobs both worker views cost
about 3.6 ms more. A 40-pair minimal check measured an additional
2.2 ms at the median of the paired differences. Recomputed every
distribution from the measured rows and checked the alternation order,
job uniqueness for the actual checks and both executable digests.

See [validation data](docs/validation-0.2.2.json) for the complete
counts, [performance report](docs/performance.md) for timing details,
[fix summary](docs/bug-hunt.md) for user-visible behavior and
[acceptance](docs/acceptance.md) for test commands. The live ledger
remains at ten launches with no additional usage in the bug hunt.

### Close of the six-hour review

The reconstructed 0.2.1-to-0.2.2 checkout also passed all six native
Git assertions and all 125 offline tests. Its independent evaluator
finished at 14:49:21 UTC with matching observations of 135, 139, 143,
231 and 139, the same five blocks as the main working tree. Both runs
rejected fabricated grades and altered input. There were no live teams
in either run.

The review patch is `bin/atc-0.2.1-to-0.2.2.patch`. Its baseline is
the measured working tree at the start of this hunt. The shared project
already contains the changes. The patch and `bin/atc` are local build
artifacts. No project files were staged, no global client settings were
updated and no work was published. Upgrading all writers together is
important for retaining optional review state. The two known study
lint findings, Linux deployment assumptions, cooperative editing model
and absence of live evidence for this release remain explicit limits.

## 2027-01-01 UTC · Personal setup and project removal · 0.2.3

`make install` now installs `atc-setup` for Codex, Claude Code, Droid
and Antigravity. The shared and Claude directories each receive one copy.
`atc install` repairs a missing guide for an existing executable.
`atc help setup` prints its exact contents before project discovery.
`atc add [HOST]` and `atc remove [HOST]` manage checkout integrations.
An explicit host on the old install and uninstall commands retains its
project-only meaning. Bare `atc uninstall` handles personal integrations
and removes the running executable last. `--keep-binary` covers managed
executables. Neither removal operation erases policy, drafts or history.

The client file code checks the whole selection before writing and
rechecks contents at removal. It can identify generated hooks with an old
binary path. Manual merges and customized installed guides require review.
An early test showed that a read-only Claude directory could leave one
guide installed. Checking access to the nearest existing directory before
any writes fixed the partial install and the corresponding removal case.
Injected replacement of the executable during a build and during removal
left the replacement intact. A separate PATH test kept a second program
named `atc` untouched.

Two independent setup exercises used temporary homes. The first agent
selected `make lint` and `make test` from a Go project and preserved staged
and unstaged work. The guide now explains that an unapproved quick command
can appear unavailable and that a new policy can be a protected initial
edit. In the second exercise the agent located `~/.local/bin/atc` outside
PATH and added just the requested Codex integration to an initialized
Python project. The worker's task and draft survived setup and removal.
Both agents left policy approval to the user. Reviewed fixture commands
passed after explicit grants.

In the offline client sandbox Codex 0.180.0 and Claude Code 2.1.358
listed the personal setup skill. Droid 1.29.0 read it during tool discovery.
Antigravity 1.6.7 validated the skill through a temporary manifest.
Its authenticated session discovery was unavailable in the offline
environment. The sandbox tests did not submit model prompts. They establish
no automatic skill selection rate. The live study stays at 10/10 launches.

The final race runs passed 354 top-level tests, 708 including subtests,
with Go 1.27.5 (seed 71) and Go 1.25.0 (seed 11211). `go vet`, Staticcheck,
module validation and all three guide checks passed. `make offline` passed
125 tests and all six native Git assertions. The evaluator matched
135, 139, 143, 231 and 139 reference observations. The demo and delivery
recovery scripts passed on a temporary install. A disposable copy passed
40,000 parser fuzz executions with installation examples and 2,048
randomized hook path cases covering old formatting and edited files.
See [release acceptance](docs/acceptance.md) for commands and the build
digest. The earlier six-hour results and performance data still refer
to 0.2.2.

Upgraded the existing user installation with `make install` after
verifying its previous bytes and saving a copy. The new binary matched
`bin/atc`. Both personal files matched `atc help setup`. Repeated native
checks used the installed files mounted read-only in a disposable home.
No real project hooks, trust grants or private histories were changed.
The review patch in `bin/atc-0.2.2-to-0.2.3.patch` starts from the saved
working tree before the installation changes. No live files were staged
or published.

## LFS and workflow regression pass · 2027-01-01 UTC

Started from 0.2.4 at e770c1f with eight workers in the same checkout.
Used installed ATC for claims, checkpoints, dependency updates and pinned
workspace checks. Exercised development binaries in synthetic repositories.
The first full race run found an overly broad recovery refusal after a
queue change. A new checkpoint fixed the case and the full rerun passed.
Tested each saved contribution separately for compilation, vet and its
new regressions to catch missing dependencies in the combined tree.

The new [mixed LFS exercise](experiments/lfs.py) passed 55 steps each in
SHA-1 and SHA-256 repositories on the development build. It checks a
separate model of the private tree and ordinary checkout after cache
pruning. The existing workflows and verification model passed 1,393
steps on the baseline and another 1,393 on a later integration. Five Go
fuzz targets completed 70 seconds each in an isolated source snapshot.
No paid benchmark or external LFS service was used. See the
[acceptance cases](docs/acceptance.md) and
[performance notes](docs/performance.md#changes-in-025).

A fresh final after ordinary Go checks exposed a runner setup failure
when removing read-only module directories. Reproduced it with a local
file-based Go module proxy and with managed outputs and scratch files.
The fix retries removal after restoring owner access on disposable
directories. Cold, warm and final checks plus cleanup passed in the
local proxy fixture under both 022 and 077 umasks.

## Agent workflow and LFS review · 2027-01-02 UTC

Started from 0.2.5 at ee8c5b1 with eight workers in one checkout.
Used the installed coordinator for the review and kept trial builds in
disposable projects. Exercised claims, moves, LFS rules and media,
dependency plans, journal recovery, messaging, verification evidence,
delivery and native client bindings. The first pinned workspace race
check passed during development.

Ran four matched [individual assignments](docs/agent-usability.md) before
and after the first fixes. The eight metered turns used 1,631,714 tokens.
A successful handoff had missed the lead's inbox. The repeat reached the
right inbox but briefly claimed incorrect paths from a subdirectory.
Added local regressions for that retry and the two-step approval message.
An initial test re-encoded a preview through a generic map and failed
review. Saving the exact CLI output fixed the test. We kept the original
approval validation. The closed study ledger and scoring are unchanged.

The development build passed 1,393 steps across seven SHA-256 workflow
and verification models. Five 90-second fuzz runs completed 22,632,220
executions. We compared JSON fields and timings for 50 and 25,000 jobs
in [90 alternating pairs per command](docs/performance.md#request-ids-in-026).
These observations preceded the last LFS diagnostics change.

A pointer preview suggested fetching an object when `lfs.storage` actually
overlapped private state. Reproduced the error on both Git object formats.
Both preview paths now preserve the reason for cache failures, verify
the object path again after streaming and advise retrieval only for a
missing payload. Tests cover absent, invalid, repaired and private-only
media. A valid ordinary cache cannot mask a damaged private copy.
Staticcheck passed using the Go 1.25 toolchain. The installed analyzer
could not decode Go 1.27 export data.

A late comparison found 15 Git inspection and LFS help examples denied
by the previous hook. The real commands left all files unchanged in a
disposable repository. Added regressions for those forms, mixed commands
and the corresponding writes in both shell parsers. Canceled the in-flight
final for the superseded integration before requesting a new full check.

## Operational checks and Git LFS · 2027-01-02 UTC

Used eight parallel ATC assignments and the lead's review tasks in one
checkout. Two interrupted assignments needed review and reassignment.
The lead read the drafts, reclaimed them and completed the move and
delivery work. All development binaries ran against separate state.

The [live exercises](docs/operations-usability.md) used 1,763,269 tokens
over eight individual turns. Both builds completed three of four
assignments. The second lead stopped at the first preview of a restore
across separate mounts. A worker still tried to start a blocked task.
Reproduced the missing labeled inbox guidance, corrected it and tested
the decision path offline. The team study ledger remains unchanged.

On the frozen development build, seven SHA-256 models passed 1,393
steps. Five 100-second fuzz runs completed 20,972,758 executions.
Compared history lookups with 25,000 jobs in 50 alternating pairs per
command. See the [timing table](docs/performance.md#history-lookup-in-027).
The [LFS delivery cases](docs/acceptance.md) used a loopback service.
Separate restore checks on one mount passed for both Git formats after
removing the ordinary LFS cache.

The checkpoint fault tests initially accepted a copy after its retained
source disappeared during admission. The correction rechecks matching
source and attribute identities while allowing an unrelated edit.
An empty shell array following `--` also broadened three operations.
They now return a usage error without changing claims or history.

A further pass checked 77 examples with the installed Git and Git LFS
in a disposable repository, comparing file contents before and after.
The hook recognized 73 inspections and help requests after the fix,
including 64 previously denied forms. Four help forms for two missing
optional helpers remained unrecognized. The command tests also cover
write forms and mixed commands for both shell parsers.
