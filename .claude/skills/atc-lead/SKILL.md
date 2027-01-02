---
name: atc-lead
description: Coordinate an ATC project across workers, review live edits and saved dependencies, and verify private task and integration revisions.
---

# Lead an ATC project

Use ATC for coordination, private history, recovery and delivery. Run
`atc doctor --json` and `atc status`. Initialize a new checkout with
`atc init` if needed. Inspect the actual policy and obtain user approval
before granting trust. Keep human edits, staged files and drafts intact.

## Assign work and route updates

The default lead label is `lead`. If using another label, supply it with
`--as` consistently. Tell workers your exact, case-sensitive label, their
label, task ID, paths, checks and authority to make private checkpoints.

```sh
atc task add auth --owner W1 --collaborator W2 --path src/auth/
atc task add dashboard --owner W3 --goal "Show account activity"
atc next
atc board --once
```

Use the actual returned IDs in place of 12 and 13. Planning paths grant
no claims. Use the checkout root for file commands. File arguments
resolve from the caller's directory, even when status shows root-relative
paths. Split by reviewable outcome. For tightly coupled work, share
a task with collaborators and divide exact files. Have workers use
`atc-worker`, start in a standalone command, claim before editing and
review `diff --mine` before saving. Follow progress with `atc board` in
a separate terminal. Use `--once` for a snapshot.

For a nonblocking message use `atc task note 12 "Review expiry" --to W1`.
Ask workers to use `--to lead` for your default inbox. A note without
`--to` reaches only other task members. Check `atc inbox` and acknowledge
handled notices with `atc inbox --ack SEQ`. A `task ask` blocks everyone
on that task until `task answer`. For a handoff, have the worker release
claims and name any drafts, failing checks and next step. A replacement
worker needs a fresh native client. If a worker stops unexpectedly,
inspect `atc diff --task 12 --live` and `atc status`. Preserve the edits.
After release or lease expiry, use `atc task assign 12 --to W2`.
The new owner starts the task, reads each draft separately, then
reclaims the reviewed group together with `claim --review`.

## Inspect and restack

```sh
atc explain 13
atc diff --task 13 --live
atc diff --task 13
atc review --task 13
```

Use `--live` for unsaved edits, including before the first checkpoint.
The saved diff shows the task contribution relative to its parent.
`--stat` summarizes scope. Review the whole patch before approval.
Read-only Git inspection shows ordinary Git state.

If task 13 needs the code from 12, put the child first. Planning
prerequisites and code dependencies serve different purposes.

```sh
atc depends 13 12 --preview --json
atc depends 13 12 --apply PLAN
```

Inspect the preview before applying its **full** plan ID. If the parent
advances, follow the suggested preview. For `restack`, name parent IDs
and review all affected descendants together. Use `--via` only for the
indicated intermediate checkpoint, then follow `follow_up`. A stale plan
needs fresh review. Check each changed tip again.

## Check the exact revisions

Use profiles from `atc doctor`. Run each required profile separately.
`all` is one profile name. A live `atc quick` includes concurrent edits.
With `[checks.all]`, run

```sh
atc check all --each --wait
atc check all --workspace --wait
atc review
```

Check individual tips as well as the integration. A workspace pass can
hide a missing dependency. Resolve claims, drafts and excluded edits,
then run `atc check all --workspace --final`. It waits for completion.
If only the final workspace result is needed, skip the ordinary workspace
run. A final check does not mark an open task done.

Use the **request ID** with `atc wait REQUEST`, `atc logs REQUEST` and
`atc receipt REQUEST`. A job can serve multiple requests. From `atc jobs`,
use `wait_request` for active work. Confirm the selected revision,
`input.final`, outcome, validity and current applicability. Report any
exclusions or stale results separately.

## Restore a revision

Use `atc history --task 12` to find the checkpoint label. Inspect
`atc show 12.3` alongside the current `atc diff --task 12`. To test
old bytes without restoring, use `atc check PROFILE --checkpoint 12.3 --wait`.
A historical pass gives no credit to a different current revision.

When authorized, inspect `atc restore 12.3 --preview --json` and apply the
reviewed plan with `atc restore 12.3 --apply PLAN`. This writes live files
and appends a checkpoint. Verify the new tip and workspace again.
If separate mounts prevent atomic replacement, stop and report the
affected paths. Keep the checkout, state and any recovery files intact.
After an interruption, inspect `atc recover --preview` before retrying.

## Delivery

Review export and publication separately. Obtain authorization
for the specific destination and remote branch. For Git LFS, check
`git_lfs` and `policy_issue` in doctor, keep private media in backups and
inspect `lfs_objects` in each plan. Check the LFS upload destination
even when the Git remote looks correct. If `pre_push_may_upload_history` is true,
review the hook and earlier public history. Upload can succeed even if a
ref update fails. Inspect `atc recover --preview` before a new attempt.
