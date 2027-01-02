# Release acceptance and design decisions

ATC targets Linux, local private filesystems, the installed Git executable
and cooperative clients. The [implementation plan](../IMPLEMENTATION_PLAN.md)
gives the original acceptance cases. This document maps the current claims
to executable evidence. The [operator guide](operator.md) describes the
supported interface. The [performance report](performance.md) separates
toolchain measurements from the [live application study](study.md).

The current candidate is 0.2.7, schema 3. It includes post-study changes.
The two live builds that completed ports were 0.1.1 and 0.2.0. The
[per-run data](study.csv) retains failures, partial usage and elapsed time.

## Operations and LFS regressions · 0.2.7

The [operational exercises](operations-usability.md) cover partial saves,
two required profiles, a restore across mounts and an inbox decision.
Run targeted checks for interrupted moves, changed attribute rules,
retained evidence, delivery destinations and installer recovery with
the following commands. The broader race suite remains necessary.

```sh
go test -race -count=1 ./internal/atc -run 'Test(MoveSourceDisappearsInsideTransaction|CheckpointWatchesOnlyRelevantCopySources|NextQuestionBeforeStart|RecoveryRechecksDispatchBeforeReopening|RestoredActiveStatusCannotHideLatestFailure|EmptyExplicit)'
go test -race -count=1 ./internal/gitstore -run 'Test(LFSTreeAttributeBatches|ResolveLFSStorage|LFSStorageImportWithTrailingSlash)'
go test -race -count=1 ./internal/delivery -run 'TestPublish(RejectsReplacedLocalLFSEndpoint|ChecksVersionedLFSEndpointBeforeEachWrite|RejectsRemoteBranchAliases)'
go test -race -count=1 ./internal/runner -run 'Test(WarmInstallerRequiresWorkingDirectory|MissingOrPartialSupervisorReportRemainsAmbiguous|LogProtectionAcrossCommands)'
go test -race -count=1 ./internal/clients -run 'Test(NativeWriteRetainsOriginThroughLFSCleaning|DroidMessageMatchesEquivalentInputs|ManualHookShellSyntax)'
```

The local delivery exercise used a loopback LFS batch service with
both Git object formats. The ten cases covered successful publication
with and without the pre-push hook, refused and partial uploads, and a
rejected ref update after media transfer. It leaves hosted provider
behavior, credentials and lock policies untested.

## Agent guidance and workflow regressions · 0.2.6

The [eight-session report](agent-usability.md) records the separate
Codex observations. Exercise the corresponding behaviors locally with
the following commands. These use synthetic events and local repositories.

```sh
go test -race ./internal/atc -run 'Test(AbsentSubdirectoryRead|SubdirectoryHandoff|SoloNoteDelivery|ClaimExplains|RequestGuidance|CheckpointApprovalGuidance|CheckpointPreviewChecksIntegrationTracking)'
go test -race ./internal/delivery -run 'Test(ExportRejects|PublicationRejects|ExportDoesNotFetch)'
python3 -B experiments/swarm/test_agent_feedback.py -v
```

A mistaken read cannot acknowledge another draft. The explicit preview
must survive a separate call with identical path resolution. A check of
the same commit can have different selectors, request IDs and applicable
evidence. An invalid or historical result must never acquire a current
pass label. Publication must refuse a conflicting branch before media
transfer. Run the complete Go and offline suites below for the remaining
cases, including interrupted history updates, configuration parsing and
native hook callbacks.

## Cross-feature regressions · 0.2.5

Run the following with Python 3.12 or newer, Git LFS and a local build.
Each run uses a temporary repository, its own ATC state and file-only
Git transport.

```sh
make build
python3 -I experiments/lfs.py bin/atc --object-format sha1 --steps 55 --seed 90021
python3 -I experiments/lfs.py bin/atc --object-format sha256 --steps 55 --seed 90022
```

The model starts with a mixture of pointers, expanded files, executable
files and a nested filter override. It removes the disposable live media
cache, then checks Git blob IDs, private payloads, live bytes, file modes,
the original branch tip and the exact index after each checkpoint or
restore. The verification command independently compares expanded bytes
with the selected tree and runs Git diff and Git LFS fsck.

Run `go vet ./...`, `go test -race -count=1 ./...` and `make offline`.
The Go fixtures include interrupted imports and restores, partial SQLite
backups, cross-filter moves, lease expiry during writes, changed tools,
cancellation and delivery through local remotes. Client tests use
synthetic tool events. They cannot establish that an interactive client
has enabled its hooks.

## Git LFS and shell hooks · 0.2.4

Run `go test -race ./internal/gitstore ./internal/atc -run TestLFS`
with Git LFS installed. The CLI fixtures exercise checkpoint and restore
interruptions, draft moves, tracking changes, input mutations, export,
local upload with and without a pre-push hook and a fresh clone. The
storage cases cover both Git object formats, large files, local cache
damage, pointer grammar and rejection of unexpected driver commands.
Run `go test -race ./internal/clients/...` for read-only and mutating
shell commands across the four client adapters.

## Candidate validation · 0.2.3

The Linux AMD64 binary built with Go 1.27.5 has SHA-256
`7cb95c3acc00e763c729d9ef21f11d72a5aaed5eea153123a0b68a7dcf36c2e0`.
The workspace, independent source copy and custom installation produced
identical executables.

The race suite passed 354 top-level tests, 708 including subtests, on
both Go 1.27.5 and Go 1.25.0. The only direct skip was the child-process
entry `TestVerificationHelper`. Both toolchains passed `go vet`.
Staticcheck 2026.1, module verification, formatting, the three bundled
skill validations, the demo and the delivery recovery exercise passed.
The offline suite passed 125 tests plus the native Git assertions.
Its evaluator matched all 787 reference observations across five replay
blocks and rejected both a fabricated grade and an altered corpus.
No new study launches were used.

The installer and CLI tests use disposable homes, local Git repositories
and real copies of the executable. `TestMakeInstallLifecycle` covers
installation, a repeat, a customized guide blocking an update, both
removal routes, a custom destination and unrelated files. The suite also
checks changed executables, symlinks, hard links, nonregular files,
read-only directories, shared guides, custom client directories, moved
binaries and manual hook groups.
`TestProjectAndUserScopes` verifies that project cleanup leaves the personal
setup and private work intact and that uninstall leaves project files alone.

An upgrade exercise started with 0.2.2, all four clients, a private
checkpoint and staged and unstaged human changes. With 0.2.3, `atc upgrade`
reported schema 3 before and after. The task and integration were unchanged
and the workspace check passed.
Removing the eight generated project files left the checkpoint readable.
Personal cleanup removed the guides, a copied standalone hook file and
the executable. The policy, branch pointer, index and human content
remained byte-identical.

An independent agent followed the installed setup skill on a small Go
project. It chose the existing Makefile targets for lint and testing,
prepared `atc.toml` and initialized without approving execution. After
review, the quick and workspace checks passed. The test preserved the
live index and both staged and unstaged edits. A second trial added Codex
to an initialized Python project with `atc` missing from `PATH`. The agent
used the default install path and kept the existing policy, task, draft
and trust state intact. The workspace test passed after review. The
[native client test](clients.md) separately covers discovery and parsing.
These exercises do not measure how often a model automatically selects
the skill in a live conversation.

## Previous candidate validation · 0.2.2

The [six-hour review](bug-hunt.md) covers 159 corrections, from lease and
history races to missing diagnostics. The Linux AMD64 binary built with
Go 1.27.5 has SHA-256
`209f211fa19a74e55057a4903e2de56286da34de328cfc0da5444a5f22e976c5`.
The workspace build, an independent build of the source snapshot and
an installation into a temporary directory matched byte for byte.
Reinstallation and removal preserved unrelated files and symlinks.
The [validation data](validation-0.2.2.json) records test counts, seeds,
durations, workflow actions, profiler results and the executable digest.

The race suite passed 344 top-level tests across seven packages,
689 including subtests, on both Go 1.27.5 and Go 1.25.0.
The one direct skip is `TestVerificationHelper`,
which runs through a child process. The tests named in the bug record
all appear among the passing results. Module verification, a clean
`go mod tidy -diff`, `gofmt`, `go vet` and Staticcheck 2026.1 passed.
Staticcheck ran with the minimum Go 1.25.0 toolchain.

Twenty-eight timing-sensitive tests passed five times each under the
race detector with shuffle seed 11047, including withdrawal at dispatch,
lease expiry during a transaction and late changes during publishing.
The 140 executions are additional runs of cases in the main suite.

Five Go fuzz targets ran for five minutes each with two workers.
All 79,388,422 executions completed without a failing input. These
covered command arguments, native hooks, Git tree records, diff
statistics and relative paths. Execution counts include repeated
inputs. They do not measure the number of unique cases.

All six native Git assertions and 125 offline tests passed on this binary
with Git 2.98.0 and Python 3.15.3. The offline total comprises 14 profiler,
29 study, 53 controller and integration, and 29 evaluator tests. The
full evaluator rehearsal matched 787 observations across five blocks
including both ripgrep blocks. It refused fabricated grades and altered
inputs. These exercises launched no live teams.

The review patch starts at the saved 0.2.1 working tree, which
included untracked implementation files. A separate checkout rebuilt
from that patch produced the same binary. It passed vet, the 344
top-level race tests with seed 71, all 125 offline tests and the same
787 reference comparisons. Subsequent report-only changes were checked
by reconstructing the final file tree and comparing the builds.

The local demo, interrupted export and lost push reply test passed.
The bundled lead and worker guides passed the skill validator.
Codex 0.180.0, Claude Code 2.1.358, Droid 1.29.0 and Antigravity 1.6.7
recognized native configuration in disposable homes. Codex kept all
four hook definitions untrusted. This exercises configuration and local
commands. See [client coverage](clients.md) for the distinction from
an actual conversation with a model.

The upgrade tests used real 0.1.1, 0.2.0 and 0.2.1 executables. An
interrupted migration from each schema 2 build rolled back and then
completed on retry. One queued check from each older version ran once
after recovery. Fifteen historical receipts and logs, prior checkpoint
and export replies, and publication previews were verified. An upgrade
with changed guide files left eight existing files untouched.

Two six-worktree runs used identical task, worker and request identifiers
within each repository. All 240 saves and their exact retries matched.
All 240 crossed approvals and twelve foreign sessions were refused.
The board sent terminal controls only to a text terminal. A running
watcher drained 30 events across ten pages, delivered a subsequent event
once and kept 29 inbox notices pending.

For each Git object format, a selected checkpoint contained 1,024 files
alongside a human's staged and unstaged work and 1,024 intent-to-add
entries. The selected names totaled 134,442 bytes, beyond the short
argument-list path in the tree reader. Saved previews applied exactly.
The task check read the original human file. Changing one empty
intent-to-add entry into a staged file invalidated the receipt.

Ruff 0.14.14 checked the new Python exercises and queue profiler.
The full lint pass still reports the two unused imports listed below
in the frozen study sources. The study implementation, results and
source digests are unchanged.

## Previous candidate validation · 0.2.1

The local install matched `bin/atc` byte for byte. Binary SHA-256 was
`84070a535ecd98c41ccc9dc7fc806bbeb073dd2d7ddfd0e4b755065843f6aa2d`.
Both bundled skills passed validation. The workflow demo, local delivery
recovery and a migration interrupted between schema 2 and 3 passed. The
native clients accepted the generated configuration in disposable homes.
Codex hooks remained untrusted. See [client coverage](clients.md) for
the distinction between settings, simulated callbacks and actual sessions.

Go vet passed. The race detector run passed 175 top-level tests across
seven packages, 338 including subtests. The subprocess-only helper
skips when called directly. Five fuzz targets ran 1,537,237 executions
on the release candidate without a failing input. All six native Git
assertions passed. The full offline run passed 123 tests with no skips.
It covered 12 profiler, 29 study, 53 controller and integration, and 29
evaluator tests. The last count includes the opt-in full evaluator rehearsal. It
replayed 787 reference observations, including a second ripgrep block,
and rejected fabricated evidence and altered inputs. Running the
disconnected Codex rehearsal separately also passed.

Ruff 0.14.14 reported two unused imports in the frozen benchmark files,
`Path` in `codex_team.py` and `Result` in `judge/corpus.py`. These files
retain their measured digests. There were no other Ruff diagnostics.

## Coverage

| Plan | Evidence | Boundary |
|---|---|---|
| 1A and 2A · checkout isolation | `TestLinkedWorkersRejectCrossedSessionsAndPlans` | Identical label, task, path and request ID in two worktrees. Crossed sessions and approvals are refused. Concurrent saves, retries, log contents, check inputs and human files stay local. |
| 1A · live changes across branch switches | `TestLiveDiffTracksAdvancedHead`, `TestLiveDiffSurvivesPrunedBase`, `TestLiveDiffRequiresSupportedDiscovery` and `TestDoctorDistinguishesSimultaneousCheckoutChanges` | Changed branch, simultaneous index and setting drift, private retention after live Git collection, explicit versus aggregate inspection. |
| 1A · discovery settings and temporary storage | `TestRawDiscoveryDuringAttributeChanges`, `TestStatusIgnoresUncommittedConversionRules`, `TestScratchStatusWithUnavailableTempDir` and `TestProbesAndStatusKeepTemporaryDataOutsideTheCheckout` | Ignored conversion rules, shared local attributes, linked worktrees, temporary roots resolving inside a checkout or Git directory. |
| 2A and 3A · ownership at commit time | `TestStopDuringQuickPreservesReservation`, `TestQuickReservationsSurviveCoordinatorLoss` and `TestCheckpointEvidenceRequiresReviewedOperation` | Process loss during a live command and substitutions between saved operation, worker and checkpoint records. |
| 3B · shared jobs and logs | `TestCanceledLogNamesRequestAndSharedJob`, `TestLogsRefuseRequestFromAnotherResult` and `TestDispatchRechecksTheSelectedRequest` | Withdrawal before dispatch, canceled readers of a peer's output and inconsistent links between a request and its job. |
| 4 · delivery at the last writable step | `TestExportStopsAtLateTaskBlocker`, `TestPublishChecksLastApprovalBeforeSending`, `TestPublicationRechecksExactExportReceipts` and `TestDeliveryRecordsConfirmationAfterSessionStop` | Recheck approvals and evidence at the last opportunity. Retain a confirmed write when the initiating session has ended. |
| 1A · discovery and import | `TestDiscoveryAndRedirectedEnvironment`, `TestGitRedirectsLinkedCheckoutAndReusedPath`, `TestInterruptedImportAndRecovery`, `TestLocalCodeNeverRunsOnImport` and `TestTransactionalUpgrade` | Canonical repository and checkout identities, immutable base, byte-identical index, explicit policy approval, restartable initialization and versioned SQLite DDL. |
| 1B · private task history | `TestPrivateHistory`, `TestModesNamesAndSelection`, `TestSameFileContaminationAndConflict`, `TestWholeFileAttributionAndStalePreviews` and `TestConcurrentPreviewPublication` | SHA-1 and SHA-256 Git repositories, exact paths, executable modes, absence, private pins, conflicts, rejected mixed baselines and idempotency. |
| 1C · pinned checks | `TestEndToEndIndependentStackAndHumanIndex`, `TestQueueSharingPinnedExecutionAndPerClientEnvironment`, `TestMutationAndFailedDiagnostic` and `TestLossOfPinDuringCheck` | Independent and combined checks, excluded draft, live advancement, old replay, source mutation, diagnostic preservation and loss of private objects. |
| 2A · identities, reservations and drafts | `TestAtomicClaimRaceReadAndHandoff`, `TestLeaseExpiryResourceAndRecovery`, `TestPathBoundariesAndExactSelection` and `TestClientWorkflow` | Process races, stale reads, overlapping path groups, late hooks, resource reservations, interrupted edits, replacement sessions, protected staged changes and unusual names. |
| 2B · worker loop | Installed client integration tests, `TestQuick`, the executable example and a separate Rex smoke | Handoff with a review requirement, inbox acknowledgment, resumed event sequence, native command invocation and fresh live output during a blocked private check. |
| 2B · agent guidance | `TestHelpAndFlagErrorsNeverWrite`, `TestPlanningPathScopes`, `TestDirectoryPlansWarnButNeverGrantClaims`, `TestTaskNotesBeforeSessions`, `TestTaskQuestionRecoveryAndNotesPreserveFinal` and `TestMineAfterPartialTeamCheckpointAndHandoff` | Directory plans, exact file claims, scoped live diffs, worker-specific next actions and separate nonblocking updates and blocking questions. |
| 2B · resumed work | `TestStartGuidesSharedWorker`, `TestStartPreservesFailureAndEscapesNotes`, `TestUsageOptionsMatchParser`, `TestClaimAndRenewReportLease` and `TestResourceOnlyGuidance` | Startup commands for the selected worker, active claims, policy-aware feedback, validation failures, safe handoff display and generation-bound resource renewal. |
| 2B · inspection | `TestAgentDiffStat`, `TestScopedDiffRejectsOwnershipRace`, `TestAttributeDrivenBinaryDiff`, `TestLiveDiffLeavesDraftsOutOfStore` and `FuzzParseDiffStat` | A forced change of ownership, handoff or integration while reading a live diff discards the response. Renewing the same lease is allowed. Both display modes use target attributes and leave uncommitted bytes out of retained Git objects. |
| 2A · review continuity | `TestSchemaTwoDraftUpgrade`, `TestDraftReviewFollowsClaimant`, `TestDraftNeedsReadAfterEachTransfer` and `TestOldTaskReadCannotApproveHandoff` | Interrupted migrations, legacy content observations, stale sessions and explicit review of identical bytes after transfer. |
| 2B · handoff guidance | `TestReadDistinguishesAbsentAndEmpty`, `TestEditedDraftMoveKeepsItsReviewedSource` and `TestMoveLinkCannotCrossAReplacementLease` | Missing versus empty files, patch output separate from move notices, two successive handoffs with edits, exact checkpoint scope and advisory directory overlaps. |
| 3A · approval files | `TestCLIApplyPreviouslyReviewedFile`, `TestReviewedPlanFileBoundary` and `TestPreviewRejectsAmbiguousOrModifiedInput` | An explicit saved preview can cross shell calls. Check the full plan, current inputs, file ownership, links, duplicate fields, failure metadata and stale approvals. |
| 3A · selection and recovery | `TestMovedBytesOverExistingDestination`, `TestMoveFromDraftOverExistingPath`, `TestMoveAfterPreviewAndDuringRecovery`, `TestRecoveryApprovalCheckoutAndJobBinding` and `TestReplacedSessionCannotOperateOnNewBinding` | Incomplete overwrite moves are rejected at preview, apply and recovery. A saved audit cannot approve another checkout or a different pending job. Explicit stale sessions cannot act on a replacement binding. |
| 3A · checkpoint commands | `TestInterruptedImportAndRecovery`, `TestAbandonStaleCandidate`, `TestRestoreIgnorePolicyAndIncompleteRename` and `TestDisjointStageReinspection` | Crash before and after the SQLite generation switch, ambiguous half-renames, reviewed changes of ancestry, no silent adoption of staged human bytes. |
| 3A · observed draft moves | `TestReplacedSourceCannotHideMove`, `TestReclaimedDraftCannotMoveToAnotherTask`, `TestMovedActiveObservationCannotBeCaptured`, `TestLateClaimCannotAuthorizeEarlierMove` and `TestObservationDuringCheckpointSelection` | Restored or recreated sources, edits observed during active claims and changes to relevant ownership evidence while a pinned checkpoint is being selected. |
| 3A · reviewed source paths | `TestOwnedMoveWithUnchangedDraftSource`, `TestOwnedMoveSourceChangePreventsRecovery`, `TestReleasedMovePairSurvivesHandoff` and `TestReconcileRetiresResolvedOriginsOnly` | A source returning to baseline remains a review precondition. Confirm fresh reads and grouped claims across transfer. Retire old fingerprints only with reviewed reconciliation or matching ownership. |
| 3B · reusable verification | `TestPreparationSwitchAndCorruption`, `TestInterruptedInstallerQuarantine`, `TestInstallerExecutableDependency`, `TestLogAndFilesystemFailure`, `TestOrphanAndTimeout` and `TestRecoverAmbiguousRunner` | A → B → A installs, deleted outputs, stale ignored files, side effects, storage errors, surviving children, canceled request sharing and coordinator interruption. |
| 3B · receipt polling | `TestReceiptWatchFallbackAndReplacement` and `TestWaitPendingCancellationIsPerRequest` | Waiters re-read committed receipts after notifications. Missing or replaced watches leave polling available. Canceling a shared request still permits the original check to finish. |
| 2B and 3B · simultaneous handoff and setup | `TestHandoffDuringBlockedPreparation` | Pause an actual installer. Reserve and release unrelated paths, run live feedback, hand off a draft with a prior failure, inspect an inbox and advance the tip before unblocking. Verify the original pin passes as historical evidence and the newer revision fails using the same prepared output. |
| 3C · applicability and finals | `TestFinalAndHistoricalOutcomes`, `TestWatchedIgnoredInputAndInvalidatingEvidence`, `TestLossOfPinDuringCheck` and `TestOutcomeAndValidationIndependent` | A queued or running claim and release, ignored inputs, policy drift, profile identity, altered verification trees, outdated results and final refusal during outstanding work. |
| 4 · restoration and delivery | `TestInterruptedRestore`, `TestFaultBoundaries`, `TestWriterHoldingOriginal`, `TestReviewedStackAndPin`, `TestOrdinarySSHSigning`, `TestPrePushRaceFailsClosed` and the CLI recovery driver | Before/after live writes, retained displaced originals, precise worktree export, rejecting or source-mutating hooks, signatures, moved targets and ambiguous local and remote replies. Network publication was never used for these tests. |
| 4 · client interfaces | `internal/clients/integration`, `FuzzHook`, `test_cli_sandbox.py` and the [client guide](clients.md) | Generated configurations and synthetic tool payloads, actual client parsers and version commands, actual Codex command permissions, and explicit worker shell commands. These checks establish different levels of client integration. |
| 4 · installation and cleanup | `TestMakeInstallLifecycle`, `TestProjectAndUserScopes`, `TestClientSetupNeedsOnlyCheckout`, `TestUserSkillConflictsAreNonDestructive`, `TestRemoveAfterExecutableMoved` and `TestRemovePreservesReplacement` | Personal and project setup, activation without private state, removal in the right scope and preservation of customized or replaced files. |
| Performance | Seven four-language runs of 713 invocations, 127 groups per run. `experiments/perf/audit.py` recomputes the interleaved results. `history_views.py` and `receipt_wait.py` alternate two local builds. | Cold, warm and concurrent measurements on a shared machine. Application productivity needs separate comparisons. |
| 5 · independent grading | [Controller guide](../experiments/swarm/CONTROLLER.md), [judge guide](../experiments/swarm/judge/README.md) and [study protocol](../BENCHMARK.md) | Known-good and deliberately faulty controls, cumulative debit, matched ordinals, private differential cases, model and usage reconciliation, tamper rejection, preserved failures and independent review. |

## Decisions that affect operation

**One checkout snapshot.** SQLite holds a compact current task, claim and
draft map, and separate rows for historical generations, checkpoints,
observations, operations, jobs, receipts and events. The mutable map is
rewritten only in short coordinator transactions. Git invocations, file
hashing, credential-free policy inspection and project commands run outside
these transactions. A pending operation reserves its affected paths. After
an interrupted operation the journal is authoritative. Existing Git objects
alone cannot advance history.

**Fail closed on ambiguous changes.** ATC uses path entries, including type,
mode and absence. Ordinary selections require the task, integration and clean
claim baseline to agree. A clean textual merge of a foreign whole-file edit
can still copy another task's bytes. The regression suite deliberately
constructs that negative control. Startup fingerprints include pre-existing
untracked files, so a later disappearance can identify a possible unclaimed
rename. Conservative checks may require separating edits.

A move over a tracked file appears as a modification at its destination.
ATC rechecks matching blob IDs on the unselected side during preview,
application and crash recovery. The tests cover both directions, earlier
human changes and released drafts. Ordinary unrelated modifications
remain possible. This protects the reviewed whole-file cases. Arbitrary
rewrites of a moved file cannot be identified reliably from snapshots.

Observed draft content is tracked by blob identifier, original task,
session and lease generation. The coordinator checks both sides of a
possible move before admission and again after building a checkpoint.
The final transaction also compares the observations relevant to that
selection. Reclaimed additions can return to absence when moved. ATC
checks and releases these source paths without adding empty entries
to Git history. Unrelated byte-identical changes can be ambiguous.
The [operator guide](operator.md) explains how to resolve them.

**Sandbox mount points.** During the first live port the actual Codex
command sandbox mounted an empty, read-only `.git` directory at the root of
`port/`. A bare sandbox probe and a separate outer-environment smoke did
not expose the combination. A new regression exercises the full worker
workflow under the actual permission profile. The revised check requires a
distinct, empty, read-only mount. An ordinary empty directory, symlink,
inaccessible marker or repository still stops the operation.

**Execution at a pin.** The queue makes a distinction between admission,
dispatch and a terminal receipt. After a coordinator crash an undispatched
normal request can reopen the original pin. A possibly executed command is
left interrupted for review. No command with ambiguous effects is repeated
automatically. The supervisor's independent writer lock protects surviving
processes. Uncertain slots are quarantined. Identical submissions can share
an execution, and canceling one requester leaves the others intact.

**Applicability is evaluated at read time.** Receipts keep the original
selector, task membership, policy and runtime identity. A current workspace
result and a failing task can coexist. Review readiness requires each named
profile on the relevant task and a ready parent. Final approval is stricter
about live claims, files, coordination events and trusted environment. The
validation method cannot prove absence of arbitrary transient writes or
external side effects.

**Delivery is an operator action.** An export constructs fresh ordinary
commits in a new linked checkout. A second authorization binds a named
remote and expected tip to a reverified export. A lost reply is inspected
against the actual destination. There is no implicit push, PR, landing or
live checkout cleanup.

## Verification commands

Use a fresh lab outside the checkout. The following commands exercise
implementation and offline cases only. They never start a paid team.

```sh
make test
make offline
go mod verify
go mod tidy -diff
gofmt -l cmd internal skills
sh -n scripts/install.sh
sh -n internal/clients/integration/native.sh
python3 -B experiments/perf/test_perf.py -v
python3 -B experiments/swarm/test_meter.py -v
LAB=$(mktemp -d /var/tmp/atc-acceptance.XXXXXXXX)
mkdir "$LAB/home"
env -u CODEX_HOME -u CLAUDE_CONFIG_DIR HOME="$LAB/home" \
  GOCACHE="$(go env GOCACHE)" GOMODCACHE="$(go env GOMODCACHE)" \
  make install GO="$(go env GOROOT)/bin/go" BINDIR="$LAB/bin"
cmp skills/atc-setup/SKILL.md "$LAB/home/.agents/skills/atc-setup/SKILL.md"
cmp skills/atc-setup/SKILL.md "$LAB/home/.claude/skills/atc-setup/SKILL.md"
python3 -I examples/demo.py "$LAB/bin/atc"
python3 -I internal/delivery/testdata/recovery.py "$LAB/bin/atc"
PATH="$LAB/bin:$PATH" sh internal/clients/integration/native.sh
go test -race -count=1 -shuffle=71 -timeout=14m ./...
GOTOOLCHAIN=go1.25.0 go test -race -count=1 -shuffle=11211 -timeout=14m ./...
go test ./internal/atc -run '^$' -fuzz '^FuzzCLIArgs$' -fuzztime 5m -parallel 2
go test ./internal/clients -run '^$' -fuzz '^FuzzHook$' -fuzztime 5m -parallel 2
go test ./internal/gitstore -run '^$' -fuzz '^FuzzParseTree$' -fuzztime 5m -parallel 2
go test ./internal/gitstore -run '^$' -fuzz '^FuzzParseDiffStat$' -fuzztime 5m -parallel 2
go test ./internal/runner -run '^$' -fuzz '^FuzzRelativePaths$' -fuzztime 5m -parallel 2
```

After preparing independent rehearsal images and the pinned archive cache,
set `ATC_JUDGE_DIR` to those images and run the offline deployment tests.
The [judge setup guide](../experiments/swarm/judge/README.md) describes
the images. The local CLI uses scripted responses in these tests.

```sh
export STUDY_ATC="$LAB/bin/atc" STUDY_CACHE="$LAB/cache"
export STUDY_TEST_IMAGES="$ATC_JUDGE_DIR"
python3 -B experiments/swarm/fixtures.py fetch --cache "$STUDY_CACHE"
ATC_FIXTURE_CACHE="$STUDY_CACHE" go test -race -count=1 ./internal/gitstore
python3 -B experiments/swarm/test_study_linux.py -v
python3 -B experiments/swarm/test_cli_sandbox.py -v
python3 -B experiments/swarm/test_ripgrep_rehearsal.py -v
ATC_JUDGE_REHEARSAL_OUT="$LAB/rehearsal.json" make offline
```

## Workflow exercises

The six workflow models made 64,435 CLI calls on the release binary.
The separate verification model reports individual checks. Durations
are wall times for synthetic exercises running concurrently on a shared
host. They measure the test runs and are separate from the application
profiles. A queue step is a round of submissions and withdrawals.

| Exercise | Seed | Format | Tasks | Steps or checks | CLI calls | Time |
|---|---:|---|---:|---:|---:|---:|
| File history | 30941 | SHA-1 | 12 | 4,800 | 14,085 | 18m 09.0s |
| Moved drafts | 91831 | SHA-256 | 4 | 480 | 13,031 | 14m 34.2s |
| Concurrent clients | 35871 | SHA-256 | 12 | 60 | 5,822 | 8m 13.5s |
| Queue | 48731 | SHA-256 | 12 | 125 | 16,205 | 5m 39.7s |
| External Git changes | 29117 | SHA-256 | 9 | 1,500 | 4,566 | 33m 29.7s |
| Dependency stacks | 310991 | SHA-256 | 18 | 1,600 | 10,726 | 37m 37.5s |
| Preparation and verification | 11211 | SHA-256 | — | 1,200 | — | 9m 12.4s |

Use a locally built CLI in an isolated lab. These longer exercises
use synthetic files and the installed Git. The seed determines task
choices. The OS schedules the clients, so race winners and the number
of shared verification jobs can change across runs.

```sh
python3 -I experiments/workflows.py "$LAB/bin/atc" --case files --seed 4567 --tasks 8 --steps 3000 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case files --seed 30941 --tasks 12 --steps 4800
python3 -I experiments/workflows.py "$LAB/bin/atc" --case drift --seed 29117 --tasks 9 --steps 1500 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case moves --seed 91831 --tasks 4 --steps 480 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case stacks --seed 7331 --tasks 8 --steps 800 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case stacks --seed 19217 --tasks 12 --steps 1200
python3 -I experiments/workflows.py "$LAB/bin/atc" --case stacks --seed 88169 --tasks 16 --steps 1600 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case stacks --seed 310991 --tasks 18 --steps 1600 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case clients --seed 35871 --tasks 12 --steps 60 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case queue --seed 30711 --tasks 6 --steps 12
python3 -I experiments/workflows.py "$LAB/bin/atc" --case queue --seed 48731 --tasks 12 --steps 125 --object-format sha256
python3 -I experiments/workflows.py "$LAB/bin/atc" --case stacks --seed 62017 --tasks 14 --steps 1400
python3 -I experiments/verification.py "$LAB/bin/atc" --seed 11211 --steps 1200 --object-format sha256
```

The workflow models compare expected Git entries with the private trees
and check the human files, live index and refs. In the drift model, a
simulated developer switches branches, stages edits and commits in a
temporary project. It compares the resulting live bytes and modes with
the original private integration, cross-checks full and file-specific
diffs, then confirms ATC left the developer's files and Git state alone.
The move model keeps a separate edit under claim while saving each pair.
It tests unusual path names, interrupted claims, duplicate files and
edits on either side of a fresh review. The queue model varies each request's scope,
command outcome and declared environment. It checks
sharing across disjoint edits, new requests after cancellation, waiting
and log retrieval, paged job listings and the expected owner alerts. The
verification model predicts installer reuse from two lockfiles and an environment setting.
It checks actual outputs, logs, private cache state and prior receipts,
including after setup changes and invalid runs. The counts and elapsed
time in the JSON output describe the synthetic exercise only. The
[work log](../WORKLOG.md) records results and fixes.

## Explicit limits

The initial contract has one code parent, multiple planning prerequisites,
a single supervised verification slot, ordinary files and Git LFS. ATC accepts
separate initialized development checkouts. It does not transfer task
ownership across checkouts, run parallel verification slots, project
submodules or arbitrary filters, or choose hunk ownership. Extending these would
require new ownership and projection tests. The suite has no evidence of
safe arbitrary overlapping writes, host power loss under all filesystem
settings, or real-world remote hosting policy. Local SSH signing and bare
remote exercises are separate from hosted publication.
