# Six-hour ATC bug hunt

**2027-01-01 UTC · 08:52 to 14:52 · Linux candidate 0.2.2**

The [engineering record](../WORKLOG.md#fixed-and-reproduced) lists 159
reproduced issues and fixes. It counts observable failures, including
misleading advice, missing output and slow lookups. Several share an
underlying cause. The work began with 0.2.1. The live study had already
used its ten launches. All new checks used local repositories, test
processes and offline replays.

## What changed

| When | Failure and repair | Record |
|---|---|---|
| Claiming and saving | A save made after review could get picked up, or a lease could expire during a transaction. ATC checks the reviewed file version and lease again before committing. | 5–8, 82–86 |
| Moving a draft | Releasing a source that had returned to its original bytes could lose the connection to its destination. ATC preserves the pair, requires joint review and retains ambiguous edits through a stop or expiry. | 55–57, 120–121, 135–140 |
| Working in a stack | When related tasks retained different revisions of the same parent, every suggested individual move could conflict. ATC can propose a specific intermediate checkpoint or a grouped restack. Each step needs review. | 17–19, 30, 36, 43, 71, 124, 127–128 |
| Running checks | A stopped coordinator could free a live tool's reservation. A canceled request could still start work or appear to own a peer's result. ATC keeps the reservation through child exit and checks recipients at dispatch. | 1–2, 12, 52, 141–146, 151 |
| Relying on evidence | A mismatched job or checkpoint record could support a false pass or a wrong retry. ATC checks the linked request, result, saved operation and reviewed input before relying on them. | 88–90, 111–114, 117–119, 129–134, 150 |
| Recovering a delivery | The last approval could go stale during an export or push. ATC rechecks the relevant work and receipts, records a confirmed write after a session ends and inspects uncertain replies. | 25–27, 69, 95, 125 |
| Reading a busy board | Inspecting a few jobs could decode the entire history or wait for a writer. ATC reads a committed snapshot, selects relevant rows first and reports further pages. | 65, 70, 87, 97–98, 106–107, 115–116, 147 |
| Inspecting live files | A branch switch, local conversion or Git cleanup could hide a change or break inspection. ATC uses its retained base, reads raw bytes and reports unsupported local settings. | 14–16, 50–51, 92–93, 148–149, 152–159 |

## What agents will see

- `atc --as W1 next --mine` points to a pending compatible check when
  one exists. It also explains missing tools, open questions and claims
  that must be resolved before switching tasks.
- `atc --as W1 start TASK` shows outstanding work, the latest unresolved
  failure and how to inspect it. Use `task note` for updates. A
  `task ask` blocks work on the task.
- A moved draft can include an absent source. Read each path with
  `atc --as W1 read FILE`, inspect the bytes and claim both together
  with `--review`. Keep both paths in the checkpoint.
- `diff --mine --stat` lists paths without patch bodies. A saved task
  comparison uses the recorded files even if today's directory layout
  has changed. Byte-preserving JSON fields and truncation indicators
  make it possible to detect incomplete text.
- `logs REQUEST` distinguishes a canceled requester from a shared job
  that continued for another worker. A setup timeout identifies the
  preparation step. A test timeout has a separate outcome.

The [operator guide](operator.md) covers command syntax, exit codes and
recovery. The [client guide](clients.md) explains native bindings, trust
and how to update installed guides without overwriting customizations.

## How failures were checked

A failed workflow stopped at its first unexpected result and retained the
checkout. The 18-task graph exposed two different conflicts. After repairing
each one, the original state was reviewed before replaying the seed. The
move exercise followed the same process with two interrupted checkouts.
Across these four checkouts, `doctor` and `recover --preview` accounted for
547 retained revisions. The live files, index and refs matched their
pre-inspection snapshots.

In a second exercise six linked worktrees each used the same worker
label, task number, file name and request IDs. Across both Git formats,
the clients saved and retried 240 checkpoints, then verified the exact
receipts and logs. Each attempt to reuse an approval in the wrong
checkout failed before changing history.

A separate test replaced the entire branch, removed the old branch and
collected its objects in a temporary project. Before the fix, `diff --stat`
failed while explicitly naming the files worked. With the fix, both
reported the same changes. The old objects remained absent from the live
repository. A further 24 comparisons covered SHA-1 and SHA-256 repositories
with ordinary, split and version-4 indexes, including staged edits and
partial reversals.

## Local verification

Both Go 1.25.0 and 1.27.5 passed 344 top-level race tests, 689 with
subtests. Twenty-eight timing-sensitive cases passed another five
times each. A subprocess-only helper skips direct invocation. Five
fuzz targets completed 79,388,422 executions. The offline suite passed
125 tests and matched the 787 reference observations.

The queue replay exercised 3,000 requests, including 1,348 cancellations.
The installer exercise checked 1,200 executions and distinguished 1,283
reused steps from 1,117 fresh ones. Two more projects each saved 1,024
files while preserving the human's staged edits and 1,024 unrelated
intent-to-add entries. All of these are synthetic correctness tests.

At 25,000 jobs, the median time to list twelve fell from 108.5 ms
to 4.6 ms. At 50 jobs, the worker status and next-action views cost
about 3.6 ms more. The [performance measurements](performance.md)
also cover four compilers and project toolchains.

See the [test commands and durations](acceptance.md#workflow-exercises)
and the [validation data](validation-0.2.2.json). The
[original study](study.md) remains inconclusive overall. No live
agent comparison measured 0.2.2.

## Upgrading

Upgrade all writers together. The CLI response envelope stays at version 1
and the database stays at schema 3. Older binaries can discard the new
optional review information. Resolve pending operations and back up the
private state first. Follow the [upgrade procedure](operator.md) for each
checkout. No global installation or external publication was performed.
