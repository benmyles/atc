# Building ATC

See the [acceptance report](docs/acceptance.md) for the executable checks
against these milestones, and the [operator guide](docs/operator.md) for the
current interface.

Follow the [product design](ATC_DESIGN.md) and [native Git protocol](GIT_PROTOCOL.md). The intended runtime is a Go CLI, SQLite and the installed Git executable. Use the same worker commands with a human, an editor hook or an automated client. The examples describe proposed behavior.

## 1. Prove a private task history

### 1A. Discover the checkout and import its base

Start a Go module with one `atc` binary. Give Git execution, filesystem capture, SQLite transactions and client event handling narrow interfaces. Keep agent-facing commands independent of Git syntax.

- `atc doctor` reports the live repository and worktree identities, Git version, required plumbing capabilities, state ownership, free space, unsupported inputs and trust decisions. Keep diagnostics available after setup failures.
- `atc init` imports a pinned committed base into a private bare repository. Classify existing staged changes, unstaged edits and new files as pre-existing. Do not install hooks, run project code or change the live repository without explicit approval.
- `atc status --json` returns a versioned, side-effect-free view of the project, sessions, tasks, membership, drafts and latest evidence. Distinguish the human's Git base from the current ATC integration.

**Acceptance** · Take a byte copy of the live index and record HEAD, refs and staged and unstaged contents before import. Verify all remain unchanged. Cover linked checkouts, unset or redirected Git variables, missing executables, path reuse and interrupted imports.

### 1B. Construct checkpoints and integration without live Git writes

Port [the local experiment](experiments/native-git.py) into integration tests. First implement internal operations on synthetic owned files. Make user-visible checkpoint actions available only once ownership and recovery are enforced.

1. Capture immutable file entries and use a fresh private index for each candidate. Support mode changes, addition and deletion. Preserve exact names through NUL-delimited Git plumbing.
2. Implement the task-tip, integration and clean-claim baseline comparison. Refuse empty selections, foreign paths, drafts changed since preview and unsupported transformations.
3. Build and validate the selected task tree. Compose the full generation deterministically. Exclude unrelated drafts. Test a same-file contamination case even when the underlying merge succeeds.
4. Pin each required revision and atomically select the accepted generation in SQLite. Compare the old generation on update. Simulate racing coordinators, a conflict, a stale preview and a lost reply. Check old checkpoint replay after a later generation.

**Acceptance** · Two ordinary tasks can be tested together and independently. An explicit dependency produces a new upper tip whose diff excludes the parent's contribution. Neither a stale writer nor a conflicted composition advances the current generation.

### 1C. Execute pinned checks

Resolve `atc check all --workspace --wait` and `atc check all --task 13 --wait` using the same task map. Start with one foreground runner and a trusted, self-contained check. Fetch an exact retained commit from the private store into an independent reusable repository. Use a detached checkout. Keep the live index and private source store out of commands' Git environment.

Record an immutable receipt with selector, membership, base, commit, tree, recipe, installation identity, environment, run status, validation status, diagnostic and timing. Keep command output separate. Treat a zero-exit process that altered a required source file as invalid evidence. Clean undeclared leftovers before reuse.

**Acceptance** · Advance the task after submission and during execution. Confirm the process sees the original pin and no unrelated drafts. Replay that revision. Distinguish a failed assertion from an invalid tree or an absent object.

## 2. Coordinate people and agents in the live checkout

### 2A. Persist tasks, sessions and drafts

Use SQLite with migrations, short transactions and explicit recovery states. Keep normal file contents in Git and the checkout. A useful initial model is below.

| Record | Key information |
|---|---|
| Project and checkout | Stable repository ID, canonical Git directory and worktree identity |
| Task and dependency | Stable task ID, goal, acceptance checks, task tip and checkpoint lineage, owner, collaborators, prerequisites and expected parent tip |
| Session | Client identity, worker label, checkout, current task, generation and last heartbeat |
| Observation | Session, canonical path, observed file type, mode and content fingerprint or absence |
| Claim | Unique checkout and path, owner, generation, baseline, expiry and waiting workers |
| Draft | Task, path, prior checkpoint, original baseline, last observed fingerprint and review state |
| Operation | Intent ID, action, selected changes, expected generation and pinned revisions, phase, result and reconciliation state |
| Job and receipt | Pinned inputs, scheduling reason, requesters, execution data, validation outcome and log references |
| Event and inbox | Monotonic sequence, affected entity, recipient, visible reason and acknowledgement |

Keep source paths normalized relative to the owning checkout. Reject paths outside it, reserved Git metadata and unsafe symlink traversal. Handle renames, deletions, executable-bit changes and paths with spaces. Detect unsupported path encodings and aliases before editing.

**Acceptance** · Two processes racing to claim overlapping path groups produce one winner with no partial acquisition. Wrong-generation hooks cannot renew or release the winner's lease. A changed file remains a draft after release. A stopped worker's edits are visible and recoverable.

### 2B. Connect the worker loop

Implement task creation, assignment, `start`, tracked reads, grouped claims, `quick`, `release`, handoff and inbox acknowledgement. Bind one client adapter end to end first. Add a shell path for all clients. Expose events with resumable sequence numbers. Start the board with read-only terminal output.

Use observed paths for targeted notices. Re-reading an unchanged file should be cheap. A command that changes a lockfile or installation can reserve a named resource. Give workers direct access to live diagnostics while the private runner is busy.

**Acceptance** · A worker can edit, run a fast command, release a draft and hand it to a different session during a long verification job. The job keeps its pinned version. A new worker receives the latest draft and relevant failure. Watching status consumes no notices.

## 3. Make checkpoints and verification reliable

### 3A. Expose safe agent commands

Implement `atc diff`, `history`, `show`, `checkpoint --preview`, `checkpoint -m`, `done` and `explain`. Permit a nonempty, verified selection from one task. Handle request IDs and the [recovery boundaries](GIT_PROTOCOL.md#publish-a-generation-locally). A failed intent preserves the draft. Test session expiry, path replacement and a concurrent human edit. A file with pre-existing staged and unstaged changes is protected even when the worker owns other files in the same directory.

Support a reviewed `atc depends` operation for one code parent. Check for cycles, preserve earlier versions and identify affected descendants and outdated evidence. Start with safe plans that preserve the live projection. Stop with an explicit reconciliation request for any plan requiring live writes.

**First useful release** · The lead can create tasks, observe a handoff, inspect the human's untouched staged changes, see integration pass and an independent task fail, then approve the correct dependency and recheck the stack. Every worker action uses ATC or normal editing tools.

### 3B. Prepare the environment and manage the queue

Implement the [example configuration](examples/atc.toml). Make each prepare step own declared outputs. Include the recipe, dependency inputs, runtime identity and declared settings in its key. Invalidate before installation. Only mark ready after checking outputs and confirming the step preserved source inputs.

Add an on-demand runner with a per-project execution lock. Persist accepted jobs, coalesce equivalent requests, handle cancellation and resume after a crash. Keep separate identities for a request and a shared execution. Never delete a work directory without proving atc owns it and checking for surviving writers.

**Acceptance** · Test interrupted setup, a lockfile change, switching dependency sets A → B → A, missing outputs, stale ignored files, disk exhaustion and an orphaned child process. During a blocked installer, another client can still claim and release an unrelated file.

### 3C. Make verification useful to the lead

Add `--each`, `--final`, the dependency order and the reasons a task is blocked. Show history and present applicability separately. Require current evidence for every required task tip. Display a passing combination and a failing component side by side.

Use consistent exit behavior for scripts. Distinguish an assertion failure, missing prerequisite, coordination conflict, stale final and internal error in JSON. Keep a failed command's raw diagnostic even if validation also fails.

**Acceptance** · A final with active claims refuses. A change while waiting in the queue, a claim acquired and released during the run, a changed base, or a mutation of a watched input prevents certification. A normal check still reports its command outcome. A different check profile cannot be credited with tests it never ran.

## 4. Add delivery and recovery workflows

- Implement `atc review` and an explicit restore plan with path-level preconditions. Restore into a new checkpoint. Simulate a crash on both sides of a live write and protect every unrelated draft.
- Export selected checkpoints to an ordinary review branch in a separate checkout. Verify scope, hooks, signing and the actual resulting tree. Test a rejecting hook, a hook that edits inputs and a base that moves during export. Keep remote publication separately authorized.
- Add client adapters for Codex, Claude Code, Droid and Antigravity using the same event protocol. Test a Rex board against read-only status and resumable events. Never have an agent fall back to direct Git commands to recover.
- Extend to isolated development environments, richer dependency graphs, source filters, submodules and parallel check runners after validating their costs and ownership boundaries.

### Performance and release validation

Use disposable copies of representative projects. Compare against the same command run directly with the same toolchain, package cache and hardware. Record cold and warm runs separately. Keep exact commands and versions with the measurements.

| Workload | Measure | Inspect for |
|---|---|---|
| Concurrent workers with checks idle and busy | Median and p95 claim, quick and release latency | SQLite contention, hook overhead and compiler resource conflicts |
| Five source changes in a large checkout | Queue, checkpoint, composition, checkout, prepare and validation times | Accidental full dependency walks or reinstalls |
| Elixir with Node assets | Warm build time, dependency refresh count and disk growth | Unexpected invalidation across profiles |
| Rust with Jato | Live feedback time, compiler reuse and fresh final test execution | Confusing cached test results with freshly executed tests |
| Several independent and stacked tasks | Time to detect a failing branch and result reuse | Stale parents, redundant executions and hidden dependencies |
| Long sessions with crashes | Job recovery time, private pin count and disk growth | Lost history, duplicate actions and stale runner processes |

Measure tail latency as well as medians. Protect correctness independently of speed. No lost edits, implicit publication, cross-task contamination, false pass or duplicated action is acceptable.

## 5. Run the controlled swarm study

Use the [benchmark protocol](BENCHMARK.md) and [Codex driver](experiments/swarm/codex_team.py). Match one `gpt-6.2-sol` lead at `xhigh` and four `gpt-6.2-sol` workers at `high` in each arm. Verify model routing, sandbox boundaries and accounting on the host. Build the independent judges and the ATC binary. Use known-good and faulty submissions and simulated sessions for rehearsal. Freeze the build, harness, pinned sources, prompts, budget and decision criteria before starting live trials.

Cap the entire effort at ten live team runs including pilots and retries. Use four matched pairs to compare gojq in Rust, ripgrep in Go, Credo in TypeScript and commitlint in Elixir. The fifth pair repeats ripgrep in reverse order with seed 71. The smaller exercises are offline smoke tests only.

Report correctness, elapsed time, tokens, setup, review effort and failures per application. Treat results as directional. Investigate weak results using traces, fix issues and repeat local validation. Preserve the measured results for the tested build. Do not start another paid evaluation without additional authorization.
