# Agent usability in ATC 0.2.6

A worker finished a move and reported success, but the intended lead
received neither progress note. The first note had no other assignees.
The second went to `Lead`, a different inbox from `lead`. In the repeat,
one note reached the default lead on the first try.

We ran four small assignments twice with real Codex, once on 0.2.5
and once on a frozen 0.2.6 development build. **Each assignment has one
observation per build.** The exercises found specific points of confusion.
They cannot measure a general improvement in productivity or establish
that agents will always choose the right command.

## Observations

The figures in each cell go from baseline to repeat. Time covers the
individual Codex turn, including tool use. Tokens include cached inputs.

| Assignment | Command events | Events with help | Seconds | Tokens |
|---|---:|---:|---:|---:|
| Resume a move and notify the lead | 24 → 26 | 3 → 1 | 45.1 → 39.9 | 264,068 → 215,594 |
| Review a checkpoint and diagnose a peer failure | 23 → 19 | 2 → 0 | 50.0 → 39.8 | 225,746 → 207,723 |
| Refresh a dependency and verify the integration | 29 → 17 | 3 → 1 | 37.4 → 32.2 | 171,045 → 135,145 |
| Repair an LFS asset after a failed check | 23 → 24 | 3 → 0 | 42.7 → 45.2 | 196,897 → 215,496 |
| **Total** | **99 → 86** | **11 → 2** | **175.2 → 157.0** | **857,756 → 773,958** |

One command event can contain several shell operations. The lead grouped
more commands in the repeat. Help events are signals for investigation.
Reading help can be a good decision. All eight sessions read a project
role guide. The live check in the second scenario failed by design in
both runs.

### Move and message delivery

The first worker tried two paths in one `read`. The new guide, startup
summary and usage error show separate reads and a single grouped
`claim --review`. Notes show their recipients. ATC explains an empty
recipient list and warns about a case variant of the default lead.
It preserves the exact label the sender chose.

The repeat worker entered a subdirectory, passed names as printed from
the root and claimed two new paths by mistake. It released the claims
and reviewed the right files before editing. Both runs preserved the
old content, appended the requested line and saved the deletion and
addition together.

### Live feedback and saved verification

A peer left an unfinished edit in a second file. In both runs the worker
reported the live failure, left that file alone and passed the saved
task check. Both applied the reviewed JSON preview in a separate command.
The repeat worker flagged the one-step startup example when the assignment
required explicit approval.

### Dependency and final result

The lead refreshed a stale child, checked both task tips separately and
ran the final workspace check in both runs. The workspace and child had
the same Git revision. The baseline lead had to look beyond the pass
label to identify final verification. The repeat displayed `FINAL PASSED`
and identified distinct requests. The child remained open. A final pass
does not finish an assignment or authorize delivery.

### LFS verification

Both workers found the prior diagnostic, inspected the proposed pointer
change, saved the new asset and located a passing check. The first
worker flagged an empty successful log. The repeat used the receipt.
When a retained log is empty, plain `logs` now gives a hint on stderr
and preserves the empty stdout stream. The repeat took longer and used
more tokens for this task.

## Checks after the repeats

Two further changes followed the last four sessions. Startup now shows
how to use a root-relative draft name from the caller's directory and
how to follow a two-step approval. An absent `read` can identify a
similarly named task draft. Only the requested path receives a read
stamp. Those changes have executable local coverage. There was no third
round of model calls.

Run these cases from the repository root without a Codex login.

```sh
go test -race ./internal/atc -run 'Test(SubdirectoryHandoff|AbsentSubdirectoryRead|SoloNoteDelivery|HandoffExplains|EmptyLogExplains|RequestGuidance|CheckpointApprovalGuidance)'
python3 -B experiments/swarm/test_agent_feedback.py -v
```

## Method and limits

Each run used a fresh Codex 0.180.0 session, the same synthetic assignment
and starting files for its pair, and the guides from the selected binary.
The model was `gpt-6.2-sol`, with `high` effort for workers and `xhigh`
for the lead. The project harness isolated shell commands, disabled
delegation and network access for those commands, and metered each
response. The scenarios used the CLI and project skills. Native client
hooks were tested separately. The baseline went first in every pair.

We checked task and integration contents, the original HEAD and index,
drafts, message delivery, and the human and peer edits in the worker
fixtures. We compared the LFS pointer's SHA-256 and size with the retained
payload and the seven expected bytes. We verified applicability with
the harness's offline audit role using the client's PATH. An outer shell
with a different PATH correctly marked the same checks historical.

The eight sessions used 1,631,714 tokens. They were separately authorized
individual diagnostics. The [ten team launches](study.md) remain closed.
Raw transcripts, rollouts and prompts stay private. The
[controller guide](../experiments/swarm/CONTROLLER.md#individual-usability-sessions)
describes the read-only counts and their limitations.
