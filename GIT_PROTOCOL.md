# Native Git protocol

ATC owns task identity, concurrency and evidence. Git stores immutable bytes and performs merges. Only the ATC process invokes version-control commands in the worker workflow. The operations below are implementation details for that process.

The [operator guide](docs/operator.md) describes the supported paths,
limits and recovery commands. The [acceptance report](docs/acceptance.md)
links this protocol to the regression suite. The [restore journal](internal/restoreio/README.md)
and [delivery guide](docs/delivery.md) describe the two explicit write
boundaries.

## State and boundaries

| Store | Authority |
|---|---|
| Live checkout | Edits in progress and the human's Git state. Preserve its HEAD, refs, index, existing work and hooks during ordinary ATC operations. |
| `objects.git` | Bare, private object store outside the live project. Retain immutable commits using private refs. Never add a push remote to this store. |
| `state.sqlite` | Stable task IDs, writer generations, claims, drafts, operation intents, selected task tips, integration generations, pending jobs and receipts. |
| `verification/1` | Rebuildable private repository with its own Git metadata. Only the runner may switch its detached checkout. |

Resolve the common Git directory and the live worktree identity independently. Lock by the shared repository where an operation spans checkouts. Store the identity of the initialized checkout and detect a directory replaced at the same path. Use absolute state paths, private permissions and an environment shared by every authorized ATC client.

Import the live committed base by full object ID into an independent repository of the same object format. Preserve the existing index byte for byte. Record staged, unstaged and untracked changes as pre-existing. Use read-only inspection with optional Git locks disabled. Stop on unresolved conflicts, an unborn base or unsupported required filters in the first version. A change to the live HEAD, index entries or repository identity requires reinspection. Never treat external drift as a task checkpoint.

For live change discovery, seed a disposable index from ATC's retained
base. Ask Git in the live checkout to compare its HEAD, that index and
the files on disk. Include paths changed between the base and integration,
then compare the candidate bytes and modes to the retained integration.
This still works if the old branch and objects have been removed from
the live repository. Neither repository gains a dependency on the
other's object database. Ignore worktree conversion rules during discovery,
check Git's shared attribute overrides and keep target attributes for
rendering diffs.

Record the symbolic HEAD ref or detached state along with the tip. Moving to a different branch at the same commit still invalidates final evidence. On older projects a reviewed reconciliation adds this field. Include intent-to-add in the index fingerprint. An entry created by `git add -N` can otherwise have the same blob and mode as a staged empty file. Compare candidates against Git's committable view of the index without refreshing it.

Run Git via argument arrays with explicit directories, a controlled environment and checked exit codes. Clear inherited repository, index and alternate object paths. Keep checkout policy, hooks and global Git configuration from silently changing the private projection. Use full object IDs, literal paths and NUL-delimited records. Validate path components, aliases and symlinks before access. Keep logs free of file bodies and secrets.

## Git LFS objects

Use the canonical [Git LFS v1 pointer](https://github.com/git-lfs/git-lfs/blob/main/docs/spec.md)
as the Git blob for a nonempty tracked file. Keep the Git blob ID distinct
from the payload SHA-256 in both SHA-1 and SHA-256 repositories. The
ordinary empty blob represents an empty file. Use the target tree's rules
during validation, composition and replay. Reject changes that implicitly
switch the representation of an unselected file.

Capture by streaming the reviewed file and checking its descriptor and
path identities. During checkpoint application, stream to a temporary
private object, compare the exact size and SHA-256 to the reviewed
pointer, sync and install without replacement. A cache hit also requires
verification. Retain each required object before pinning its commit.
Discovery, draft diffs and previews never populate the live LFS cache.
Batch attribute queries within a single observation and refresh them at
approval boundaries. Use the index's rules for staged status. Preserve
the live and retained interpretations when a new filter could make
different bytes compare equal. Match possible moves across the filter
boundary using both blob IDs when available. Verify a pointer's media
before using its expanded identity as evidence. Recheck the tracking
rules at claim and release. Before offering a checkpoint plan, validate
the selected projection against the task and the composed integration.

A per-pin list under `objects.git/atc-lfs-index` caches only the derived
set of payloads. Its checksum covers the version, commit and contents.
A cache miss or damage causes a fresh tree inspection. A batch verifies
each distinct payload once. Full integrity checks derive the set from Git
again. Restore stages expanded bytes through the ordinary restore journal,
using the reviewed rules on both sides of a file exchange. A pointer
and its payload can have identical lengths. Check the representation and
the content of both installed and displaced files during recovery.

Batch immutable tree attribute queries by path count, checking every
response against its requested names. Reject a changed local override
across batches. Compare mutable working and staged filters in one query
per view. Before returning a restore plan, check the mount IDs of the
state, checkout and affected targets, including existing parents of
absent files. Recheck live tracking rules before writing and recording
the restore.

## Checkpoint admission

For every selected path `p`, compare entries including absence, file type, executable mode and content. Support ordinary files and the standard Git LFS projection. Detect the unsupported cases before taking ownership.

| Symbol | Meaning |
|---|---|
| B | Imported live base revision |
| T | Current task tip, or the task's chosen parent when it has no checkpoints |
| I | Accepted integration commit for the selected generation |
| C[p] | Original clean path baseline when the task first claimed it, retained across releases and handoffs |
| P[p] | Frozen proposed entry from the reviewed draft, including deletion |

An ordinary whole-file checkpoint requires all of the following.

1. A nonempty selection of changes for one task. The worker holds each required generation or explicitly reclaims a reviewed draft. Include both sides of renames and reject ambiguous groups.
2. The live index entry agrees with B and no unresolved external edit is mixed into this path. A human's staged change to a different path remains untouched.
3. `T[p] == I[p] == C[p]`. Check the starting version, since live bytes at submission normally differ from it. Missing entries must agree too. If the test fails, explain the other task's contribution and offer a handoff, explicit dependency or manual separation.
4. The proposed entry matches the version reviewed. Hash and store the same bytes from a bounded capture. Check the file identity and version again before accepting. A write racing the capture invalidates a stale preview. Any detected later write remains visible as a new draft.

Example. Task A changes the first line. Task B then edits the last line in the same file. Git can merge both whole files cleanly even if B silently picked up A's line. The equality check blocks B's independent checkpoint. If the lead explicitly stacks B on A and the original clean claim was made against A, the new tip's diff contains only B's edit.

### Draft review and move preconditions

Schema 3 keeps content observations separate from the binding between
an explicit read and a particular draft and session generation. A release,
handoff or task switch invalidates that binding. Ordinary content stamps
continue to detect stale reads.

For moves, compare incoming and outgoing blob IDs against unselected
changes in both directions, including overwritten destinations and
recreated sources. Remember observed draft fingerprints on their original
path, task, session and lease generation. A claim on the old path after
the move cannot establish ownership of those bytes. An unambiguous move
released as a pair requires fresh review and joint reclaim. Carry the
reviewed relationship in both claims while their task, session and
generation match the transferred fingerprint. The worker can now edit the
destination and still include the unchanged source. A subsequent joint
release records the observed destination blob separately from the
original source. A replacement lease alone cannot inherit the link.

On stop or expiry, preserve an unresolved move as a review group when
several destinations match or one lease outlasts its partner. Keep the
valid claim until it ends. A fresh read of each path and one joint claim
must precede selection. Restrict the group to the original task and
session at interruption. A handoff changes review authority without
changing the original observations.

For independent copies, the original draft and the matching edit must
have been present together during an explicit pair release or joint
draft claim. Bind a release observation to that particular transaction.
Both files must return under one claim generation and the unselected
copy must still match the reviewed file. A late matching edit or a later
read cannot establish that the files existed together. Keep ordinary
tracked deletions and replacements subject to the move checks.
Recheck any matching retained source and its applicable attribute files
at checkpoint admission, even when that source is outside the selected
delta. An unrelated edit with different contents can proceed.

A moved draft may leave an unchanged source path. Include it in the
review, lease reservation, baseline checks and live identity checks,
including on recovery. Only the paths that actually changed belong in the
new Git tree delta. Recheck relevant ownership metadata in the generation
transaction. An explicit reconciliation can retire obsolete fingerprints
when their original paths and matching drafts have been resolved. Exact
content checks cannot establish the origin of arbitrary rewritten or
unobserved bytes.

## Construct private revisions

1. Under a short transaction reserve the affected paths and an idempotency key. Record the expected tip, generation, selection, ownership and preview fingerprints. Close the transaction before invoking Git.
2. Create a unique temporary index outside both checkouts. Set `GIT_INDEX_FILE` for these commands only. Use `read-tree T` to seed it. For ordinary unfiltered files write frozen bytes with [hash-object](https://git-scm.com/docs/git-hash-object) and load their exact entries with [update-index](https://git-scm.com/docs/git-update-index). Remove selected deleted entries. Never stage a directory or scan the whole live tree into a commit.
3. Write the tree and create a local commit with [commit-tree](https://git-scm.com/docs/git-commit-tree) and parent T. Verify parent, selected changes, content and modes against the preview. Store task ID, logical checkpoint number, author session and operation ID for recovery. Internal commits are private savepoints. Delivery policy and signing are handled separately.
4. Build the integration from exact task tips. For one tip use that commit. For several, omit redundant ancestors and fold the remaining tips in deterministic task-ID order with [merge-tree --write-tree](https://git-scm.com/docs/git-merge-tree). For each clean pair create a private merge commit with both parents. Treat a conflict as a blocked candidate even if Git prints a tree ID. Treat other command failures as infrastructure errors. Never put conflict markers into the live checkout.
5. Validate the integration diff. An ordinary checkpoint may alter only the selected entries. The selected entries must equal the frozen proposal. A dependency change or base update needs its own reviewed plan covering every affected tip and path.
6. Retain each needed commit with a private immutable ref, for example `refs/atc/pins/<full-oid>`. Verify existing pins before reuse. Pin before making any SQLite pointer visible. Readers take one consistent generation from SQLite. Never assemble a generation from a sequence of mutable branch reads.

## Publish a generation locally

The coordinator alone serializes history changes. In one short SQLite transaction compare the original generation, tips and claim generations. If still current, append checkpoint metadata, record the complete tip map and integration commit, advance the current generation, finalize the operation and release the included claims. If the comparison fails, stop with a stale preview. External processes never run inside this transaction.

During the last preflight, verify the current generation's pins together with every proposed checkpoint and the candidate integration. Check those pins before any live restore write as well. Merely reaching a commit from another candidate does not establish its individual retention. An interrupted restore also requires inspection of both sides of each exchange before publishing the generation.

For claims, releases and checkpoints, capture and hash contents outside SQLite. Before committing the new metadata, reopen each selected path for a metadata-only comparison. Check absence or device, inode, link count, mode, size, mtime and ctime. Recheck the selected lease deadlines too. Restore retains the journal lock and rechecks both sides of each exchange. A mismatch rolls back the database transaction. These comparisons can catch a racing editor up to the last observation. They cannot prevent an uncoordinated writer from saving later.

Git and SQLite have independent recovery rules. An object or a pin existing alone grants no credit. Before returning success, ensure referenced objects and pins are durable under the configured failure model. Check them again during recovery.

| Interruption | Recovery |
|---|---|
| Intent saved, no completed candidate | Retain drafts. Inspect reservations before retrying. |
| Candidate pinned, SQLite still old | Recheck exact intent and preconditions before finalizing once. Otherwise quarantine or reclaim unreferenced pins. |
| Transaction committed, client lost reply | Return the same receipt for that operation ID. |
| Missing object, ambiguous operation or external change | Block affected history actions and expose a repair plan. Preserve live files. |
| Process died in a verification slot | Confirm its writers exited or quarantine the slot. Reopen the original pin. |

Prune only after accounting for retained checkpoints, historical operations, exports, queued and running jobs, and promised receipt retention. Serialize reclamation with publication and job admission. Recovery must never depend on a movable branch name or a short object ID.

## Dependency changes and delivery

Start with one code parent per task and allow multiple planning prerequisites. To stack an existing task, replay its reviewed contribution relative to its old parent onto the selected lower checkpoint. Check for overlapping ownership, conflicts and cycles. A clean replay creates a replacement tip with the lower checkpoint as parent. Preserve previous checkpoint IDs, record the derivation and retest. When the lower tip moves, mark the upper task as based on older code. Require a reviewed restack before claiming the new combination is ready. Do not silently change a reviewed task.

When older children remain, simulate the proposed replay or selected edit and composition in a temporary object store. Check the resulting projection before offering a plan. An already declared child can need a reviewed move to its parent's existing tip while that parent is itself outdated. Use the immutable membership of that exact parent checkpoint, record the intermediate status in the preview and require a separate review after the parent moves. An intermediate checkpoint cannot establish current stack evidence.

If no direct move composes, `depends UPPER LOWER --via LOWER.N` can align an existing child to a later parent checkpoint already carried by a sibling. Require the same base, a strictly increasing parent checkpoint number below the current revision, the sibling witness and the exact pinned ancestry. Keep the current and intermediate parent tips distinct in the plan. Recheck their identities and the sibling relationship at publication and recovery. This operates on one reviewed child. Normal whole-file delta checks and the unchanged integration tree requirement still apply.

Some sets of outdated tips conflict in every intermediate order. For `restack PARENT...`, keep every named parent fixed and gather only its outdated checkpointed code descendants. If two branches retain incompatible former ancestors, the lead can explicitly name both current parents. Reject duplicate parents, overlapping branches and any branch without an affected checkpoint. Bind the sorted parent list and the exact affected revisions to one approval.

Show each old tip, pinned old parent, proposed parent checkpoint number, contribution paths and resulting tree ID. Rehearse the entire replay in a temporary Git store, parent before child. Apply the same per-file baseline check to every replay. Compose the complete resulting tip set in ordinary task-ID order and require the original integration tree. Never accept a tree printed by a failed merge.

Reserve one reviewed operation. Repeat the replay, compare the resulting trees with the preview, then pin every new checkpoint and the combined integration before marking the operation prepared. Publish all checkpoint rows and task tips in one generation transaction. Recovery verifies each individual pin and its recorded ancestry. An interrupted partial preparation exposes no replacement tips. A task whose saved edits cancel out may retain a distinct checkpoint with its new parent's tree. This exception applies only to replay of an existing history.

If history integration would change live files, stop normal publication and require reconciliation. A preview includes affected paths, current bytes, expected target and outstanding drafts. Apply only with permission, no conflicting leases and matching preconditions. Journal any authorized writes. A restore appends a new checkpoint and uses the same safeguards. Never discard an unclaimed human edit to recover a clean workspace.

For export, use a separate ordinary checkout based on the approved destination. Recreate the reviewed task or stack there, honour applicable hooks, signing and repository policy, and compare the output with the approved scope and contents. Reverify the exact export when its identity changes. Keep the branch local until authorized to publish. Never publish private integration commits, hidden pins or unrelated drafts. A changed remote target or changed candidate invalidates prior approval. Reconcile the live base after landing as a distinct operation.

Check local and advertised remote branch names for parent and child
conflicts before worktree creation and publication respectively. A later
race can still reject the update after an LFS upload. Never retry an
unconfirmed push solely because the branch has the old value.
Check any local tracking update that Git can perform as part of the
push. Require a direct destination under `refs/remotes/`. Bind the
local Git LFS upload destination separately, including settings from
the reviewed `.lfsconfig`, and verify it before transferring media.

Keep export local. Suppress LFS downloads during `read-tree` and check
the ordinary media cache before an index refresh can write it. A
`post-index-change` callback may see pointers during that update. Use
the retained media to expand files before `post-checkout` and commit
hooks. Verify the resulting tree, worktree contents and cache against
the approved export.
