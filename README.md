# ATC

A local coordinator for coding agents working in one checkout. Agents use `atc` to claim files, record checkpoints and run checks. ATC uses native Git for history and SQLite for coordination.

**Status** · Design, working Git experiment and benchmark harness. The production Go CLI and independent port evaluators are still to be built. The example ATC commands below describe the proposed interface. No swarm speedup has been measured.

## What the lead sees

One task implements authentication. Another builds a dashboard that happens to use the new API. Testing the combined checkout alone would miss the dependency.

```text
12  auth           PASS   independently
13  dashboard      FAIL   missing validateSession
    workspace      PASS   auth@12.3 + dashboard@13.1
    excluded              W3's unfinished search draft
```

The lead can ask for a self-contained dashboard or record its dependency on auth, then verify both steps in review order. Workers keep editing during checks.

## How it works

| Surface | Responsibility |
|---|---|
| Live checkout | Workers share editors, language servers, fast checks and development dependencies. |
| Go coordinator and SQLite | Task identities, claims, drafts, handoffs, selected generations and immutable verification receipts. |
| Private Git store | Task commits and combined revisions built from selected, owned changes. Ordinary checkpointing leaves the human's HEAD, index and files alone. |
| Verification checkout | Tests exact retained revisions at a stable path. Keeps separate dependencies and compatible build artifacts. |

A release hands off edits. A checkpoint records a private revision. A check establishes evidence for that revision. Export and remote publication each require an explicit decision. Human Git status can still show checkpointed work. ATC reports drafts relative to its own integration.

```sh
# Proposed worker commands
atc --as W1 start 12
atc --as W1 claim src/session.ts test/session.test.ts
atc --as W1 quick
atc --as W1 checkpoint -m "Reject expired sessions"
atc --as W1 done

# Proposed lead commands
atc status --watch
atc check all --task 13 --wait
atc check all --workspace --wait
atc depends 13 12 --preview
```

## Start here

The [implementation prompt](START.md) is ready to give to a coding agent in this directory. It caps live benchmarking at ten team runs across the entire assignment.

- [Product design](ATC_DESIGN.md) includes the agent interface, feedback loop, verification policy and example workflow.
- [Native Git protocol](GIT_PROTOCOL.md) describes checkpoint admission, private storage, generation changes, recovery and export.
- [Implementation plan](IMPLEMENTATION_PLAN.md) breaks the Go CLI into testable increments.
- [Example configuration](examples/atc.toml) defines a Node project's live quick check and private preparation and test commands.
- [Controlled swarm benchmark](BENCHMARK.md) compares matched Codex teams on substantial ports of gojq, ripgrep, Credo and commitlint. Both use one GPT-6.2 Sol lead at `xhigh` and four GPT-6.2 Sol workers at `high`.
- [Contributor instructions](AGENTS.md) cover local work and verification.

## Run the local experiments

Use Python 3.12+ and a recent Git with `merge-tree --write-tree`. These commands run locally without an ATC binary, downloads or model calls.

```sh
python3 -I experiments/native-git.py
python3 -B experiments/swarm/test_study.py -v
python3 -B experiments/swarm/codex_team.py --describe
```

The [Git experiment](experiments/native-git.py) creates disposable repositories. It checks independent and combined revisions, restacking, updating during a running check, stale writers, same-file contamination, changed test inputs and preservation of the human's staged and unstaged edits. It uses a synthetic ignored cache marker. The [harness tests](experiments/swarm/test_study.py) exercise scheduling, grading, scoring and simulated Codex sessions. Live benchmarks require separate provisioning and authorization.
