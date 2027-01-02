# Using ATC

ATC coordinates cooperative editors in one Git checkout on Linux. A worker
edits the live files, then asks ATC to save an owned change. A lead can test
one component, its ancestry or the whole integration without switching any
worker's files. Run `atc help` for the command list or `atc help COMMAND`
for a specific workflow. `atc task add --help` also works before setup.
The [disposable
demo](../examples/demo.py) shows the commands together.

## Set up a project

After `make install`, open a new agent session in the project and say
**“setup this project to use atc”**. The [personal skill](../skills/atc-setup/SKILL.md)
is also available as `atc help setup`. Use `atc install` if you have only
the executable. To connect a specific client, inspect `atc hooks HOST`
and run `atc add HOST`. See [client setup and removal](clients.md)
for all four clients, including the distinction between `atc remove`
in one project and `atc uninstall` for the user.

Use an existing checkout with a committed HEAD. Run the following in the
checkout or one of its subdirectories. Review any existing `atc.toml` and
the commands and dependencies it invokes before granting trust.

```sh
atc doctor
atc init
atc doctor --json
atc trust --digest "$reviewed_config_digest"
```

`init --trust` combines initialization and an explicit grant for a policy
you have already reviewed. Both first use and a retry return `project`,
`state` and `existing` in JSON. `--trust` also returns `trusted` and
`trusted_digest`. On a new project without a policy, `trusted` is false.
You can still coordinate, inspect, checkpoint and restore. If the policy
disappears after approval, `init --trust` reports the missing file and
keeps the recorded digest and lease settings. The missing policy cannot
run. A changed policy requires a new grant. The
[configuration guide](profiles.md) explains what can run in each checkout.

**Upgrading to 0.2.7.** Resolve interrupted work with the previous binary
and stop clients first. Back up the private state, install the new binary
and run `atc upgrade` per initialized checkout. A single SQLite transaction
migrates schema 1 or 2 to 3. It keeps the existing content stamps for stale
read detection. Re-read a draft after upgrading before using `claim --review`.
Projects on 0.2.1 through 0.2.6 already use schema 3. Version 0.2.6
added an optional `asked_by` field to new task questions. Upgrade all
writers together to retain that information. The CLI JSON envelope
remains at version 1. Use `--json` for scripts that parse `jobs` or
`receipt`. The plain forms now print summaries. Check configuration
spelling with `atc doctor`. ATC requires [lowercase setting names](profiles.md#settings).
Review [installed project guides](clients.md) when updating clients.

Finish running checks before upgrading. Since 0.2.5 ATC includes an
available `git-lfs` executable in the verification environment, even for
checks that invoke it indirectly through Git. Earlier passes can become
outdated. Review `atc jobs` and `atc receipt REQUEST` before rerunning
checks. If the environment for an ordinary queued check is unavailable,
restore it and run `atc run`, or cancel the pending request and submit a
fresh one. A final check whose inputs changed needs a fresh review.

Use the same state root in every client. The default is
`~/.local/share/atc`. Set `ATC_STATE_DIR` to an absolute directory outside
the checkout and Git metadata to choose a different private storage location.
A path-derived subdirectory holds an owner-only database, logs, private Git
store and verification directories. The database also stores the actual
checkout and Git directory identities. A replacement checkout at the same
path cannot silently adopt a prior session. Linked worktrees have separate
ownership and state. History writers share a lock for their common Git
directory under this state root.

The initial import protects staged, unstaged and untracked changes. It
does not stage or overwrite files, install hooks, change the branch or
execute the project. The private store retains full object IDs. Ordinary
Git status will still include checkpointed edits. Use `atc diff` to see
what differs from ATC's integration. The live branch and index remain
the user's responsibility.

ATC checks executable modes and compares against a temporary index
without cached timestamps. A permission change or same-size edit can
appear in `atc status` even when ordinary Git reports a clean checkout.
Large checkouts can take longer to inspect. ATC leaves the live index
and Git configuration untouched. It checks effective repository settings,
including included files and per-worktree overrides, when evaluating
whether a checkout is supported.

An unfiltered `diff` and the board compare live files to the retained
integration. After a branch switch they include changes brought in by
the new HEAD. ATC reads its base from private history even when Git
has removed the old branch and collected its unreachable objects.
Inspect `drift` before relying on a board snapshot.
`doctor` lists a changed branch and changed index independently, even
when a repository setting also prevents normal use.

An edited or ignored `.gitattributes` cannot hide raw line-ending
changes from discovery. Git's shared `info/attributes` can override
every revision, so ATC checks it for unsupported conversions. When
Git cannot enumerate changes reliably, for example after enabling
`core.ignorecase`, a full `diff` reports a conflict. Compare individual
files with `atc diff -- FILE` and inspect `atc doctor` before proceeding.

For a temporary Git index or capability probe, ATC checks the resolved
directory against the checkout and Git metadata. If `TMPDIR` is missing,
unwritable or inside the project, ATC can use its private state or another
system temporary directory. If no safe location is available, set `TMPDIR`
to a writable absolute path outside the checkout and its Git directories.

`doctor` and `status` check the pins retaining active task revisions
and report missing history. A change of branch, including switching
to detached HEAD at the same commit, requires reinspection. Older
projects without a recorded branch still work. Run `atc doctor`, then
review `atc reconcile --preview` to record the current branch on
approval. Until then ATC checks only the commit for HEAD drift.

ATC compares the workspace with the latest integration generation.
`doctor` and an idle `recover --preview` also check the numbered
checkpoint records and compare verification receipts with their
requests, exact inputs and shared executions. A missing or
inconsistent record requires review
of a verified backup. Preserve the live files and the entire private
project directory. Recreating a Git pin cannot restore lost ownership
or approval records.

## Git LFS

Install Git LFS on the host. Keep the tracking rules in versioned
`.gitattributes` files. ATC reads nested rules and handles the normal
`filter=lfs diff=lfs merge=lfs -text` form, including empty files and
executable modes. It accepts the standard local filters installed by
Git LFS and its skip-smudge configuration. Custom filter commands,
extension transforms and noncanonical pointers require separate review.

Run `atc doctor --json` before initialization. Under `git_lfs`,
`executable` reports whether the helper is on PATH. `head_files` and
`integration_files` count nonempty LFS entries in the respective revisions
when available. ATC can import a fully expanded checkout or a pointer-only
checkout with the corresponding objects in the common LFS cache. A local
`lfs.storage` setting can point to separate storage. Keep that directory
and its `objects/` subdirectory clear of live source paths, Git object
and reference storage and ATC state. A trailing slash is fine. Remove
trailing whitespace in the configured path. Initialization never
fetches media. If a payload is missing, have the operator fetch the
identified revision with Git LFS or restore the object from backup, then
repeat the diagnostic. Preserve any edits in the checkout.

A pointer preview checks private media first. If the object is absent
there, ATC reads the ordinary cache without downloading or retaining
the payload. A storage overlap, unexpected size or SHA-256 mismatch
needs investigation. Check `lfs.storage` and the reported object ID
with the operator. A valid ordinary copy cannot override corrupt private
history. Recover matching private media from a trusted backup.

If `atc.toml` itself is a tracked pointer, `doctor` and a fresh
`init` report `policy_issue`. You can coordinate and checkpoint in that
checkout. Have the operator expand the file, review its contents and
use the new `config_digest` to grant trust. ATC never treats a pointer
as an approved command. Repeating `init` checks the active private
revisions as well as the base for missing media.

Local attribute rules can mask a versioned filter even when they just
unset it. Keep tracking changes in versioned files. ATC compares staged
changes with the index's own rules and inspects unstaged changes with
the current working rules.

Claim the asset before editing. For a tracking change, claim the matching
`.gitattributes` and all affected files before changing the rule. Include
the conversions in one checkpoint. For example, to add a new asset type
to a project with task 12 already started, use

```sh
atc --as W1 claim art/.gitattributes art/banner.bin
# Edit art/.gitattributes and write the asset.
atc --as W1 diff --mine
atc --as W1 checkpoint --preview
```

A conversion needs a real Git blob or mode change for each selected
nonempty file. Ordinary text containing an example pointer can have the
same Git blob as its matching expanded LFS asset. If the mode and blob
both stay unchanged, ATC cannot represent that conversion in a private
path selection. Preserve the files and arrange a separately reviewed
base change with the operator.

The diff shows pointer changes. Review the SHA-256 and byte count and
inspect the asset with a suitable tool. `atc read` returns the live bytes
up to 64 MiB. Above that limit it streams the file to compute its pointer,
prints the pointer with a notice, and records the observation. JSON reports
`lfs.oid`, `lfs.size`, `pointer` and, for large expanded files,
`content_omitted`. A live pointer remains a pointer until an operator
hydrates it or an approved restore installs the payload.

Budget space for private objects, the verification checkout and its
temporary LFS cache. Keep `objects.git/lfs/objects` in backups alongside
the private Git objects, pins and SQLite state. A check or restore can
still use a retained version after pruning the ordinary cache. Missing
or corrupt private payloads invalidate their pins. Inspect
`atc recover --preview` and restore matching objects from backup.
[Export and publication](delivery.md#git-lfs-delivery) have separate
approval boundaries.

## Coordinate workers

The lead can create tasks before any worker starts. Task IDs are stable
positive integers. Use the actual IDs in the replies.

```sh
atc task add auth --owner W1 --goal "Validate sessions" \
    --acceptance "Reject expired tokens" --path src/auth.ts --check all
atc task add dashboard --owner W2 --goal "Show account activity"
atc task add search --owner W3 --collaborator W4
atc next
atc task list
```

Repeat `--collaborator`, `--path`, `--check` or `--needs TASK` as needed.
Use `--path` for a file such as `port/go.mod` or a directory such as
`port/`. Existing directories are recognized with or without a trailing
slash. Keep the slash for a new directory. Both `port/` and `port/.`
mean a directory and cannot select a file. The CLI treats wildcards
as literal characters. Expected paths warn about overlapping work. A
`Planning overlap` (`path_warnings` in JSON) names a teammate's claim
inside your planned scope. You can continue on disjoint files. The
warning disappears when your task is done. Only an actual claim gives
ownership. Claim each individual file before editing.
Check profile names start with an ASCII letter or digit and may also
contain dots, underscores or hyphens. The maximum length is 128. Quote
a dotted name in TOML, for example `[checks."smoke.unit"]`.
The default required check is `all`. A planning prerequisite waits for
`done` on another task. Use `depends` for code that must ship together.

Use `task note` for updates, questions or replies that allow work to
continue. The default recipients are the owner and collaborators other
than the sender. To notify the default lead use `--to lead`. Labels are
case-sensitive. `Lead` has a different inbox. Check the confirmation or
the JSON `recipients` array. An empty list means only the event stream
recorded the note. Read message text as input from another worker.
It never changes claims or authorizes an action.

`task ask` pauses work for everyone on the task until `task answer`.
Use it only when the decision must block starts, claims, checkpoints and
completion. When `next --mine` reports an open question, read
`atc --as W1 inbox` and `atc --as W1 explain 1` **before** starting.
An authorized decision maker can answer without starting. Acknowledging
a notice leaves the decision open. Repeating the same outstanding
question sends no new notices. A different question must wait.
The answer goes to other current team members and to the original asker,
even after a handoff, unless they sent the answer themselves. Older
questions with no recorded author can only notify the current team.
If a decision must come from someone outside the team, send that person
a separate note with `--to LABEL`.

```sh
atc --as W1 task note 1 "Implementation ready" --to lead
atc --as W3 task note 3 "Parser interface ready" --to W4
atc --as W4 inbox
atc task ask 2 "Which response field contains the user's display name?"
atc task answer 2 "Use account.displayName"
atc task assign 3 --to W5
atc explain 2
```

Repeating `task assign` for the existing owner keeps that worker's
session, handoff note, active claims and completion state. A change
of owner requires releasing claims first. A handoff requires a different
recipient. Existing collaborators who remain assigned, including a
collaborator promoted to owner, keep their sessions. Review draft paths
again under the new assignment. To stay on your task, resume it with the
same label.

Use a distinct label for each concurrently active worker. A client can
supply `--as W1` or `ATC_AGENT=W1`. The default label is `lead`. For
stronger session correlation, use the `session` returned by `start --json`
as `--session ID` or `ATC_SESSION` on subsequent calls. Start the same task
with `--new` to replace a session after resolving active claims. Requests
from a previous session or claim generation are refused. A label alone is
a cooperative identity. These are not authentication credentials.
An explicitly supplied replaced session is rejected for task decisions,
inbox actions and scoped reads. `atc --as W1 next --mine` shows W1's
assignments. To coordinate with another owner use that worker's inbox
or an explicit handoff. Keep your own label.

`start` prints a short worker guide with the goal, handoff, current
claims and any drafts for the task. It shows `quick` only when the
current policy is trusted and the command and working directory are
available. This lookup leaves the command unexecuted. For scripts, pass
`--json` to get the complete task, session, `active_claims` and
`quick_available` fields. If a trusted quick command cannot be found,
`start` and `doctor` return `quick_issue`. The program is resolved again
when you invoke `quick`. The latest unresolved task check on this tip
under the approved policy includes its profile, request ID, pinned
commit, command outcome and evidence validity. Use `atc receipt REQUEST`
and, when a log exists, `atc logs REQUEST` with that request ID. A pass
for the same profile clears the handoff warning.
Checking an old checkpoint leaves the current task summary alone.
Use `explain ID` for current applicability.

ATC displays paths from the checkout root. A file argument resolves
from the current directory. Run from the root to reuse displayed names.
From inside `src/`, use `atc --as W1 read auth.ts` for `src/auth.ts`.
In a subdirectory `start --json` includes `subdirectory`. Check the
resolved paths in the claim reply before editing. If you claimed a
different new path by mistake, release that claim before starting work.

For scripts, check the size of a path list before expanding it. With
no selection, `checkpoint`, `renew` and `release` can act on all eligible
claims. An explicit `--` followed by an empty list and no other selection
returns usage error 2. A partial checkpoint leaves other claims active.
For a handoff, release the remaining files and reservations, including
any named resource, and identify the unfinished paths in the note.

```sh
atc --as W1 start 1
atc --as W1 read src/auth.ts
atc --as W1 claim src/auth.ts tests/auth.test.ts
# Edit the claimed files with normal development tools.
atc --as W1 quick
atc --as W1 diff --mine --stat
atc --as W1 diff --mine
atc --as W1 checkpoint src/auth.ts tests/auth.test.ts -m "Reject expired sessions"
atc --as W1 status --mine
atc --as W1 done
```

Check `status --mine` first, especially with several assignments.
Use `done` without an ID to mark your entire active task complete.
Agree with collaborators before using it. Review and delivery remain
separate steps.

Use one `read` per path and group the subsequent claim. Each read records
the file entry it actually returned, including absence.
An absent file produces an explicit notice on stderr and no bytes on
stdout. If a similar draft name resolves from the root, ATC may point
it out. That draft still needs its own read. An empty file prints
nothing on either stream. In JSON, check
`absent` alongside `content`. Non-UTF-8 files use `content_base64`
in place of `content`. Decode and inspect the bytes before reclaiming
a binary draft. The same stale read and handoff checks apply.
A later claim against changed bytes asks you to read again. A claim group
succeeds or fails together. Claim a new path before creating it, and
claim both names before moving a file. Put `--` before a filename that
starts with a dash. Use `claim --resource schema` and `release --resource
schema` around a shared generator, or `quick --resource build` for a
reservation covering just the live command. Use `renew` to extend a lease
during long edits. The default lease is 300 seconds. A JSON reply contains
the generation of each claim. Supply `--generation N` to renew or release
only a known generation. The claim and renewal results include
`lease_seconds`. With no paths or resources, `atc --as W1 renew`
extends all of W1's matching claims. Use `atc --as W1 renew --resource schema`
to renew only the generator reservation.

Let a `quick --resource` command finish before stopping that session.
ATC keeps its resources busy through child process shutdown, even if the
coordinator exits unexpectedly. A refused stop leaves your claims intact.
Before switching tasks, inspect `atc --as W1 status --mine`. Checkpoint
the finished edits and release the other claims, including any manual
tool reservations. Both `next` and `start` identify the task still holding
the session.

`quick` keeps up to 4 MiB each from stdout and stderr. If the command
writes more, the terminal reports omitted byte counts. JSON includes
`truncated`, `stdout_omitted_bytes` and `stderr_omitted_bytes` in that
case. For a stream containing invalid UTF-8, JSON returns the retained
bytes in `stdout_base64` or `stderr_base64` in place of that stream's text.
A command timeout returns exit 1 with `timed_out` set. Owner hints
match file paths in those diagnostics to the claims held at launch.
Confirm them with `atc status` before coordinating a fix.

When a teammate holds a file or named resource, a conflicting claim
subscribes you to its release. Use `atc --as W1 inbox` with your own
label. Repeating the request while it is busy keeps a single subscription.
The notice identifies a retained draft if one still blocks your claim.
After a stale read warning, another release of the same changed version
does not repeat that warning. Read again before retrying a claim.

### Hand off unfinished work

```sh
atc --as W1 release
atc --as W1 handoff 1 --to W6 --note "Cover clock skew at expiry"
atc --as W6 inbox
atc --as W6 start 1
atc --as W6 read tests/auth.test.ts
atc --as W6 claim --review tests/auth.test.ts
atc --as W6 inbox --ack 42
```

By default `inbox` reads the first 100 unacknowledged notices. Use
`--limit N` for 1 to 1,000 notices. While JSON `more` is true, supply
the returned `after` sequence to `inbox --after SEQ` with the same
worker label. Reading a page keeps all notices unacknowledged.
Use the actual notice sequence for `--ack`. A release frees the claims
and leaves changed paths as task-owned drafts with the original clean
baseline. A handoff includes the goal, latest tip, draft list, note and
latest relevant failure at start. `stop` preserves changed files for
review. Expired claims appear expired on the board. A subsequent editing
operation processes expiry, preserving any changed bytes as drafts. A new
session, changed draft or interrupted edit needs a fresh read and
`claim --review`. A different task cannot silently absorb the draft. Resolve
every outstanding path on a task before `done`. Only a task with a checkpoint
can be marked done. Repeating `done` on the same completed task leaves
current evidence intact. Starting it again reopens it.

An explicit `atc read FILE` records the bytes it returned. A review
applies to the current release of the draft and the worker's current task
and session generation. A matching observation from before release or
transfer, including an editor hook or an automatic observation on release,
does not substitute for that read. Repeat `read` after switching tasks.
Returning to an earlier task under the same worker label requires fresh
review of drafts you released before the switch.

If both paths of a moved draft are released together, `start` identifies
an unambiguous pair. Read both, including an absent source, then reclaim
them together. Use the new worker's actual label.

```sh
atc --as W6 read src/old.ts
atc --as W6 read src/new.ts
atc --as W6 claim --review src/old.ts src/new.ts
atc --as W6 diff --mine
atc --as W6 checkpoint src/old.ts src/new.ts --preview
```

If you edit the new file after reclaiming the pair, keep both names
in the checkpoint. A scoped diff that includes the pair explains the
move on stderr and keeps the patch on stdout. JSON lists the pair in
`moves`. The diff may show just the new file when the old name is back
at its baseline. Release both names together. ATC refuses a partial
release of a recognized pair. For a reviewed pair, renewing either
lease or editing through a connected editor extends both leases.

## Inspect and checkpoint

```sh
atc status --json
atc --as W6 status --mine
atc history --task 1
atc show 1.1
atc diff --task 1
atc review --task 1
```

`diff --task` shows a task's complete contribution above the exact parent.
`show TASK.NUMBER` shows one immutable revision. `review` lists the selected
contributions and evidence in dependency order. `next` prioritizes ready
work and tasks with dependent workers. A review-ready task has current
passing evidence for every required profile, no active claims or unresolved
drafts, and ready parents. A passing workspace can still contain a failing
component.

When the correct check is already queued or running, `next` suggests
waiting on a compatible request and prefers your own. It also reports
a missing executable before recommending a check.

Use `atc --as W1 diff --mine` for live edits and drafts attributed to W1.
An empty selection stays empty. Use `atc diff --task 2 --live` for the
shared task's claims and drafts, even before its first checkpoint.
`atc diff --task 2` shows the saved task contribution relative to its
parent. Unqualified `atc diff` includes everyone's live changes.

Use exact file names when filtering a saved task diff. A directory filter
cannot expand into a list of saved files. Use `atc diff --task 2 --stat`
to list them. A later change of file type in the live checkout does not
affect a saved comparison.

For non-UTF-8 patch bytes, `diff`, `show` and `review` use `diff_base64`
in JSON in place of `diff`. Plain output preserves the original patch.

Add `--stat` to any diff or to `atc show TASK.N` for paths and line
counts without patch bodies. The same path and session rules apply.
Use `atc --as W1 diff --mine --stat --json` to get a `stat` object with
`files`, `additions`, `deletions` and `binary_files`. Each file has an
exact path and a `binary` flag. Binary entries have null line counts.
A text mode-only change has zero additions and deletions. Moves appear as
separate path changes. Git reads attributes from the target revision or
selected scratch tree. A change of integration, lease owner or draft during
a scoped diff discards the output. Check `status --mine` and review again.
Use the full diff for content review.

The `needs_review` field on a draft in `start` and `status` is specific
to the caller. An unchanged voluntary release can be reclaimed by the
same session. A collaborator, a replacement session or a changed file
requires a fresh `read FILE` and `claim --review FILE...`. The claim
checks current bytes again. Viewing someone else's draft never changes
its stored provenance.

When a newly created draft moves before its first checkpoint, its original
path can return to its baseline, often absence. The preview lists such
paths in `move_sources`. Review and include both paths under the same
claims. ATC verifies and releases both but commits only the actual changes.
The checkpoint's `paths` and the command's `released` list can therefore
differ.

Two unrelated files can have identical contents. If a draft move
could have several destinations, ATC keeps the claims on a voluntary
release. Review the files. To hand off the move, explicitly select that
pair with `atc --as W1 release -- SOURCE DESTINATION` before releasing
other work.

If a worker stops or a lease expires before that choice, look for
`move_group` in `status --json`. This also covers moves where one
claim is still active when the other expires. Preserve the files and
release the remaining claims in that group. Use `read` on each path,
including the missing source, then `claim --review` all the paths of
that group in one command. Select the intended pair explicitly in the
checkpoint. Unselected files stay claimed. ATC can distinguish a copy
already present at review from a later matching edit.

If ATC reports a
possible rename, inspect the source task with its owner. For a real move,
keep both original claims or hand off the paired draft. For independent
matching files, first preserve the work separately. Once the matching
paths are safely back at baseline and claims released, inspect
`atc reconcile --preview`. Review `retire_draft_origins` along with
protected changes before applying that plan. A matching unresolved
draft keeps its original fingerprint. Reclaim the intended paths before
bringing edits back. Never discard a teammate's work to clear a warning.

The default checkpoint selection is the changed regular files in your active
claims. You can name a subset. Each selected entry must have started at the
same file type, executable bit and blob ID (or absence) in the task, the
combined integration and the claim baseline. If another task changed a
different part of that file, inspect the relationship and review a dependency
first. A clean merge alone cannot establish ownership.
Moving a file on top of an existing destination still requires claiming
and selecting both paths. ATC compares changed and missing files against
the checkpoint and draft entries before accepting that operation.

`checkpoint -m MESSAGE` freezes and validates the current selection in one
call. To start the message with a dash use `--message=-VALUE`. If the
assignment requires two-step review, skip the single save. Use the
same working directory and pass the exact path selection to both
`--preview` and `--apply PLAN`. A preview alone records no approval and does
not modify history. A changed file identity, claim generation, integration
or baseline invalidates the token. A checkpoint records a new private
revision and ends only the included claims. Remaining files stay live.
Supply a unique `--request-id` on apply. Retrying the same request with the
same worker and arguments retrieves the existing result. Relative file
names must still resolve to the original selection. An interrupted
intent must be inspected before any retry. Retiring it closes the request
ID permanently. Inspect the current state and review a fresh preview
before choosing a new ID for a new operation.

The checkpoint reply lists `released` and `remaining_claims`. Calling
`release` again on a checkpointed file is unnecessary. Reclaim it before
making a new change. For a scripted review, save the preview outside the
checkout and print its path. Inspect the selection alongside the diff.

```sh
preview_file=$(mktemp)
atc --as W1 diff --mine
atc --as W1 checkpoint --preview --json > "$preview_file" &&
  printf 'Review %s\n' "$preview_file" && cat "$preview_file"
```

After review and approval, replace `/tmp/REVIEWED_FILE` with the printed
path. This works even if each tool call opens a fresh shell.

```sh
atc --as W1 checkpoint -m "Reject expired sessions" --apply @/tmp/REVIEWED_FILE
```

ATC verifies the full identifier against both the saved review and a
fresh computation of the requested operation. It never takes paths or
commands from a preview file. Keep the original file content intact.
Use a regular file you own, with a single link, no symlink components
or group or world write permission and a maximum size of 8 MiB. Use
`--preview --json` for recovery audits. If an audit fails, investigate
the missing objects before explicitly reviewing a repair plan. The
64-character lowercase plan ID remains available for manual approval.
If a preview becomes stale, inspect a fresh diff and preview before
approving again. See the [disposable example](../examples/demo.py)
for a Python workflow.

Recovery audits include the checkout identity, base, integration,
retained revisions and specific pending jobs. If a job finishes or
its input changes, review the updated audit before approving recovery.

### Review a stack

```sh
atc depends 2 1 --preview
# Review this dependency plan and use its own complete ID.
atc depends 2 1 --apply "$reviewed_dependency_plan"
atc check all --stack 2 --wait
atc check all --workspace --final
```

The upper task may have one code parent. ATC checks for cycles, verifies
the whole-file contribution and refuses a restack that would change the
combined projection. The lower tip is pinned. A later lower edit marks
the upper task outdated. Repeat the reviewed operation with the same two
task IDs to update its ancestry. Previously recorded checkpoint numbers
continue to identify the old commits. A conflict leaves the current
integration untouched.

If a parent is restacked and then edited again, an older child can
still contain the parent's previous contribution. When such tasks
exist, checkpoint, restore and restack try the combination in a temporary Git
store. If Git cannot compose the proposed change, ATC tests related
restacks, starting with older descendants. It checks the ancestry
actually recorded on old revisions, even if a task between them
has since moved to another branch. Changing a dependency can remove
an old ancestor from the combined history. ATC also considers other
branches that still carry a revision of that ancestor.
It suggests one preview that
can compose or points you to the task review when it cannot verify a
next step. Keep the live edit and its claim while
the lead reviews the relevant restack. Preview the edit again afterward.
No dependent task changes without approval.
Two children may depend on different versions of one parent. The lead
may need to restack the older child before the other one will compose.

In a deeper stack, the child may have to catch up to its parent's
existing checkpoint before that parent can move. The dependency
preview identifies the older revisions in `pinned_ancestors` and
lists the next review in `follow_up`. Approve this intermediate step
only if those revisions are the ones you intend to keep temporarily.
Update the parent, then preview the child again. A check on the
intermediate checkpoint is historical. ATC keeps claims and stack
checks blocked until the ancestry is current.

When siblings still carry two different revisions from before a parent
was restacked, both direct updates can conflict. ATC can suggest a
specific intermediate checkpoint. For example, if task 2 already follows
task 7, another child carries 7.41 and the parent is now at 7.42, review
the suggested step with

```sh
atc depends 2 7 --via 7.41 --preview
# Inspect the current parent tip, selected parent tip, members and paths.
atc depends 2 7 --via 7.41 --apply "$intermediate_plan"
atc depends 2 7 --preview
```

`--via` moves forward on an existing dependency only. Use the exact
checkpoint named by the preview, which must still be in use by another
child. This step preserves the combined tree. Continue the separate
reviews until the task uses the current parent. Earlier receipts keep
their original commit IDs.

### Restack dependent tasks in one generation

Occasionally every single-task update leaves older histories that
conflict. If ATC suggests a branch restack, inspect all of it. The
argument is the current parent that anchors the branch.

```sh
atc restack 6 --preview --json
# Review affected task IDs, sources, paths, parent revisions and trees.
atc restack 6 --apply "$branch_plan" --request-id reviewed-branch-1
atc check all --each --wait
```

The anchor stays at its existing tip. ATC follows declared code parents
and replays only outdated checkpointed descendants, parent first.
Planning prerequisites alone never include a task. Every file in each
contribution must still have the same baseline on its new parent. ATC
refuses any replay that would change the combined tree. All new tips
appear in one generation. An uncheckpointed child still needs its own
`depends` review. Live edits, claims and historical checkpoints remain
in place. Run the required profiles again on the updated tasks.

Two branches that used to share a parent can block each other even
when the current parents are unrelated. If ATC suggests
`atc restack 7 15 --preview`, review the `anchors` array and the
affected tasks under **both** parents. Use the same list of parents
with `--apply`. The parents must be current and disjoint. Each branch
must have at least one outdated checkpoint. ATC verifies and installs
the complete set together. No intermediate result becomes visible.

For a single task that reverted its entire contribution, a restack
preserves its checkpoint history with an empty diff on the new parent.
It still has no net change to export.

## Verification and receipts

```sh
atc check all --workspace
atc check all --task 2 --wait
atc check all --each --wait
atc check all --checkpoint 2.1 --wait
atc jobs
atc wait 5
atc logs 5
atc receipt 5 --json
atc cancel 6
```

Use **request IDs** with `wait`, `logs`, `receipt` and `cancel`. The job
number can differ from the request ID. Follow the command printed by
`atc jobs`. In `jobs --json`, use `wait_request` for an active job or
`receipt_request` for a finished one when provided. Status evidence
includes `request` alongside `job`. Use your own request for cancellation.
For a task with several required profiles, use one `check PROFILE --task ID --wait`
per name from `start`. Save each request ID. For example, after fixing a
failed `format` check on a task requiring `format` and `layout`, run both
on the new tip. A prior `layout` result covers only its original revision.

Jobs represent shared executions. Two identical pending normal checks
may share a job while keeping distinct requests and receipts. A pending
task check can still be shared after an unrelated task advances. Its
receipt shows the generation at which the job was first queued. Workspace checks
require the same integration generation. Canceling one request does
not cancel a peer's request. A final always waits and executes afresh.
Each requester gets their own receipt notice. An owner who did not join
the check receives one failure alert for a current job. Once the task
has advanced, the original requesters see a historical result.
`--each` queues checkpointed task tips and identifies untested tasks.
`--stack` checks the selected dependencies in order. An upper pass carries
no credit for a lower step.

Waiters read the committed receipt from SQLite. Linux file notifications
can wake a waiter sooner. If notifications are unavailable, the same
request is still checked by polling. An interrupted waiter can resume
with `atc wait ID` using the request ID in `atc jobs`.

The worker command, input integrity and present applicability answer
different questions. For example, a test can exit zero, change a tracked
source and receive no verification credit. A normal check may finish
successfully on an older commit while its receipt becomes historical.
Use `receipt REQUEST` for a summary. Use `receipt REQUEST --json` for
the immutable record plus the current `applicable` and `outdated` fields.
A task check can still pass on its saved tip while a newer draft blocks
review. Inspect `status --mine` and the task's `newer_draft` evidence
flag before calling the work complete.
When a receipt becomes historical in a different shell, compare the
verification PATH and tool versions with the submitting environment.
`logs` exposes the private command log. Treat it as sensitive. The first
actionable line number and a summary stay separate from the raw diagnostic.

`atc logs 5` streams all retained bytes. For a smaller part, use
`atc logs 5 --offset 0 --limit 4096`. Follow `next_offset` in JSON
until absent. Each JSON page contains at most 64 MiB. A page with
invalid UTF-8 returns `log_base64` instead of `log`, including when a
page ends partway through a character. `truncated` means that the
runner discarded output at capture time. Terminal notices go to stderr.
A successful silent command can have a retained log of zero bytes. ATC
keeps stdout empty and directs you to the receipt for the outcome.
ATC matches the retained log to the job and attempt. A queued request
or an interruption before dispatch can have no log. Inspect `atc receipt
REQUEST` for the state of that request.

For a canceled request, a peer may have continued the shared job. A
retained log then identifies the `request` and `job` and sets `canceled`
in JSON. In the terminal, the notice goes to stderr. The log shows
what ran for the shared job. The canceled request earns no result.

For a `timeout` outcome, `timeout_phase` distinguishes `prepare` from
`execution`. A preparation timeout means the test never started and
returns exit 3. A test timeout returns exit 1. Neither earns a pass.
If the test also changed its inputs, `input_validation_failed` records
the additional failure. An invalid normal check returns exit 7 and a
stale final returns exit 5.

Run `atc check all --workspace --final` for a fresh, synchronous final.
Look for `FINAL PASSED` on the current workspace in status. Confirm
`receipt.input.final`, the pinned commit, `receipt.result.valid`, the
outcome and `applicable` in the JSON receipt. A workspace final refuses
busy or unreconciled state, tasks without checkpoints, blockers and live
files differing from the integration. It can pass with an open task.
It never runs `done` for a worker. The runner checks declared
ignored paths and directory contents as well as additions, deletions and
modes. A trusted, local-only `atc.toml` is identified by its configuration
digest. A subsequent claim and release can stale a final even when no
bytes were written. Admission, dequeue and completion check the relevant
generation and coordination epoch. This does not detect every momentary
outside write that is reversed between observations.

## Observe from a terminal or Rex

`atc board` and `atc status --watch` refresh about once per second.
`atc board --once` prints a single snapshot. Status never acknowledges
messages or renews a lease. During a save the board reads the last
committed generation. `pending` names the operation and `pending_guidance`
suggests when to refresh or preview recovery. An active history writer
alone does not make a normal receipt historical.

`atc events --after 42 --watch --json` emits
successive snapshots with a monotonic `after` cursor. It drains available
pages immediately and polls once per second when caught up. Events, jobs
and history accept `--limit N`, defaulting to 100 rows and allowing up to
1,000 per page. Check `more` in JSON before stopping. A single plain
`events` page writes the continuation command to stderr when needed.

`atc history` lists checkpoints newest first. Pass the returned `before`
label to `atc history --before TASK.N`, keeping the same `--task` filter.
New checkpoints added while reading older pages do not shift that boundary.

The board shows the running job ahead of queued work. Check
`active_jobs_hidden` in JSON for active jobs beyond the 12 displayed
rows. Use `atc jobs --limit 100` to inspect more. An active job's
`wait_request` is an uncanceled request you can pass to `atc wait`.
It prefers your own request when several workers share that job.
To enumerate the queue and completed checks exactly once, start with
`atc jobs --after 0`. Pass `after` back to `--after` while `more` is true.
That view uses increasing job IDs so a status change cannot move a job
past your cursor. Save the last ID to follow later submissions.

In Rex, use the actual session and pane IDs for your project. The board
operates in the initialized checkout with the same state root as its
workers. Rex itself is optional.

```sh
rex split -s "$session_id" -b "$pane_id" --split=right --ratio 38 \
    --focus=false -c "$project" --label "ATC board" -- atc board
```

## Recovery and delivery

- If a worker exits, inspect `status`, `inbox` and the live draft before
  reclaiming. No lease timeout creates a checkpoint.
- If a coordinator exits, use `recover --preview`. Review the pinned commit,
  affected files and decision before `recover --apply PLAN`. It can retire
  an incomplete or stale private candidate, finish a checked generation,
  inspect retained pins and acknowledge a completed restore journal. Restore
  missing objects from a verified private backup if the graph is incomplete.
  If the journal is inconsistent, preserve the operation record, private
  state, live files and any review worktree. ATC cannot decide to finish
  or retire the operation from contradictory records. Check a verified
  backup and inspect any external destination before proceeding.
  Never reset the live checkout to repair private history.
- `atc run` drains compatible retained checks. It may reopen an
  undispatched normal job at the same pin. Once admitted, it can record
  results even if the worker who started it ends their session.
  A different runtime leaves
  that job queued. Use `atc run` in the submitting environment. Recovery
  identifies those job IDs under `requires_environment`, separately from
  work it can resume here. Inspect `atc jobs` for the original request IDs.
  Ambiguous executions are recorded as interrupted, and a final interrupted
  at any step requires a fresh request. Wait for surviving writers before
  cleanup. A canceled request continues to return exit 8 after later edits.
- Use `reconcile --preview` and `reconcile --apply PLAN` to reinspect a
  changed index or branch. Release claims first. Switching branches
  at the same commit preserves task history and requires fresh final
  evidence. Unrelated staged files remain protected. A new committed
  base can replace the prior one with no
  outstanding task tips, or when its tree matches the entire integration
  and all drafts are resolved. In the latter case ATC marks the old tasks
  landed. Landed tasks retain their history and can receive notes.
  Verify a historical revision with `atc check all --checkpoint TASK.N --wait`.
  Create
  a new task for follow-up changes. For a divergent or partial landing preserve the original checkout
  and review it separately.
- `restore 1.1 --preview` and `restore 1.1 --apply PLAN` append a new
  checkpoint with those task contents. The operation requires matching
  ancestry, untouched selected paths and the same Linux mount for the
  checkout, private state and every target. Separate bind mounts can
  prevent file exchange even on one device. Preview checks the mounts
  and live LFS rules. If it refuses, preserve the checkout and state.
  The operator can expose them through one mount and preview again.
  Check historical content with `atc check all --checkpoint 1.1 --wait`
  while waiting. That result covers the old checkpoint only.
  Atomicity is per file. Earlier inodes are
  retained under `restore/`. Restore notifies active readers whose observed
  file version changed, including the previous author. Read the new
  contents before claiming. If the generation write fails after a live
  file has changed, preserve both versions and the operation ID. Use
  `atc recover --preview` before editing or requesting another restore.
  See [restore journal details](../internal/restoreio/README.md).
- `clean` only releases proven disposable verification storage when idle.
  If an interrupted writer has no confirmed shutdown, ATC returns exit 4.
  `cleaned_slots` counts removed slots and `quarantined_slots` lists
  the preserved slot numbers. Inspect the writers before handling those
  directories. Contradictory writer and slot records stop cleanup before
  any removals. Preserve the verification directory and its registry
  together for inspection.
  History, logs, private pins, draft metadata and displaced files stay
  intact. Back up the entire private state with no running clients before
  moving or retiring it. Never prune pins by guessing from current tips.
- Follow [review and delivery](delivery.md) for signed ordinary commits,
  hooks, verification of the exported identity and separate remote
  publication. No other operation authorizes publication.

## Script contract

Pass `--json` to receive one versioned object per response. Common fields
are `version: 1` and `ok`. On failure, `error` contains `kind`, `exit`
and `message`. A failed check still includes its requests and receipts.
The raw client hook command uses its client's native envelope. A launch
uses the client's own terminal. Read, diff and logs intentionally expose
their requested contents. Keep those out of unattended diagnostics.

| Exit | Error kind | Meaning |
|---:|---|---|
| 0 | — | Successful operation, or durable admission for an asynchronous check |
| 1 | `assertion` | Failed quick check, failed assertion or timed-out check |
| 2 | `usage` | Invalid command, path selection or arguments |
| 3 | `prerequisite` | Missing setup, untrusted configuration, absent pin or failed preparation |
| 4 | `conflict` | Ownership conflict, stale preview, moved base, busy final or blocked operation |
| 5 | `stale_final` | A final can no longer certify its inputs |
| 6 | `internal` | Storage, infrastructure or unexpected execution error |
| 7 | `invalid_input` | A normal check ran against invalidated verification inputs |
| 8 | `canceled` | A verification request was canceled |

## Limits to plan around

ATC uses local Linux filesystems with advisory locks and owner-only private
state. Grant workers compatible access to the same checkout. Ordinary
changes support single-link regular files up to 64 MiB each and up to
256 MiB captured per checkpoint. These limits count the small Git LFS
pointer. ATC streams its payload separately. Private Git responses and live diffs
are bounded at 128 MiB. Do not rely on hunk attribution, Git
content transforms other than standard LFS, submodules, sparse or shallow checkouts. File ownership
covers complete paths. Trusted editors and hooks cannot prevent arbitrary
same-account writers from mixing bytes between observations.

An empty read-only mount over the reserved `.git` name, as used by the
Codex command sandbox, does not by itself mark a nested worktree. ATC
still refuses to claim that name or traverse it. Keep the worker's writable
roots inside the actual project, with no concealed nested repositories.

This release supports one serialized verification slot and one code parent
per task. Separate initialized checkouts can use different toolchains and
dependency sets. Each has independent tasks and state. There is no automatic
cross-checkout task migration, unattended remote publication or untrusted
code sandbox in the CLI. See [client configuration](clients.md) for the
boundaries of each hook protocol.
