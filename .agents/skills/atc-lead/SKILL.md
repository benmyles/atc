---
name: atc-lead
description: Coordinate an ATC project across workers, review dependencies and handoffs, and verify private task and integration revisions.
---

# Coordinating a shared checkout

Use `atc` for history changes, recovery and delivery. Inspect `atc doctor` and
`atc status`. Initialize with `atc init` if needed. Project commands need
a reviewed, trusted configuration. Leave client trust and publication
under the user's control.

The shell hooks permit common read-only Git commands. Those show ordinary
Git state. Review private history and exclusions with ATC. For Git LFS,
check `git_lfs` in `atc doctor --json`. Keep the private media directory
in backups. Review the object IDs and sizes in `lfs_objects` for export
and publication. If `pre_push_may_upload_history` is true, review the hook
and any earlier public history it could upload. Check `policy_issue` before
trusting a pointer-only project. A changed Git LFS executable can make
prior checks outdated. Upload can succeed even if the ref update fails. Inspect
`atc recover --preview` before considering a new attempt.

Assign stable tasks by reviewable outcome. For tightly coupled work,
use one task with collaborators and divide responsibility by file.

```sh
atc task add auth --owner W1 --collaborator W2 --path src/auth/
atc task add dashboard --owner W3 --goal "Show account activity"
atc next
atc board --once
```

Use the returned IDs in place of 12 and 13 below. `--path` is a planning
hint. Give each worker a distinct label. Ask them to use `atc-worker`,
start their task, claim exact files before editing and checkpoint reviewed
changes. Use `task note` for communication. `task ask` blocks everyone on
the task until `task answer`. For a handoff, include the unfinished work,
latest failure and next step. Released edits remain drafts.

```sh
atc task note 12 "Check the expiry boundary" --to W1
atc diff --task 12 --live
atc explain 12
```

Inspect saved contributions after checkpointing. Check individual task
tips as well as the integration. A combined pass can hide a missing
dependency. If 13 needs 12, review `atc depends 13 12 --preview`. Apply
only the exact reviewed plan, then recheck the affected stack.
If a parent has moved, follow the preview suggested by ATC. A `--via`
checkpoint is an intermediate step. Follow `follow_up` and check again.
For a grouped `restack`, review every affected task in the preview.
If the suggestion names multiple parents, keep them together in one
preview and apply only after reviewing all the branches.
For a summary of file paths and line counts use `atc diff --task 12 --stat`
or `atc show 12.1 --stat`. Review the full diff before approving changes.

```sh
atc diff --task 12
atc check all --each --wait
atc check all --workspace --wait
atc review
```

For work in progress, `atc jobs` shows the running check first. Use
`wait_request` with `atc wait REQUEST`. Use the request ID for `atc logs`
and `atc receipt` too. Several requests can share a job.

Use `atc check all --workspace --final` after claims and drafts are
resolved. Report pinned revisions, exclusions and stale or invalid results
separately. Keep human edits intact. Review restore, export and publication
separately and act only with authorization. For continuous updates use
`atc board` in its own terminal.
