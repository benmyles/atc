# ATC 0.2.7 engineering report

**2027-01-02 UTC · Linux release candidate, SQLite schema 3**

The CLI is ready for local use by cooperating workers in a shared
checkout. The study provides one successful matched comparison. It
does **not** establish a general productivity improvement.

## What shipped

Version 0.2.7 checks restore mounts during preview, verifies local
Git LFS upload destinations and watches retained copy sources through
checkpoint admission. It also improves blocked-task guidance, preserves
eligible collaborator sessions through a handoff, and explains why
a successful check can leave a newer draft awaiting review.
[Eight new individual sessions](operations-usability.md) completed three
of four assignments on each build. The blocked restore is included.
See the [acceptance cases](acceptance.md) for offline checks.

Version 0.2.6 makes draft ownership, inbox recipients, approval steps
and final results visible at the point of use. It rejects ambiguous
settings and catches changes in LFS tracking earlier. Export checks the
destination and retained payloads before handing files to checkout and
commit hooks. The [individual Codex exercises](agent-usability.md)
describe the behavior that prompted the changes and the retries that
remained. The original team study is unchanged.

Version 0.2.5 checks how attributes map each file between its ordinary
bytes, Git pointer and expanded payload. It preserves move history across
tracking changes, verifies interrupted restores and rechecks media before
delivery. Queue recovery now checks the attempt log, dispatch record and
request history together. The [acceptance cases](acceptance.md) include a
mixed Git LFS exercise for both Git object formats. See the
[performance notes](performance.md#git-lfs-pin-audit) for import and
verification costs.

Version 0.2.4 keeps [Git LFS payloads](operator.md#git-lfs) available to
private checks and restores independently of the live cache. The
[delivery plan](delivery.md#git-lfs-delivery) identifies payloads for
local export and authorized upload. Shell hooks allow recognized
[Git inspection commands](clients.md#read-only-git-commands). The
database schema stays at 3.

Version 0.2.3 added a [personal setup skill](clients.md) to `make install`.
In a new agent session, say **“setup this project to use atc”**. The agent
can initialize a checkout and configure meaningful checks while leaving
trust to the user. `atc add` and `atc remove` manage project integrations.
`atc uninstall` cleans up personal integrations and removes the executable.
The SQLite schema and versioned JSON envelope are unchanged.

For 0.2.3 both supported test toolchains passed 354 top-level tests
under the race detector. All 125 offline tests passed. The evaluator
matched 787 reference observations. See [release acceptance](acceptance.md)
for the two setup exercises and client discovery checks.

Workers can claim and edit files, get live feedback, hand off drafts,
inspect scoped diffs and save private checkpoints. Leads can test an
individual task, a dependency stack or the full integration against
retained Git revisions while edits continue. Checks distinguish the
command outcome, integrity of its inputs and whether it still applies.
The CLI also provides a terminal board, review, crash recovery, restore,
export and a separately authorized publication step.

Worker feedback led to directory planning, nonblocking notes, specific
help, claim renewal reminders, scoped line counts and approval from a
saved preview. An earlier handoff replay preserved an unrelated worker's
draft and the human's staged change. An edited move released both claims
while recording only the changed destination.

The [six-hour bug hunt](bug-hunt.md) found and corrected 159 issues,
including missed live edits, stale reservations, misleading advice,
incorrect evidence and slow queue reads. Release 0.2.2 checks file
versions and leases again at commit time, preserves moved drafts when
a worker stops, and distinguishes canceled requests from a peer's
shared execution. Full diffs still work after the developer's Git
repository has dropped the old base. Upgrade all writers together
to preserve the new review information in schema 3.

For 0.2.2 the race suite passed 344 top-level tests with both Go 1.25.0 and
Go 1.27.5. The offline suite passed 125 tests. The
evaluator matched all 787 reference observations in its five replay
blocks. Separate worktree exercises verified 240 private checkpoints
and retries, including rejection of approvals from a different checkout.

In the 0.2.2 profile, warm live feedback added a median **6.8–8.0 ms**
per command across Go, Rust, Elixir and TypeScript. Private verification
added **156–400 ms** compared with direct commands in the same window.
On the larger Go fixture the median time from claim through reviewed
checkpoint was 333 ms, up from 275 ms in the earlier 0.2.1 profile.
All five interrupted edits survived. Host load differed between profiles.
These local measurements cannot establish a change in team productivity.

On a synthetic history of 25,000 jobs, median `jobs --limit 12` latency
fell from 108.5 ms to 4.6 ms. With 50 jobs, `status --mine` and
`next --mine` took about 3.6 ms longer than on 0.2.1. See the
[paired timings](performance.md#queue-reads-and-receipt-waits) and
[machine-readable results](validation-0.2.2.json).

## Study outcome

All **10 of 10 launches** were charged, including failed, interrupted and
capped attempts. Team times below exclude independent grading. Tokens
include cached input. The table shows the five uncapped diagnostics
and identifies missing comparisons from the initial schedule.

In the first ripgrep attempt, an empty read-only `.git` mount created by
the Codex sandbox blocked claims. ATC now recognizes that specific mount
and continues to reject a real nested repository. The next three launches
hit the original token cap. The fifth was interrupted.

| Port | Git team | ATC team | Independent result |
|---|---|---|---|
| ripgrep → Go | 33m 21s · 24,522,338 tokens | 25m 53s · 26,066,391 tokens | Both passed 139/139 |
| commitlint → Elixir | Earlier attempt interrupted | 16m 08s · 9,021,140 tokens | ATC passed 231/231 |
| Credo → TypeScript | 29m 32s · 17,218,381 tokens | 23m 45s · 17,748,386 tokens | Both failed at 142/143 |
| gojq → Rust | Earlier attempt capped | Earlier attempt capped | Neither submitted |

Ripgrep used **22.4% less team time and 6.3% more tokens** with ATC 0.1.1.
That met the 20% time goal and missed the 15% token reduction goal.
Commitlint and Credo used 0.2.0. No live run used the release candidate.

Across all ten launches the teams used 2h 52m 19s and 112,969,509 observed
tokens. Grading took another 10m 34s, including 8m 16s awaiting review.
The subscription provided no dollar charge. The old team cutoffs were
removed after the fifth launch. The planned reverse-order ripgrep pair
could not fit the remaining allowance. Separate local Credo repairs
passed the public rehearsal. The independent scores remain unchanged.

[Every launch](study.csv) · [Study analysis](study.md) ·
[Aggregate records](study-evidence.json)

## Verify locally

```sh
make build
python3 -I examples/demo.py "$PWD/bin/atc"
go vet ./...
go test -race -count=1 -shuffle=71 -timeout=14m ./...
make offline
```

See the [acceptance report](acceptance.md) for the full commands, test
counts, rehearsal prerequisites and binary digest. The
[performance report](performance.md) gives cold and warm results, CPU,
disk, contention and recovery costs on four toolchains. The
[client guide](clients.md) distinguishes configuration tests from live
agent use. Roll out with the [operator guide](operator.md).

ATC assumes local Linux filesystems, cooperative writers, regular files,
one code parent per task and a single supervised verification slot.
It cannot assign arbitrary overlapping edits or certify a remote host's
policies. Delivery tests used disposable local remotes.
