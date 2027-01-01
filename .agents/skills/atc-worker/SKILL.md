---
name: atc-worker
description: Edit, verify, checkpoint or hand off an assigned ATC task in a shared checkout.
---

# Working on one ATC task

Use `atc` for ownership, private history, changes and recovery.
Shell hooks permit common read-only Git commands where project rules
allow them. Ordinary Git cannot show your private checkpoints.
Edit the live files with normal tools. Replace W1 and 12 with
your label and task ID. Start in a standalone command so the client can
bind your session. Keep the literal label on subsequent commands.
Use `atc --as W1 next --mine` for your next step.

```sh
atc --as W1 start 12
atc --as W1 inbox
atc --as W1 read src/session.ts
atc --as W1 claim src/session.ts test/session.test.ts
```

Claim exact files together before edits, including new files, generator
outputs and both ends of moves. Directory hints on a task grant no claims.
Put `--` before filenames starting with a dash, after all options.
The claim reply gives your lease duration. Use `atc --as W1 renew` before
expiry during long edits. Use `atc --as W1 status --mine` to check time left.
If a file is busy, leave it alone. Use `atc --as W1 task note 12 "Ready"`
for updates or questions. Add `--to W2` for one worker. `task ask` pauses
the whole task until someone answers.
If `inbox --json` returns `more`, continue with `inbox --after SEQ`
using the returned `after`. Use `inbox --ack SEQ` for a handled notice.

For Git LFS, edit the expanded asset. A small text pointer may mean the
payload still needs to be fetched. Check with the lead before replacing
it. Use `git lfs ls-files` for inspection. Claim tracking rules and every
file being converted together. If a conversion would keep the same blob
and mode, preserve your work and ask the lead to review the base.
`atc diff` shows pointers. Review the asset itself and its SHA-256 and
size. Above 64 MiB, `atc read` records the version and returns a pointer
or `content_omitted` with LFS metadata in JSON.

On a stale read, use `atc --as W1 read FILE` on each changed path. Review
the current bytes, then retry the whole claim group before editing.
For an unclaimed edit, preserve it and tell the lead. `claim --review`
applies to a known draft on your task.

Use `atc --as W1 quick` for live feedback. It sees concurrent edits.
Choose a `[checks.NAME]` profile for pinned verification.
If `start` reports `quick_issue`, resolve the missing tool or directory first.
Use `diff --mine --stat` to check scope without printing source.
Review just your changes, then checkpoint with local authorization.

```sh
atc --as W1 quick
atc --as W1 diff --mine
atc --as W1 checkpoint src/session.ts test/session.test.ts -m "Reject expired sessions"
atc --as W1 status --mine
```

For two-step approval, use the same paths on both calls. Save and review
`checkpoint FILE... --preview --json` outside the checkout. Use
`checkpoint FILE... -m "Message" --apply @/absolute/path/to/preview.json`
for that exact reviewed file, even from a fresh shell. If it goes stale,
inspect the diff again. Run `atc help checkpoint` for details.

Checkpoint releases included files. Claim them again before new edits.
Before changing tasks, finish running tools and use `release` for
remaining claims. Released changes are drafts.
After handoff or interruption, read each draft with
`atc --as W1 read FILE`, then `atc --as W1 claim --review FILE...`.
For a moved draft, read both names, even an absent source. Reclaim both
in one command. Include both when checkpointing or releasing, even if
`diff --mine` shows just the destination.
For a numbered move group, release any remaining claims in that group
first. Read every path and reclaim the whole group together. Select
the intended pair explicitly in your checkpoint.
Preserve human edits and report unclear ownership to the lead.

When the entire task is complete and has no outstanding edits, use
`atc --as W1 done`. On a shared task, coordinate completion with the owner.
Report your checkpoint, feedback and remaining gaps. Leave export and
publication to the lead and user.
