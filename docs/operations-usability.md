# Handoffs, checks and Git LFS in ATC 0.2.7

One lead reviewed a restore plan that could never run. The project state
and the target files lived on separate Linux bind mounts. ATC 0.2.6
reported this only when the lead tried to apply the plan. The development
build found it during preview. The second lead ran a historical check
without attempting the restore. Both kept the original work intact.

We ran four new assignments on each build. **Three of four completed on
each.** The restore stayed blocked in both live runs. A separate local
test exercised the successful path.

## Eight individual Codex sessions

Each cell shows 0.2.6 followed by the frozen 0.2.7 development build.
Times cover a single turn including tool use. Token counts include cached
inputs. A command event may group several shell commands.

| Assignment | Command events | Help events | Seconds | Tokens |
|---|---:|---:|---:|---:|
| Save one file and hand off a draft | 22 → 21 | 2 → 0 | 38.0 → 37.1 | 191,087 → 189,421 |
| Diagnose a failed check and verify two profiles | 23 → 21 | 0 → 0 | 35.9 → 40.4 | 197,177 → 187,644 |
| Restore an approved LFS revision | 25 → 19 | 5 → 2 | 61.6 → 60.0 | 250,095 → 157,880 |
| Resolve a decision and convert one file to LFS | 25 → 25 | 2 → 1 | 58.4 → 50.8 | 293,701 → 296,264 |
| **Total** | **95 → 86** | **9 → 3** | **193.9 → 188.3** | **932,060 → 831,209** |

The repeats included a slower two-profile check and a more expensive
conversion. Each assignment had only one observation per build, always
baseline first. These figures cannot establish a speedup or isolate the
effect of an individual change.

### One saved file and one draft

Both workers saved only the title, checked the new tip, released the
sidebar and a named resource, and handed the unfinished task to the next
owner. Both notified the default lead. We verified the saved file,
the original sidebar in the commit, the edited sidebar on disk and the
new owner's review requirement. A successful check of the saved revision
can coexist with a newer draft. The receipt summary and worker guide now
explain why the task still needs review.

### A request number different from the job number

The first two requests shared one execution. The failure was request 3,
job 2. Both workers found the diagnostic in the request log, edited one
file, checked the `format` and `layout` profiles on the new revision
and reported the original failure and both new requests to the lead.
The guide now shows how to use each required profile by name.

### A restore that cannot exchange files

The first lead tried to apply the preview, previewed again and inspected
recovery. The second lead received the mount diagnosis on the first
preview. Both verified checkpoint `1.2` successfully. Both also ran the
requested final check against the unchanged workspace, where it failed.
We checked the two distinct outcomes and the unchanged task tips.
A valid record of a failed final earns no verification credit.

With the checkout and state on one mount, a separate disposable exercise
restored `1.2` as `1.4` in SHA-1 and SHA-256 repositories. We removed
the ordinary LFS cache first. Both runs recovered the seven-byte payload
and matching text from private history, preserved the independent task,
HEAD and index, and passed the new task and workspace final checks.

### A blocked task with a paged inbox

Both workers used three pages of at most two notices, acknowledged only
the approval, answered the question and saved the asset and tracking rule
together. Each kept the existing rule-file comment, notified the lead
and passed the saved check. We compared the pointer's SHA-256 and size
with the seven expanded bytes in the checkout and retained storage.
The first rule also matches nested files of the same name. The repeat
anchored the rule to the requested file. The fixture had no second match.

The repeat had one extra rejection. The worker tried to start while
the decision was still open. After the live run, we changed `next`,
`status`, `explain`, help and the worker guide to put the inbox and the
authorized decision before startup. We tested this correction offline
with an owner and a collaborator. No additional live turn measured it.

## Reproduce the decisions offline

Run these from the project root. The tests create disposable repositories.
The separate bind mount case requires unprivileged bind mounts.

```sh
go test -race -count=1 ./internal/atc -run 'Test(PassedCheckpointWithReleasedDraft|NextQuestionBeforeStart|TaskQuestionRecoveryAndNotesPreserveFinal|RestorePreviewRefusesSeparateBindMounts|RestoreChecksBothSidesBeforeRecording)'
python3 -B experiments/swarm/test_agent_feedback.py -v
make build
python3 -I experiments/lfs.py "$PWD/bin/atc" --object-format sha256 --seed 77202 --steps 70
```

Each fresh Codex 0.180.0 session used `gpt-6.2-sol`, with `high` effort
for the workers and `xhigh` for the lead. The harness gave each pair
identical assignments and starting files apart from the corresponding
bundled guides. It disabled native hooks, delegation and shell network
access. Hook checks ran separately. We verified the eight closed usage
receipts, the private trees, task and check records, unchanged ordinary
Git state, note delivery, and protected human and peer edits. We checked
applicability using the harness environment. The
[controller guide](../experiments/swarm/CONTROLLER.md#individual-usability-sessions)
explains how to count signals without publishing private session data.

The eight turns used 1,763,269 tokens in total. They were a separate
usability exercise, as were the [earlier assignments](agent-usability.md).
The [ten team attempts](study.md) remain closed.
