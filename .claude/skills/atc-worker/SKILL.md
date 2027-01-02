---
name: atc-worker
description: Work on an assigned ATC task in a shared Git checkout. Use for claims, edits, draft handoffs, checkpoints and task checks.
---

# Work on an ATC task

Use ATC for coordination and version control. Ordinary Git inspection
cannot show private checkpoints. Replace `W1` and `12` with
your exact worker label and task ID. Labels are case-sensitive. Keep the
same literal `--as W1` on every call.

## Start and inspect

**Resolve an open question before starting.** If the task is waiting
for a decision, read `atc --as W1 explain 12` and `atc --as W1 inbox`
first. You can do both without starting. If authorized, run
`atc --as W1 task answer 12 "DECISION"`. Otherwise notify the decision
maker and wait. An inbox acknowledgement leaves the question open.

For an unblocked assignment, run `atc --as W1 start 12` **by itself**
before editing. To find your assignment, use `atc --as W1 next --mine`
and ask the lead if needed.

A stopped or replaced native client needs a fresh session. For a takeover
use `start 12 --new` as the fresh client's first labeled command, after
the old worker releases its claims.

```sh
atc --as W1 inbox
atc --as W1 status --mine
```

**Send updates to the intended inbox.** For the default lead use
`atc --as W1 task note 12 "Ready for review" --to lead`. Use the exact
assigned label if different. Without `--to`, only other task members
receive the note. A solo task can record it with no recipients.
Check the confirmation. Use `task ask` only to block everyone on the task
until an answer. For a paged inbox use `inbox --limit N --json`. While
`more` is true, pass the returned `after` to `inbox --after SEQ --limit N --json`.
Acknowledge just the handled notice with `inbox --ack SEQ` using that
event's sequence. A page cursor can refer to a different notice.

## Claim before editing

Run file commands from the checkout root to use paths exactly as shown.
Inside `src/`, pass `a.ts` for a displayed `src/a.ts`. File arguments are
relative to your current directory. Check the paths ATC actually claimed.

Claim exact files together, including new files and both ends of moves.
Planning paths grant no ownership. Put `--` before names beginning with
a dash. For ordinary work use `atc --as W1 claim src/a.ts test/a.ts`.

For a handoff, read **one path per command**, review the bytes, then reclaim
the whole group **in one command**. For a moved draft, include the absent
source, even when only the destination appears in the diff.

```sh
atc --as W1 read old.txt
atc --as W1 read new.txt
atc --as W1 claim --review old.txt new.txt
```

On a stale read, re-read each changed path separately and retry the whole
claim. Use `--review` only for a known draft on your task. If a move group
still has active claims from an interrupted edit, release your remaining
claims in that group before reviewing it. Leave busy files and unclaimed
edits intact. Notify the lead.
Check the lease in `status --mine` and run `atc --as W1 renew` before expiry.

For Git LFS, edit the expanded asset. Check with the lead before replacing
a pointer. Claim the rules and all conversions together. For one new
asset, a rule such as `/clip.bin filter=lfs diff=lfs merge=lfs -text`
in its directory's `.gitattributes` can keep the selection narrow.
Preserve existing rules and review which files match. A conversion that
keeps the same Git blob and mode needs separate base review. Inspect the
asset and the pointer SHA-256 and size in the diff. Above 64 MiB, `read`
can report `content_omitted` and LFS metadata in JSON.

## Review and save

```sh
atc --as W1 quick
atc --as W1 diff --mine
atc --as W1 checkpoint src/a.ts test/a.ts -m "Handle empty titles"
atc --as W1 status --mine
```

Use `quick` if configured. It sees concurrent edits. Preserve diagnostics
and notify the owner of an unrelated failure. Review the full diff.
Use the single checkpoint command when locally authorized. Select both
paths for a move. Included claims are released automatically. Reclaim
before further edits. Releasing unsaved changes leaves drafts. For
scripted selections, check the list before running the command. Omitting
all paths can save all changed claims. A bare trailing `--` with no
selection is rejected.

**If the assignment requires two-step approval**, skip the single save
above. Use the same paths and working directory both times. Save the JSON
outside the checkout where it persists across calls.
For example, in one shell call run

```sh
plan=$(mktemp /tmp/atc-plan.XXXXXXXX) &&
atc --as W1 checkpoint src/a.ts --preview --json > "$plan" &&
printf '%s\n' "$plan" && cat "$plan"
```

Inspect the complete plan. In a separate call replace `FILE` with the
printed absolute path, keeping the `@` prefix.

```sh
atc --as W1 checkpoint src/a.ts -m "Handle empty titles" --apply @FILE
```

A stale plan needs a new diff and preview. Never shorten an approval ID.

## Verify and finish

Run `atc --as W1 check PROFILE --task 12 --wait` once per required
profile listed by `start`. Use `all` only for a configured `[checks.all]`.
For a failed check use `logs REQUEST` and
`receipt REQUEST`. Use the request ID, even when several requests share a
job. A silent check can have an empty log. The receipt shows the outcome,
input validity and whether it still applies.

**For a partial handoff**, checkpoint only the finished files. A passing
check covers that saved revision. Review `status --mine`, then release the
remaining files and manual reservations. For example, if both are held,

```sh
atc --as W1 release src/later.ts --resource build
atc --as W1 handoff 12 --to W2 --note "Review src/later.ts and finish its tests"
```

Leave the task open. Notify the lead separately with `task note`.

When the whole task is finished and its claims and drafts are resolved,
coordinate with any collaborators and run `atc --as W1 done` without an ID.
Completion still leaves review to the lead. Report the checkpoint,
check request, result and gaps. Leave export and publication to the lead
and user.
