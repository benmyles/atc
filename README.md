# ATC

A local coordinator for coding agents working in one checkout. Agents use `atc` to claim files, record checkpoints and run checks. ATC uses native Git for history and SQLite for coordination.

**Linux release candidate 0.2.7** · The CLI implements a shared worker checkout,
private task histories, reviewed one-parent stacks and one supervised
verification slot. Start with the [engineering report](docs/report.md)
for results and limitations. The [six-hour bug hunt](docs/bug-hunt.md)
summarizes fixes and upgrade guidance. See the [operator guide](docs/operator.md)
for the workflow, the [engineering record](WORKLOG.md) for validation and
the [application study](docs/study.md) for measured results and failures.

The [ten-run study](docs/study.csv) is closed. Both ripgrep ports passed
139/139. On that pair ATC used 22.4% less team time and 6.3% more tokens.
The full study is inconclusive. Releases from 0.2.1 onward followed the
last team run and have separate validation.

Version 0.2.7 checks whether a restore can run before offering a plan,
checks local Git LFS upload destinations and preserves the distinction
between verified checkpoints and newer drafts. The
[second set of eight individual Codex sessions](docs/operations-usability.md)
covers partial handoffs, failed checks, restore and a blocked assignment.

Version 0.2.6 clarifies draft handoffs, note delivery, approval and final
verification. [Eight individual Codex sessions](docs/agent-usability.md)
exposed a missed lead message and a subdirectory path mistake. The release
also checks LFS tracking before previewing a checkpoint and checks branch
name conflicts before uploading media.

Version 0.2.5 improves [Git LFS](docs/operator.md#git-lfs) handling across
private history, verification, restore and delivery. It also fixes lease
expiry, queue recovery and [read-only Git commands](docs/clients.md#read-only-git-commands)
in client hooks. Review the [upgrade notes](docs/operator.md#set-up-a-project)
before changing the executable used by an active team.

## Try it locally

Build with Go 1.25 or later, CGO, a C compiler and Git with `--attr-source`,
`merge-tree --write-tree` and `check-attr --source`. The SQLite
driver includes SQLite. Python 3.12+ runs the disposable example.
Install Git LFS for projects that use it and to run the interoperability tests.

```sh
make build
python3 -I examples/demo.py "$PWD/bin/atc"
```

The example creates a new temporary repository, checks two task tips and
their integration, then reviews a dependency and verifies the resulting
stack. It also checks that a staged human edit survived. No remote or
model is involved.

## Install and set up a project

Run `make install` to install `~/.local/bin/atc` and the personal
[atc-setup skill](skills/atc-setup/SKILL.md) for Codex, Claude Code,
Droid and Antigravity. Keep the binary on `PATH`. Open a new agent
session in the project and say **“setup this project to use atc”**.
The guide walks the agent through finding real checks, writing `atc.toml`,
initializing the checkout and verifying the result. You decide whether
to enable hooks and approve the check policy.

| Command | Scope and effect |
| --- | --- |
| `atc install` | Install or repair the personal setup guide if you already have the binary. |
| `atc add [HOST]` | Add project hooks and the lead and worker skills for one client or all four. |
| `atc remove [HOST]` | Remove generated project integrations. Preserve `atc.toml`, private history, drafts and the user installation. |
| `atc uninstall` | Remove personal ATC integrations, then the running `atc` executable. Use `--keep-binary` for a package-managed install. |

For `add` and `remove`, choose `codex`, `claude`, `droid` or `agy`.
Omit the host for `all`. Review each `atc hooks HOST` before adding it.
Run `atc remove` in configured projects before uninstalling if you want
to clear their hooks. See the [client guide](docs/clients.md) for custom
settings, old command names, and upgrades. `make install BINDIR=/absolute/path`
changes the executable location and still installs the personal skill.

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
# Worker commands for an assigned task
atc --as W1 start 12
atc --as W1 claim src/session.ts test/session.test.ts
# Edit the two claimed files.
atc --as W1 quick
atc --as W1 diff --mine --stat
atc --as W1 diff --mine
atc --as W1 checkpoint -m "Reject expired sessions"
atc --as W1 status --mine
atc --as W1 task note 12 "Ready for review" --to lead
atc --as W1 done

# Lead commands
atc board --once
atc check all --task 13 --wait
atc check all --workspace --wait
atc depends 13 12 --preview
```

## Start here

Start in an existing Git checkout with a committed base. Inspect the
configuration before allowing commands to run. `atc init` alone installs no
hooks and runs no project code.

```sh
atc doctor
# Review atc.toml first
atc init --trust
atc task add auth --owner W1 --goal "Validate sessions"
atc task add dashboard --owner W2 --goal "Show account activity"
atc board --once
```

Use the task IDs printed by `task add`. Keep one `ATC_STATE_DIR` for all
clients in this checkout. Workers edit normal files, then use ATC for
version control. A release leaves changed bytes as a draft. An accepted
checkpoint releases only the selected claims. Export and publication both
require separately reviewed plans.

`atc help setup`, `atc help worker` and `atc help lead` print the bundled
guides even before installation. Use `atc help checkpoint` or
`atc task add --help` for command examples. A task
can name a directory for planning. Workers still claim individual files.
`start` lists that worker's claims, draft review requirements and commands.
The claim reply reports the lease. During long edits, extend it with
`atc --as W1 renew` before it expires.
Use the lead's exact label with `--to`. A note without it reaches only
other assignees. Use `task ask` for a decision that must stop work.
Use `atc board` in a separate terminal for continuous updates.

- [Operator guide](docs/operator.md) covers commands, JSON, conflicts, recovery and limits.
- [Configuration and checks](docs/profiles.md) covers trusted recipes, private installs and caches.
- [Clients and skills](docs/clients.md) covers Codex, Claude Code, Droid and Antigravity.
- [Review and delivery](docs/delivery.md) covers export, publication and interrupted operations.
- [Performance](docs/performance.md) reports direct and managed timings for four toolchains.
- [Release acceptance](docs/acceptance.md) maps the milestones to evidence and known limits.

- [Product design](ATC_DESIGN.md) includes the agent interface, feedback loop, verification policy and example workflow.
- [Native Git protocol](GIT_PROTOCOL.md) describes checkpoint admission, private storage, generation changes, recovery and export.
- [Implementation plan](IMPLEMENTATION_PLAN.md) and [assignment](START.md) define the acceptance cases.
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

The [Git experiment](experiments/native-git.py) creates disposable repositories. It checks independent and combined revisions, restacking, updating during a running check, stale writers, same-file contamination, changed test inputs and preservation of the human's staged and unstaged edits. It uses a synthetic ignored cache marker. The [harness tests](experiments/swarm/test_study.py) exercise scheduling, grading, scoring and simulated Codex sessions. `make test` runs Go vet and race tests. `make offline` also exercises the independent judge fixtures. Actual team launches use the cumulative ten-run ledger.

For a model-based exercise of the built CLI, use the
[workflow tests](experiments/workflows.py). They create disposable
checkouts with staged and unstaged human edits. They use no inference.
Failure stops the exercise and prints the path to the retained checkout.

```sh
make build
python3 -I experiments/workflows.py bin/atc --case files --steps 100 --seed 71
python3 -I experiments/workflows.py bin/atc --case moves --steps 12 --seed 91831 --object-format sha256
python3 -I experiments/workflows.py bin/atc --case stacks --steps 100 --seed 191
python3 -I experiments/workflows.py bin/atc --case clients --steps 4 --tasks 5
python3 -I experiments/workflows.py bin/atc --case queue --steps 12 --tasks 6 --seed 30711
python3 -I experiments/verification.py bin/atc --steps 50 --seed 71
```

The file model checks transfers, edits and restores. The move model
checks interrupted moves, duplicate files and handoffs. The stack model
checks exact ancestry, tree contents and the restack advice returned by
ATC. The client model launches local processes together, checks that
only one wins a contested file and retries every disjoint checkpoint.
Each client step is a full round across all tasks. The queue model
holds a check open while workers submit and cancel requests. It compares
the exact logs, revisions, results and notifications after release. The
[verification exercise](experiments/verification.py) tests two
dependent installers and checks their actual files and receipts. See
[longer exercises](docs/acceptance.md#workflow-exercises) for larger cases.
