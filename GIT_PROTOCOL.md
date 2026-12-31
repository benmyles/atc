# Native Git protocol

ATC owns task identity, concurrency and evidence. Git stores immutable bytes and performs merges. Only the ATC process invokes version-control commands in the worker workflow. The operations below are implementation details for that process.

## State and boundaries

| Store | Authority |
|---|---|
| Live checkout | Edits in progress and the human's Git state. Preserve its HEAD, refs, index, existing work and hooks during ordinary ATC operations. |
| `objects.git` | Bare, private object store outside the live project. Retain immutable commits using private refs. Never add a push remote to this store. |
| `state.sqlite` | Stable task IDs, writer generations, claims, drafts, operation intents, selected task tips, integration generations, pending jobs and receipts. |
| `verification/1` | Rebuildable private repository with its own Git metadata. Only the runner may switch its detached checkout. |

Resolve the common Git directory and the live worktree identity independently. Lock by the shared repository where an operation spans checkouts. Store the identity of the initialized checkout and detect a directory replaced at the same path. Use absolute state paths, private permissions and an environment shared by every authorized ATC client.

Import the live committed base by full object ID into an independent repository of the same object format. Preserve the existing index byte for byte. Record staged, unstaged and untracked changes as pre-existing. Use read-only inspection with optional Git locks disabled. Stop on unresolved conflicts, an unborn base or unsupported required filters in the first version. A change to the live HEAD, index entries or repository identity requires reinspection. Never treat external drift as a task checkpoint.

Run Git via argument arrays with explicit directories, a controlled environment and checked exit codes. Clear inherited repository, index and alternate object paths. Keep checkout policy, hooks and global Git configuration from silently changing the private projection. Use full object IDs, literal paths and NUL-delimited records. Validate path components, aliases and symlinks before access. Keep logs free of file bodies and secrets.

## Checkpoint admission

For every selected path `p`, compare entries including absence, file type, executable mode and content. For the initial slice accept ordinary files without content transforms. Detect the unsupported cases before taking ownership.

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

## Construct private revisions

1. Under a short transaction reserve the affected paths and an idempotency key. Record the expected tip, generation, selection, ownership and preview fingerprints. Close the transaction before invoking Git.
2. Create a unique temporary index outside both checkouts. Set `GIT_INDEX_FILE` for these commands only. Use `read-tree T` to seed it. For ordinary unfiltered files write frozen bytes with [hash-object](https://git-scm.com/docs/git-hash-object) and load their exact entries with [update-index](https://git-scm.com/docs/git-update-index). Remove selected deleted entries. Never stage a directory or scan the whole live tree into a commit.
3. Write the tree and create a local commit with [commit-tree](https://git-scm.com/docs/git-commit-tree) and parent T. Verify parent, selected changes, content and modes against the preview. Store task ID, logical checkpoint number, author session and operation ID for recovery. Internal commits are private savepoints. Delivery policy and signing are handled separately.
4. Build the integration from exact task tips. For one tip use that commit. For several, omit redundant ancestors and fold the remaining tips in deterministic task-ID order with [merge-tree --write-tree](https://git-scm.com/docs/git-merge-tree). For each clean pair create a private merge commit with both parents. Treat a conflict as a blocked candidate even if Git prints a tree ID. Treat other command failures as infrastructure errors. Never put conflict markers into the live checkout.
5. Validate the integration diff. An ordinary checkpoint may alter only the selected entries. The selected entries must equal the frozen proposal. A dependency change or base update needs its own reviewed plan covering every affected tip and path.
6. Retain each needed commit with a private immutable ref, for example `refs/atc/pins/<full-oid>`. Verify existing pins before reuse. Pin before making any SQLite pointer visible. Readers take one consistent generation from SQLite. Never assemble a generation from a sequence of mutable branch reads.

## Publish a generation locally

The coordinator alone serializes history changes. In one short SQLite transaction compare the original generation, tips and claim generations. If still current, append checkpoint metadata, record the complete tip map and integration commit, advance the current generation, finalize the operation and release the included claims. If the comparison fails, stop with a stale preview. External processes never run inside this transaction.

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

If history integration would change live files, stop normal publication and require reconciliation. A preview includes affected paths, current bytes, expected target and outstanding drafts. Apply only with permission, no conflicting leases and matching preconditions. Journal any authorized writes. A restore appends a new checkpoint and uses the same safeguards. Never discard an unclaimed human edit to recover a clean workspace.

For export, use a separate ordinary checkout based on the approved destination. Recreate the reviewed task or stack there, honour applicable hooks, signing and repository policy, and compare the output with the approved scope and contents. Reverify the exact export when its identity changes. Keep the branch local until authorized to publish. Never publish private integration commits, hidden pins or unrelated drafts. A changed remote target or changed candidate invalidates prior approval. Reconcile the live base after landing as a distinct operation.
