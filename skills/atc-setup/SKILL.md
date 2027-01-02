---
name: atc-setup
description: Set up or configure a project to use ATC for coding agents in a shared Git checkout. Use for requests like "setup this project to use atc", "enable ATC in this repo" or "configure atc.toml and agent integrations".
---

# Set up a project to use ATC

Carry out the setup in the requested checkout. ATC coordinates agents
editing the same live files. Workers claim files before editing, then
checkpoint reviewed changes into private Git history. A lead can check
each task, a dependency stack or the whole integration while editing
continues. A checkpoint leaves the user's branch and index alone.

## Inspect first

Run `atc version` and `atc doctor --json`. If the client cannot find
`atc`, try `~/.local/bin/atc` and tell the user which directory to put
on `PATH`. Work from the reported `root`.
Read the project's instructions, existing `atc.toml`, build manifests,
lockfiles, test scripts and CI configuration. Identify the real commands
and any staged, unstaged or untracked user work.

- ATC needs a Linux Git checkout with a committed base. If prerequisites
  are missing, explain the specific blocker. Never create a commit, change
  branches or clear edits to get through setup.
- All clients must share the same `ATC_STATE_DIR` if overriding the
  default. Keep it outside the checkout and Git metadata. For restore,
  the state directory and files being restored must be on the same
  Linux mount. Separate bind mounts can prevent restore even on one disk.
  Preserve existing state if the layout needs an operator decision.
- For an initialized checkout, run `atc status --json`. Respect claims,
  drafts, existing policy and pending work. Use ATC for version control.
  If state needs upgrade, recovery or reconciliation, preserve it and
  explain the indicated next step before attempting changes.

For a Git LFS project, inspect `git_lfs` in the doctor report and check
the versioned tracking rules. Standard v1 pointers require matching local
objects or expanded files. ATC imports media offline. Preserve edits
and report missing objects for retrieval from the authorized remote
or a backup. Include private LFS media in space and backup planning.
Check custom `lfs.storage` for overlaps with ATC state, working files
and Git metadata. Keep ordinary media separate from private history.
If `policy_issue` identifies an LFS pointer for `atc.toml`, preserve it.
Coordination can start with `atc init`. Have the operator expand and review
the policy before granting trust. Use `git lfs ls-files` for inspection.
Even an argument-free `git lfs track` can install hooks.
Shell hooks permit common read-only Git inspection. Use ATC for changes.

## Configure the checks

For a fresh project, create `atc.toml` in the root when you can identify
reliable commands. Preserve existing configuration and make only the
requested changes. Use the project's package manager and working
directories. A simple Go module might use

```toml
[quick]
command = ["go", "vet", "./..."]

[checks.all]
command = ["go", "test", "-count=1", "./..."]
```

- `quick` is optional live feedback. Choose a fast command that leaves
  source untouched. `checks.all` is the default verification profile.
  Use the exact lowercase keys shown. Keep profile names consistent.
  Use literal argument arrays. Set `cwd` relative to the project root.
  Run `atc quick` for `[quick]`. A command such as `atc check all`
  selects a separate `[checks.all]` profile. If the project has only named
  profiles, tell the lead to specify each required `--check NAME` when
  creating a task.
- Verification starts from a private pinned checkout. It cannot rely on
  uncommitted scripts or the live dependency installation. For a project
  with an npm lockfile, for example, define `[prepare.deps]` with
  `command = ["npm", "ci"]`, `inputs = ["package.json", "package-lock.json", ".npmrc"]`
  and `outputs = ["node_modules"]`. Add `prepare = ["deps"]` under
  `[checks.all]`. Include all relevant install inputs. Paths are relative
  to the root even with `cwd`. Keep secrets out of the file.
- If the test command is unknown, set up coordination and report what
  still needs a decision. Never invent a passing check.

## Connect clients and initialize

The shell workflow is enough to start. When the user requests editor
integration, review `atc hooks HOST` for each selected client, then
run `atc add HOST`. Use `codex` for Codex, `claude` for Claude Code,
`droid` for Droid and `agy` for Antigravity. `atc add` selects all four.
This adds project hooks and
the `atc-lead` and `atc-worker` guides. Preserve custom settings. If ATC
reports a conflict, inspect the file and propose a minimal merge.
Leave client trust and permissions to the user.

For a new checkout run `atc init` after preparing the local files. ATC
protects existing changes on import, including a newly created `atc.toml`.
Explain that this file can supply the live policy while still appearing
as an excluded edit. Point out hook files and their absolute executable
paths. Extra untracked files can block final verification. Follow the
project's policy for them without silently changing ignore rules.

Run `atc doctor --json` again. Review the actual commands, scripts,
installers and dependencies. Only grant trust with the user's approval
for that policy. Use `atc trust --digest HASH` with the reviewed
`config_digest`. If approval is missing, leave checks disabled and give
the user the exact command. Coordination works without a policy grant.

## Verify and hand off

Confirm `initialized`, the expected `checks` and `trusted` state, and
any requested client's `hooks` and `skills_current`. Run `atc board --once`.
Before trust, `quick_available` can be false even with `[quick]` configured.
Once approved, run `atc quick` if available and
`atc check all --workspace --wait` if `all` exists. Report which commands ran,
what they tested, any outstanding approval or setup failure, and which
files changed. Use the request ID from the check to inspect
`atc logs REQUEST` and `atc receipt REQUEST`. A silent command may have
an empty log. Confirm the result in the receipt.

Show the first real step without creating dummy work. A lead can use
`atc task add NAME --owner W1`, then the worker uses the returned ID
with `atc --as W1 start ID` by itself and claims exact files before editing.
Give the worker the exact case-sensitive lead label for updates. The
default is `lead`. A solo task needs `task note ID TEXT --to lead` for
an update to reach that inbox.
`atc help lead` and `atc help worker` work without project hooks.
`atc remove` removes project integrations. `atc uninstall` removes the
user installation and executable. Neither is a project setup step.
