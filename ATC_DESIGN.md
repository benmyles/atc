# ATC design

ATC coordinates coding agents in a shared development checkout. The worker interface is `atc`. Ordinary editors and language servers stay on the live files. A Go binary uses SQLite and the installed Git executable behind that interface.

This is the original design proposal. Use the [operator guide](docs/operator.md)
for shipped commands and the [acceptance report](docs/acceptance.md) for
implemented boundaries and test coverage. The [native Git experiment](experiments/native-git.py)
exercises the storage model. Delivery steps are in the [implementation plan](IMPLEMENTATION_PLAN.md).

## What a lead should be able to do

Give three workers independent outcomes, start them in the same checkout and walk away for twenty minutes. Come back to see which changes can ship independently, which depend on each other, where a decision is needed and what is still being edited. The lead should be able to replace a worker without reconstructing its work from chat.

A worker should need to know its task, which files it can safely edit and how to check the change quickly. The worker should never need to decide which other agent's changes belong in a commit or coordinate a repository-wide testing pause.

## The core design

**One shared development environment, one durable task per reviewable change, one reusable verification checkout to start.** Add a development worktree when a task needs an incompatible runtime or a competing version of the same files.

```text
     Human editors and worker sessions
          live checkout + LSP
           │                │
      quick feedback        │ selected edits
           │                ▼
           └────────► ATC CLI and client adapters
                       │                 │
                  SQLite             Private Git
                ownership          source revisions
                task graph         task checkpoints
                generations        integration commits
                jobs, results      retained object IDs
                       │                 │
                       └────────┬────────┘
                                ▼
                       Private check runner
                   prepare → run → validate
                                │
                                ▼
                 Evidence for the exact revision
```

Git implements object storage, trees, history, three-way merging and transport. ATC decides which edits belong together, who owns them and what evidence is current. SQLite records **which revisions count**. Source bytes live in Git and the working directory. The project's package managers install dependencies.

Workers use ATC for coordination, private history, changes and recovery. Client hooks allow common read-only Git commands for inspecting the ordinary checkout. Use ATC to inspect private checkpoints and drafts. The standard worker skill never asks them to stage files, change branches, rebase or push. Client adapters can refuse direct repository mutations where supported. This workflow convention does not prevent an unrestricted shell under the same user from running Git. An installation requiring hard enforcement needs isolated clients with no direct metadata write access and a separate trusted ATC process.

| Question | Unit | Meaning |
|---|---|---|
| Who can edit this now? | Claim | A time-limited reservation by one session |
| What has changed since a claim ended? | Draft | Uncheckpointed bytes in the checkout with an owner and a known starting version |
| What is the intended change? | Task | A durable outcome, dependency set and acceptance criteria |
| What did a worker contribute? | Checkpoint | A numbered, immutable private commit with task and worker attribution |
| What belongs together? | Integration generation | One base, an exact set of task tips and their combined revision |
| What actually passed? | Receipt | An exact revision, command, environment and outcome |

## How a lead plans the work

A task has a stable ID, name, goal, acceptance criteria, primary owner, optional collaborators, expected paths and required checks. Its identity survives reassignment and changes to its ancestry. A task can have several checkpoints. One worker can move between tasks. Sessions are replaceable.

Use three different relationships.

| Relationship | Example | What ATC does |
|---|---|---|
| Needs an answer | Dashboard needs an approved response shape | Block the dependent step until the answer arrives. Other steps can start. |
| Needs code | Dashboard imports the new auth client | Record a dependency and the exact lower checkpoint used as its parent. |
| Uses a shared resource | Two tasks regenerate one schema | Queue only the conflicting operation. Release the resource when it finishes. |

For one inseparable change, assign collaborators to one task with disjoint claims. For independent changes, start each history at the same base. A dependency makes the upper task reviewable on top of the lower one. Reject cycles. Surface the difference between declared dependencies and actual ancestry.

### Give each worker the next useful action

`atc next` shows ready tasks, the first blocker for each waiting task, and the smallest action that could unblock someone. Favor tasks that unblock several others, then waiting time. Expected paths warn about contention without reserving every file in advance. The lead chooses assignments.

At handoff, include the goal, last checkpoint, outstanding drafts, a brief worker note, the last relevant failure and current blockers. The next worker reads each path separately and reclaims the reviewed group together before editing. Display checkout-relative file names and explain how they resolve when the worker starts in a subdirectory. When a lower task changes, mark dependent work as based on an older revision. Offer a reviewed restack and recheck the affected tips. Retain current results for unrelated branches.

Start with a lead and existing client sessions. An editor hook, terminal agent or human at a shell uses the same protocol. Worker launch and supervision can be added without giving the scheduler permission to create agents, publish changes or reorganize the workspace on its own.

## A day in the workspace

These proposed commands assume a trusted project configuration and permission to make local checkpoints. The lead creates two tasks. For illustration their IDs are 12 and 13.

```sh
atc init
atc doctor
atc task add auth --owner W1 --goal "Validate sessions"
atc task add dashboard --owner W2 --goal "Show account activity"
atc status --watch
```

The client binds W1 to a session. A shell can supply the label explicitly.

```sh
atc --as W1 start 12
atc --as W1 read src/session.ts
atc --as W1 claim src/session.ts test/session.test.ts
# Edit in the shared checkout.
atc --as W1 quick
atc --as W1 diff --mine
atc --as W1 checkpoint src/session.ts test/session.test.ts -m "Reject expired sessions"
atc --as W1 task note 12 "Ready for review" --to lead
atc --as W1 done
```

`checkpoint` records a coherent local change and ends the included claims after verifying the captured contents. `done` signals that the worker has finished. Refuse it with unresolved claims or drafts. The lead still reviews the evidence. Neither command publishes anything.

If a separate approval is required, [preview and apply the same selection](docs/operator.md#inspect-and-checkpoint) in place of the one-step checkpoint. A progress note goes to the exact label named by `--to`. Without it, the message goes to other task members. A blocking question pauses everyone on the task.

Alternatively, give a teammate an unfinished draft before saving.

```sh
atc --as W1 release
atc --as W1 handoff 12 --to W3 --note "Cover clock skew in the expiry test"
# The new owner reviews both drafts before reclaiming them.
atc --as W3 start 12
atc --as W3 read src/session.ts
atc --as W3 read test/session.test.ts
atc --as W3 claim --review src/session.ts test/session.test.ts
```

The lead can request verification while edits continue.

```sh
atc check all --workspace
atc check all --task 13 --wait
atc check all --each
atc history --task 12
atc show 12.3
atc explain 13
```

`--workspace` selects the current complete integration. `--task` selects the task tip with its actual ancestors. `--each` requests one run per active task tip. Tasks without checkpoints appear as untested. `show 12.3` retrieves checkpoint 3 of task 12 even if the task has since been restacked. `explain` reports blockers, excluded drafts and why an earlier pass might be outdated.

Use request IDs for waiting, logs and receipts. A single job can serve several requests. A final checks the current inputs afresh. Its pass label leaves task completion, review and publication as separate decisions.

### The lead's view

In this example W1 has started a follow-up edit and a third worker has picked up a search task.

```text
atc   checkout storefront                         2 active    1 needs a decision

TASK         WORKER  LIVE                         VERIFIED REVISION
auth         W1      editing session.test.ts      91ac02   PASS   newer draft
dashboard    W2      checkpointed                 e06237   FAIL   missing validateSession
search       W3      editing 2 files              -        no checkpoint

WORKSPACE    5a8fb6   PASS   auth@91ac02 + dashboard@e06237
EXCLUDED     W1 and W3 drafts
DECISION     dashboard passes with auth present and fails on its own
             inspect the missing import or declare a dependency on auth
```

The disagreement is useful evidence. ATC can show the first failure, differences in task membership and relevant changes. The lead decides whether to remove the accidental dependency or make it explicit. A passing combination alone cannot establish causality.

```sh
atc depends 13 12 --preview
# Apply the reviewed plan using the identifier returned above.
atc depends 13 12 --apply "$plan"
atc check all --each
atc check all --workspace --final
```

Here task 13 depends on task 12. Show exactly which checkpoint of 12 the dashboard requires. Review the lower task first. Final verification waits for its result and refuses a busy checkout. It compares live inputs with the private integration revision.

## Editing without losing work

### Claims and observations

- Bind the client and session ID to a worker and task. Give every claim a generation number. A late hook from a previous session cannot renew or release another generation.
- Reserve all requested project-relative paths in one transaction, including both ends of a rename. Reserve new paths as absent. Detect file and directory replacements. Require explicit claims for generators and shell writes that hooks cannot see.
- A recorded read stores a content fingerprint. If that version changed before a claim, return the changed paths and require a fresh read. Return conflicts immediately with the holder, task and a way to subscribe to release.
- Start with file-level ownership. Splitting hunks is a review operation. Two editors can overwrite each other's work even when they intended to edit different lines.
- A clean release frees the path. A changed release frees the writer's lease and leaves a task-owned draft with its original baseline and current fingerprint. Another task must arrange a handoff or wait for a checkpoint before building more work into that file.
- Lease expiry, a stopped agent, an unclaimed write or an unexpected fingerprint puts affected edits in **needs review**. Preserve the live bytes. A designated worker can inspect and resume. Automatic expiry never creates a commit.
- Show uncommitted work present at startup separately as pre-existing. A claim grants editing permission only. Keep mixed human and agent changes out of automatic checkpointing until their ownership is resolved explicitly.

The shared checkout is cooperative. The hook layer can enforce supported editing tools. Other processes can write directly. Detect drift at claim, checkpoint and final verification, and report the limits of that detection. A watcher can accelerate discovery. Its silence cannot certify a clean tree.

### Fast worker feedback

Keep language servers attached to the live checkout. An agent with no editor integration can use `atc quick`. Run the project's existing fast command in place, scoped to the package where possible. Keep the claims and return compiler diagnostics directly to the caller. Never wait for the integration queue.

Two workers can use the same compiler service or contend on a build directory. Serialize only the conflicting resource when needed. A diagnostic on another active draft should show its owner. These live results help a worker iterate and carry no verification credit for a committed branch.

### When to isolate a worker

Prefer the shared checkout for ordinary compatible changes. Offer a separate development checkout before starting a task when it needs a different toolchain, an incompatible dependency set, a competing implementation or a destructive migration. A shared dev server or database can require a separate port or data directory too.

For a common lockfile update, give one task ownership of the manifest, lockfile and live dependency installation. Coordinate a short maintenance window for tools using that installation. Workers can still edit unrelated files. A materially incompatible runtime belongs in its own worktree. Verification always uses its own installation.

## Native Git history

```text
                    imported base B
                   /               \
             task 12             task 13
         12.1 → 12.2 → 12.3       13.1
                      \            /
                 integration generation 8
                            │
               pinned private verification

          live checkout = integrated files + drafts
                        + any external changes
```

A checkpoint takes a nonempty set of owned paths from a frozen preview. A private index starts at the task's tip. ATC writes exactly the reviewed contents, constructs a Git commit and checks the resulting diff. It then composes the selected task tips in the private repository and records a complete generation in SQLite. The [native Git protocol](GIT_PROTOCOL.md) specifies the comparison rules, object retention, crash boundaries and export behavior.

**Owning a path is different from owning all its contents.** Suppose 12 changes the top of a file and checkpoints it. Later 13 edits the bottom. Copying the file into independent task 13 would also copy 12's edit, even if Git reports a clean merge. Compare the path in the task tip, the integration and the original clean claim baseline, including type, mode and absence. When they disagree, require a handoff, explicit dependency or separate review. Start with whole files. Never guess hunk attribution.

### The live Git boundary

Ordinary checkpointing leaves the live branch, HEAD, index and files alone. The human's staged edits stay staged. Ordinary Git status can therefore show a change that ATC already checkpointed. `atc status` and `atc diff` show the remaining drafts relative to the integrated revision. `atc diff --task 13` shows the task's contribution relative to its pinned parent. Flag outside changes and base movement. Suspend unsafe operations until reconciled.

### Review and delivery

```sh
atc review
atc restore 12.2 --preview
atc export --task 12 --preview
atc publish --task 12 --preview
```

Restoration proposes a new checkpoint and a checked update of the selected paths. Export proposes an ordinary review branch in a separate checkout. Publishing proposes a remote operation against that approved export. Preview is read-only. A mutating action requires separate approval for the exact plan. Local checkpoint creation never implies consent to overwrite a draft, push, create a PR or land a branch. Never reset or clean the human checkout to make status look clean.

## Verification as evidence

### Choosing exactly what to test

| Target | Pinned input | Question answered |
|---|---|---|
| Task | A particular task checkpoint and its ancestors | Does this change work with its declared prerequisites? |
| Stack | Every required task tip in dependency order | Can each change be reviewed at its own step? |
| Workspace | Integration commit and exact membership from one generation | Do the checkpointed changes work together? |
| Landing candidate | An approved export integrated with a pinned target | What would reach that target? |

An upper task passing does not certify its parents. The task graph and integration snapshot come from one SQLite read. Record full object IDs. Enqueue a job with durable pins before acknowledging it. Never substitute a newer tip at execution time. A changed target can require new evidence even if the source trees match.

### Running checks

Start with one serialized runner and one reusable private repository at a fixed path. Fetch only the selected history from ATC's private store. Check out the pinned revision detached, with its own index. Clear inherited Git redirect variables. Keep live checkout paths out of the environment and executable lookup. Validate the checked-out revision and required inputs before preparation, after preparation and after execution.

A private Git repository isolates ordinary source edits. Commands can still reach absolute paths, services, shared caches and external data. Declare these dependencies. Diagnose symlinks into live sources, nested repositories, submodules, Git LFS and unsupported filters. Fail closed for required inputs that cannot be reproduced. Run only trusted project commands. A separate sandbox is needed for untrusted code.

| File class | Policy |
|---|---|
| Committed sources, scripts and lockfiles | Obtain from the pinned revision and check for unexpected mutation |
| Required ignored files or local configuration | Provision explicitly from a declared source, record a safe version identifier or decline to certify |
| Installed dependencies | Prepare privately with the package manager |
| Compiler outputs | Retain compatible caches across runs |
| Undeclared leftovers | Remove only in a proven ATC-owned runner or rebuild that runner |

Do not copy the live `.git`, symlink the live dependency tree or trust ignored files merely because they survived checkout. Check for path collisions when a tracked item becomes a cache or the reverse. After a crash or uncertain cleanup, rebuild the disposable runner before reuse. If a check writes a source input, retain its process result and deny verification credit. Prefer read-only inputs with explicit writable outputs when a supported execution environment can enforce it. Hash comparisons alone miss a temporary write that is reversed between observations. State the validation method on the receipt.

### Scheduling

The lead can request checks explicitly. An optional policy can schedule focused checks on checkpoints and combined checks after a short quiet period. Show pending work before spending capacity. Avoid automatic full suites on every save or release.

- Coalesce pending executions only with identical pinned inputs, commands, context and freshness requirements. Each requester retains a receipt.
- Supersede only obsolete, unstarted automatic jobs. Keep explicit requests and finals pinned. A newer edit never cancels a running normal check.
- Prioritize requested finals and checks that unblock other tasks, then apply fair ordering. Keep expensive package-manager and verification activity outside coordination transactions.
- Show queue, fetch, checkout, preparation, execution and validation time separately. Protect the worker feedback loop with a configurable CPU and memory budget before adding more runners.

### Results and freshness

An immutable receipt records the target, commit and tree IDs, selected tips or stack ancestry, base, profile, trusted configuration digest, command, toolchain and dependency identities, required external inputs, timings, log path, execution outcome and validation outcome. Redact sensitive values. Record the first actionable failure separately from the raw log.

A receipt is historical. Compute current applicability against today's task and environment. A changed task tip, base or recipe can make evidence outdated. An uncommitted draft adds a visible **newer draft** flag. A failed installation is a setup failure. A test assertion is a check failure. An altered source tree invalidates the evidence even if the command exited successfully.

**Ready for review** requires a current passing result for every required task or stack tip, no unresolved drafts for that task, no conflicts and visible dependency order. A separate workspace indicator shows integration health. A failing unrelated task must be visible without erasing a valid branch result.

**Final workspace verification** starts only when all managed claims are released, required changes are checkpointed, declared live inputs match the integration (including additions and deletions) and outstanding operations are reconciled. Record the request fingerprint and event sequence. Recheck at dequeue and completion. A new relevant claim, write, task or base movement, configuration change, missing input or verification-tree mutation makes the final stale. Keep diagnostics and never silently retry. Require fresh test execution where the policy calls for it.

This proves a result for declared inputs and observed coordination events. It cannot prove the absence of every transient external edit or side effect.

## A project should configure very little

Keep team policy in a reviewed `atc.toml`. Keep machine paths, session bindings, grants and credentials local. Pin the trusted recipe before queueing a check. A change to a repository's executable policy requires review before automatic execution.

For a single-package Node project the proposed file could look like [this example](examples/atc.toml).

```toml
[quick]
command = ["npm", "run", "typecheck"]

[prepare.web]
command = ["npm", "ci"]
inputs = ["package.json", "package-lock.json", ".npmrc", ".node-version"]
outputs = ["node_modules"]

[checks.all]
prepare = ["web"]
command = ["npm", "test"]
timeout_seconds = 600
```

The same `all` profile can run on any target. Task selection is independent of the command. Projects with a native locked check such as `jato cargo test --workspace --locked` may need no preparation step at all.

- A preparation key incorporates the effective command, working directory, relevant file contents and absences, toolchain, platform, chosen install flags and declared environment. Include workspace manifests, patches, path dependencies and inputs consumed by installation scripts. If the inputs cannot be bounded, run the project's own ensure command each time.
- Invalidate the previous installation marker before changing outputs. Validate outputs and write the new marker only on success. Keep the marker for the installation currently on disk. Switching A → B → A must not resurrect A's old marker while B's packages are installed.
- The package manager must reject lockfile drift. Revalidate the private installation for finals and perform a clean locked install when validity cannot be established. Treat undeclared changes to managed inputs as an invalid run.
- Keep installation state local to each environment. Use the package manager's supported download caches where possible. Validate a project's existing fast path on real warm and cold runs before introducing another cache.


## Implementation shape

Build a Go CLI with SQLite and the system Git executable. No mandatory daemon, hosted service or filesystem migration. One project-wide lock serializes competing ATC history updates. Claims belong to individual checkouts. Keep writer transactions short and run external processes outside them. A separate runner lock covers setup, execution and cleanup. On recovery prove prior writers exited or quarantine the runner.

```text
~/.local/share/atc/<checkout-id>/
    state.sqlite         tasks, claims, generations, jobs, receipts
    objects.git/         private bare repository and retained pins
    verification/1/      disposable detached checkout, private .git
    logs/                per-job output and diagnostics
```

Resolve one canonical state directory outside the project. `ATC_STATE_DIR` can override the data root for an isolated trial. All clients in that checkout must agree on it. Record repository and checkout identities so a reused path cannot silently adopt another project. Verify ownership before cleanup. The database and private Git store are durable project data. Bound logs, job retention and unreachable objects separately.

The client protocol should be small enough for a shell, a Rex pane or an editor. `atc status --json` is a side-effect-free snapshot. `atc events --after N` resumes from a sequence number. A worker inbox delivers targeted handoff, expired lease, stale read and relevant failure notices with explicit acknowledgement. A board refresh must never consume a notice or extend a lease.

Keep the lead in control of task scope, dependencies, expensive checks and publication. Expose proposed actions with their reasons. Never infer permission to send messages, push a branch, open a PR or change an existing application's trust settings from a successful check.


## Delivery and validation

The [implementation plan](IMPLEMENTATION_PLAN.md) starts with the Git primitives and a single end-to-end agent workflow. The [experiment](experiments/native-git.py) exercises the hidden dependency, protection of drafts and staged changes, revision pinning and sequential edits on a shared file. It uses ordinary files and a cache marker. It does not measure compiler performance or safe operation under arbitrary external writers.

**Correctness and productivity are separate release decisions.** Run the [controlled swarm benchmark](BENCHMARK.md) against a matched Git control. Port four substantial, multi-file applications across Go, Rust, Elixir and TypeScript. Use Codex with one `gpt-6.2-sol` lead at `xhigh` and four `gpt-6.2-sol` workers at `high` in both arms. Smaller smoke tasks never enter the score. Include preparation, retries, failures and reviewer effort. Report regressions separately. Use at most ten live team runs for the initial comparison. Report observed differences and avoid broad claims from this small sample.

## Design choices

- Borrow parallel reviewable changes and a combined revision from GitButler, and durable logical identities and reusable check environments from Jujutsu. ATC owns the workflow and calls Git directly. Neither tool is a runtime dependency.
- Keep source history in Git. A second file store in SQLite would duplicate revision management. Earlier exploratory measurements of a SQLite mirror are not performance evidence for this architecture.
- Keep one live checkout for fast shared feedback. A permanent environment per worker multiplies installations. A filesystem snapshot can capture a half-edited task. Testing checkpointed inputs provides an explicit review boundary.
- Use native merge machinery and surface conflicts. Defer arbitrary history editing, automatic semantic conflict resolution, hosting and a custom transport.
