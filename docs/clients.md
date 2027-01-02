# Working with ATC clients

Every client can use the shell workflow. Project hooks add file-level checks
for supported editor tools. They can reserve the paths in one patch together,
report contention before a write, record reads and deliver inbox reminders.
Use explicit claims for commands, generators and tools that hooks cannot see.

## Install once per user

Run `make install` from the ATC source root. The default executable is
`~/.local/bin/atc`. To put it elsewhere, pass an absolute `BINDIR` and
ensure the directory is on your clients' `PATH`. If you copied the binary
or used `go install`, run `atc install` once. It also restores a missing
guide and can run outside a Git checkout. `make build` only builds `bin/atc`.

The installer writes the [setup guide](../skills/atc-setup/SKILL.md)
to two personal locations. Sharing a copy avoids duplicate definitions.

| Personal file | Clients |
| --- | --- |
| `~/.agents/skills/atc-setup/SKILL.md` | [Codex](https://developers.openai.com/codex/skills/), [Droid](https://docs.factory.com/harness/skills) and [Antigravity](https://antigravity.google/docs/skills/) |
| `~/.claude/skills/atc-setup/SKILL.md` | [Claude Code](https://code.claude.com/docs/en/skills), using [`CLAUDE_CONFIG_DIR`](https://code.claude.com/docs/en/settings) in place of `~/.claude` when set |

Open a new local agent session in a checkout and say **“setup this
project to use atc”**. The skill asks the agent to inspect the project,
choose meaningful commands, prepare the policy, run `atc init` and verify
the outcome. Check approval and client integration are separate decisions.
For a client that has not picked up the guide, ask it to read
`atc help setup`. Check for a disabled skill or a client-specific copy
shadowing the shared one. For a custom Codex profile, create the directory
named by `CODEX_HOME` before launching Codex. A remote agent needs access
to its own install.

## Set up one checkout

Install the `atc` binary at a stable path first. Review the generated hook
commands before installing them. From the checkout, choose one client or use
`all` to install all four.

`atc help lead` and `atc help worker` print the exact bundled skill
files without installing anything. Both work outside a checkout.

```sh
atc hooks codex
atc add codex
atc init
atc doctor --json
```

`atc add` writes client settings and copies the [lead](../skills/atc-lead/SKILL.md)
and [worker](../skills/atc-worker/SKILL.md) skills. With no host it selects
all four, as does `atc add all`. These are real project files.
The hook commands include the local path of the executable. Account for them
in the checkout's local-file policy before initialization. ATC does not edit
ignore rules or silently exempt new files from final verification.

| Client command and protocol | Project settings | Skills | File tools |
| --- | --- | --- | --- |
| [Codex](https://developers.openai.com/codex/hooks/) · `codex` | `.codex/hooks.json` | `.agents/skills` | Patches, including moves |
| [Claude Code](https://code.claude.com/docs/en/hooks) · `claude` | `.claude/settings.json` | `.claude/skills` | Read, Edit, MultiEdit, Write, NotebookEdit |
| [Factory Droid](https://docs.factory.com/harness/hooks) · `droid` | `.factory/hooks.json` | `.agents/skills` | Read, Edit, Create, ApplyPatch |
| [Antigravity](https://antigravity.google/docs/hooks/) · `agy` | `.agents/hooks.json` | `.agents/skills` | read_file, edit_file, write_file and legacy file tools |

Installation preflights all selected files. A differing file is left intact.
For existing settings, merge the groups from `atc hooks HOST` into the matching
events yourself and repeat `atc add HOST` to add the skills. Keep other
handlers and their ordering. Droid's standalone settings are unwrapped. If the
project already uses `.factory/hooks/hooks.json` or the `hooks` object in
`.factory/settings.json`, add the groups there to avoid shadowing that file.
ATC refuses symlink traversal and installation at the home directory root.
Each file is published without replacement. After an I/O failure inspect the
reported paths and repeat the command to complete any missing files.

## Remove integrations or uninstall ATC

Run `atc remove` from the checkout or a subdirectory to remove generated
hooks and bundled skills for all clients. This works before initialization
and without private state. `atc remove HOST` limits the operation to one
client. The original `atc install HOST` and `atc uninstall HOST` spellings
still mean `atc add HOST` and `atc remove HOST`, including for `all`.
Only the forms of `install` and `uninstall` **without a host** act on
the user installation. When scripting any of these four commands, an
explicit `--` and empty client list returns usage error 2. Omitting
`--` and all names still selects the command's normal default.

Remove manually merged ATC groups by hand. Codex, Droid and Antigravity
share skills, which remain while another of those clients still has
hooks or settings ATC cannot safely inspect. When removing
standalone Droid hooks, first review both fallback locations for
other ATC groups that would become active. [Droid discovers the
shared directory](https://docs.factory.com/harness/skills) and reports duplicate
definitions in `.factory/skills` as collisions.

To retire the CLI, first run `atc remove` in each project where you
want the hooks gone. Then run `atc uninstall` from anywhere. It removes
the two personal guides and recognizes unmodified copies of the bundled
guides and standalone ATC hooks in the supported clients' personal
directories. It checks the running file's identity and removes that
executable last. It never searches other projects or deletes other
copies of `atc` on `PATH`. Use `atc uninstall --keep-binary` if a package
manager owns the executable. From a source checkout `make uninstall`
targets the original install directory, so repeat any `BINDIR` override.

Neither removal command erases `atc.toml`, private history, drafts,
or the project database. Keep any files you have customized. When an
installed guide differs, compare it with `atc help setup`, `atc help lead`
or `atc help worker` and move your copy aside before retrying. ATC removes
only empty skill directories and leaves other files in place.

## Upgrade the client files

Keep the binary path stable across upgrades. If it moves, `atc remove`
can still recognize complete generated hook files with the old absolute
path. Review `atc hooks HOST` and re-add the integration at the new path.

When upgrading the guides, compare them against the installed copies.
For example, from a Codex project root use the following read-only checks.

```sh
atc help lead | diff -u .agents/skills/atc-lead/SKILL.md -
atc help worker | diff -u .agents/skills/atc-worker/SKILL.md -
```

When removing a personal installation, ATC checks the default Codex
and Claude Code profiles as well as custom configuration directories.
Resolve any manual hook references before removing the executable.

Keep local instructions intact. If the guides are changing, remove unmodified
project copies with `atc remove` and personal copies with
`atc uninstall --keep-binary` using the old version, then install the new
files after review. If locally customized, merge the desired changes by hand.

**Review client trust separately.** The installer and launcher never change
trust, add writable directories or bypass approvals. Check the client's own
settings for hooks that are disabled or waiting for review. Confirm the actual
hook source in linked checkouts. The `clients` section of `atc doctor --json`
reports executable availability, file presence and recognized handler groups.
`skills` records whether both expected files are readable.
`skills_current` also checks that the installed content matches the
bundled skills and that Droid has no duplicate definitions. If present,
`skill_issues` identifies missing, unreadable, different or duplicate
files without printing their contents.
It cannot establish that a client loaded or ran them. A sandboxed worker needs
access to its checkout and ATC's private state. Use the same absolute
`ATC_STATE_DIR` outside the project for all participants when overriding the
default. Project check policy in `atc.toml` has its own trust decision.

## Bind and use a worker

Start an installed client normally, or explicitly launch one with a label.
Options after `--` go to the selected client unchanged. Launch preserves the
terminal and exit status, sets `ATC_AGENT` for the new process and clears any
inherited `ATC_SESSION`. It uses the selected executable on PATH and refuses
a client executable inside the project.

```sh
atc --as W1 launch claude -- --version
```

Give each active worker a distinct label. In the client's shell, start with a
standalone literal command for the assigned label and task. For example,

```sh
atc --as W1 start 12
atc --as W1 read src/session.ts
atc --as W1 claim src/session.ts test/session.test.ts
```

The pre-tool hook reads the label from a direct `atc --as W1 ...` invocation.
For a literal start it also recognizes `atc start 12 --as W1`.
A single labeled inspection can bind the client. A group of read-only
inspections naming several workers leaves the choice open. Keep each
worker in its own client. A replacement must identify one worker
unambiguously. Run the replacement start by itself.
It never evaluates the shell script. Use the same label on subsequent calls.
A prompt, a shell variable, a quoted command example and the launcher's
environment alone do not bind a hook session. The opaque binding includes the
client family, native session and child identity when present. For an LFS
edit, ATC checks the original file identity and the Git representation
chosen by its tracking rules. A post-write callback additionally needs
its original call and matching claim generation to renew a lease. When Droid supplies only a message ID, the adapter combines
it with a fingerprint of the tool parameters to distinguish edits in that
message. Identical calls within one message may be indistinguishable. Start a
fresh edit if ATC reports a replay. If the client provides no correlation ID,
claim paths in the shell first. Such callbacks cannot renew leases.

Inspect `atc --as W1 inbox` and acknowledge a handled notice with
`atc --as W1 inbox --ack N`. Reminders and board refreshes leave notices
pending. Use `atc --as W1 task note 12 "Ready" --to W2` for a nonblocking
message. To notify the default lead use `--to lead`. Labels match exactly.
`task ask` stops the whole task until `task answer`. Review your
own live files with `atc --as W1 diff --mine`. A checkpoint automatically
ends the captured claims. Consult `status --mine` for remaining work.
For a change in ownership use the handoff workflow. Use a fresh
native session for a replacement worker. To take over the same label,
have the previous worker release its claims or stop. In the fresh client
run `atc --as W1 start 12 --new` as the first labeled command. Its hooks
stay pending until the new session starts. If the previous worker had
active claims, retry that command after release. In an already bound
client use `atc --as W1 start 12` to resume or switch tasks.

A native client whose binding has been retired cannot use `--new` to
reattach. Start a fresh client or subagent. If the old worker has
stopped, use a normal standalone start. For a takeover of an existing
session, use the replacement procedure above.

A stopped or expired worker's changed files need review. Run
`atc --as W1 read FILE` once per draft, including any absent move source.
Use `atc --as W1 claim --review FILE...` for the group before editing.
Run from the checkout root to use paths as displayed.

## Read-only Git commands

The shell hook allows Git inspection, including `git status`, `git diff`,
`git log`, `git show`, `git ls-files`, `git branch --list`,
`git config --get` and `git lfs ls-files`. You can also inspect tags
with `git tag -n`, list sparse paths, use `git submodule --quiet status`,
and run `git bundle list-heads` or `git bundle verify`. Use a standalone
help flag for supported actions, such as `git commit -h`,
`git hook -h` or `git lfs fetch --help`. The hook also recognizes
`git lfs -v` and an attribute source such as
`git --attr-source=HEAD check-attr filter -- art/logo.bin`.
Other supported inspections include `git archive --list`, `git show-index`
and `git tag --verify v1`. Use `git lfs help` for general usage and
`git lfs clean --help` for a specific topic. These commands inspect
ordinary Git state or print usage. Use `atc status`, `atc diff` and `atc show` for private
task history, ownership and drafts.

Use `git lfs ls-files` to inspect tracked assets. Running `git lfs track`
without arguments can install hooks, so it requires a separate operator
action. Even inspection commands such as `git lfs status` can initialize
local Git LFS metadata on first use.

A recognized write anywhere in a parsed shell command still triggers a
denial. For example, `git status && git add .` is denied. A shell
command targeting a disposable directory can also trigger the write
rule. Use the project's local test fixtures for Git-write exercises.
Use ATC for writes, recovery and delivery. Unknown aliases, dynamic
subcommands and ambiguous forms may also be denied. The hook makes this decision without
executing Git. A read-only Git operation can still refresh Git's stat cache
or invoke locally configured tools. Keep project-specific restrictions in
effect. Existing generated hooks pick up this change when the executable
at their configured path is upgraded.

## Boundaries and troubleshooting

- The generated command invokes `atc hook HOST` with one JSON event on stdin
  (up to 16 MiB). It translates denials to the client's native pre-tool response.
  It never grants an approval, substitutes tool output or sets a trust flag.
  Antigravity receives reminders at `PreInvocation`. Other clients can receive
  them with post-tool context.
- For a disposable smoke test, issue a labeled start through the client, claim
  a file as a second worker, and ask the first worker to edit it through a
  supported file tool. Expect a denial naming the holder, no partial acquisition
  and no file change. Inspect `atc events` and both workers' inboxes. If the hook
  did not run, check project settings, permissions and the absolute binary path.
- The shell hook declines direct Git changes. It cannot
  enforce policy across arbitrary shell scripts, wrappers, tools or unrestricted
  processes. A missing or timed-out hook may leave the client free to proceed.
  Require every worker to use `atc` for version control and make explicit claims
  before shell writes. Use separately isolated execution for hard enforcement.
- A read hook samples the file after the tool returns. When the exact bytes
  observed matter, `atc read` returns and records the same captured version.
  Opaque callback keys provide correlation within a cooperative checkout.
  Workers with unrestricted access to the same user account can still modify
  files directly.

## Reproduce adapter validation

```sh
go test -race ./internal/clients/...
go test ./internal/clients -run '^$' -fuzz FuzzHook -fuzztime 20s -parallel 2
```

The Go suite sends synthetic native payloads through the generated hook
commands and real ATC binary in a temporary repository. It uses stand-ins to
test launcher argument forwarding. For additional local validation put the
built `atc` and all four native Linux executables on PATH and run
`sh internal/clients/integration/native.sh`. This optional check requires
Bubblewrap, Git and Python 3. It uses isolated temporary storage with no
network or user home access. Codex lists the personal and project skills
and untrusted hook metadata. Claude Code lists the personal skill during
initialization. A Linux file access notification verifies that Droid
reads the personal guide while listing tools. Antigravity validates the
guide under a temporary plugin manifest. These checks run without
inference. They do not measure automatic skill selection or hook delivery
in a live conversation.
