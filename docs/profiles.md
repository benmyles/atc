# Configuring checks

Put `atc.toml` in the project root. Start with the [Node example](../examples/atc.toml)
or a [local performance fixture](../experiments/perf/projects/). Without a policy,
workers can coordinate and checkpoint. Quick checks and verification require
approval of the exact file. Review scripts, dependencies and hooks that the
commands will invoke before trusting them.

```sh
atc init
atc doctor --json
# Inspect the file and compare its hash to config_digest from doctor.
atc trust --digest "$reviewed_digest"
atc --as W1 quick
atc check all --task 1 --wait
atc check all --workspace --wait
atc check all --workspace --final
```

`atc quick` runs the live `[quick]` command. `atc check quick` requires
a separately configured `[checks.quick]` profile. If a skip-smudge checkout
contains only an LFS pointer for `atc.toml`, expand the policy first and
review the commands before approving it.

Use `atc init --trust` after reviewing a new project. Changing the file changes
its digest and requires approval again. ATC reads at most 1 MiB from a regular,
non-symlink policy file. It rejects unknown settings. Keep secrets out of the
file, including command arguments, which are recorded in receipts.

## Example with two check profiles

This project has a Node package in `web/` and a Go module at its root.

```toml
lease_seconds = 300

[runner]
cpu = 4
log_bytes = 8388608
tools = ["node", "npm", "go"]

[quick]
command = ["npm", "run", "typecheck"]
cwd = "web"
timeout_seconds = 60

[prepare.web]
command = ["npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund"]
cwd = "web"
inputs = ["web/package.json", "web/package-lock.json", "web/.npmrc"]
outputs = ["web/node_modules"]
timeout_seconds = 300

[checks.web]
prepare = ["web"]
command = ["npm", "test"]
cwd = "web"
inputs = ["web/src"]
caches = ["web/dist"]
timeout_seconds = 600

[checks.all]
prepare = ["web"]
command = ["sh", "-ec", "go test -count=1 ./... && npm --prefix web test"]
env = ["GOMAXPROCS", "GOTOOLCHAIN"]
inputs = ["web/src"]
caches = ["web/dist"]
timeout_seconds = 900
```

Use the package manager's locked install command. Include scripts if your package
requires them, review their inputs and declare every installation output. Use
a command that runs fresh tests for profiles used at final verification. For
example, `go test -count=1` disables the Go test-result cache.

## Settings

Use lowercase names for ATC sections and settings, including `[quick]`,
`[checks.NAME]`, `[prepare.NAME]`, `[runner]`, `command` and `cwd`. Profile
and installer names are case-sensitive. For example, `[checks.Unit]`
defines `atc check Unit`. ATC rejects `[Quick]` and `Command`, even when
a lowercase entry is also present. Use an argument array such as
`command = ["go", "test", "./..."]`. The first argument names a program.
Run `atc doctor` after editing and review the new digest before trust.

| Setting | Meaning |
| --- | --- |
| `lease_seconds` | Claim lifetime after policy approval, 1 through 86,400 seconds. The default is 300. |
| `command` | Nonempty argument array with literal arguments. Specify a shell explicitly for pipelines or conditionals. A relative executable such as `./ci/test` in a private command must be tracked and executable. |
| `cwd` | Working directory relative to the project root, defaulting to the root. |
| `timeout_seconds` | Per-command wall time. Zero or omission selects 600 seconds. Maximum 86,400. |
| `env` | Names of settings to forward into this private command. Values and absences affect its identity. Quick commands already inherit the development environment. |
| `prepare` on a check | Ordered list of named installers. |
| `inputs` on a check | Additional paths to watch, including expected absences and ignored additions in named directories. ATC always checks every tracked file. |
| `inputs` on a prepare step | Watched paths contributing to the installation key. Omitting them forces a fresh installation each time. |
| `outputs` on a prepare step | Required files or directories owned by that step. Supply at least one. They must remain unchanged during the test. |
| `caches` on a check | Reusable scratch paths, such as `target`, `_build` or `dist`, for compatible runs of that profile. These may change during the test. |
| `runner.tools` | Extra executable names or absolute paths to fingerprint, particularly compilers invoked inside a script. |
| `runner.cpu` | How many CPUs from the process's Linux affinity mask the verification commands may use. Zero leaves affinity unchanged. |
| `runner.memory_mb` | Per-process virtual address space in MiB, applied with `/usr/bin/prlimit`. Zero leaves the limit unchanged. Allow room for the runtime's address reservations. This is not an aggregate resident memory limit. |
| `runner.log_bytes` | Combined installer and check log bound, 8 MiB by default. Zero selects the default. The maximum is 1 GiB. |

All input, output and cache declarations are literal project-root-relative
paths even if `cwd` names a subdirectory. Globs, Git administrative paths,
symlink traversal, overlapping outputs, and collisions with tracked files
are refused. Include workspace manifests, patches, local package paths and
install scripts in the input set. A missing file is represented by its absence.
An installer invoked through a tracked internal symlink always runs again,
including when a symlink names a parent directory.
ATC never fills it from the live checkout. A final refuses an ignored file that
appears at a watched path when the selected revision has no such input.

## Two environments

**Quick** runs in the live checkout and returns compiler output to the caller.
It inherits development settings, dropping Git and ATC overrides. It takes
no verification slot and earns no verification credit. Use
`atc --as W1 quick --resource build` when a tool needs exclusive access to a
shared live resource. `atc quick` selects `[quick]`. A check called
`quick` requires its own `[checks.quick]` definition. An unrelated live
failure can coexist with passing evidence for a saved task. Keep the
diagnostic and notify the worker holding that file.

**Checks** run on Linux in an independent Git checkout under
`verification/<slot>/` in ATC state. ATC fetches the exact private pin, checks
the requested commit and tree, and detaches HEAD. It removes undeclared
leftovers before reuse, including ignored files. A private home and temporary
directory keep package installations separate from live development.
Ordinary runs can retain native package-manager and compiler caches under
`.cache`, `.cargo`, `.npm`, `go`, `.hex`, `.mix` and `.local/state/jato`
inside that home. A final starts with a fresh private home, clears declared
build caches and runs every requested installer again. Some package
managers leave read-only directories, including those under `go/pkg/mod`.
On a permission failure, ATC can restore owner access to directories
inside the discarded scratch tree and retry. This step skips links and
leaves file permissions unchanged, including hard-linked files.

The verification environment uses a filtered absolute PATH, UTC, a fixed
locale and Git settings that disable inherited redirects, global configuration
and interactive prompts. It uses installed toolchains from `RUSTUP_HOME`,
`MISE_DATA_DIR` and `MISE_CONFIG_DIR` where available. Put actual toolchain
directories on PATH for reproducible builds. Declare any additional settings
needed by each command. In particular, an explicit external cache directory
survives private-home cleanup. Use a separate verification cache and choose
fresh-test flags accordingly.

This runner executes **trusted code** under your account. A command can still
open absolute paths, contact services or share external state. Run untrusted
work in an independently managed sandbox. Avoid passing passwords or tokens.
The private log masks literal values of explicitly forwarded settings with
sensitive names such as `API_KEY`, `PASSWORD` and `ACCESS_TOKEN`, including values
split across log writes. Transformed values or private data printed by
tools may still enter the log.

## Reuse and validation

Before every private command the runner rechecks its environment. It records
digests of selected executable contents and declared settings. An installation
key also includes the installer arguments, working directory, install inputs
and modes, platform and earlier prepare steps. Different check profiles can
share the same installer. The runner checks the current on-disk marker and
the identities, modes, sizes and timestamps of installed files. Changing a
lockfile from A to B and back to A requires reinstalling A. Missing or changed
outputs invalidate the marker. A previously successful installer still
needs its working directory on a warm run. Tool selection and effective
toolchain settings also contribute to the verification identity.
Preparation may write only its declared outputs
inside the checkout. Compiler caches can change during the check.

ATC compares Git metadata and tracked file contents, modes and filesystem
identities before preparation, after each installer and after execution. This
detects ordinary rewrites even if a command restores the original bytes. A
transient external write between observations can still escape detection.
Ordinary inputs are limited to 64 MiB each. For [Git LFS](operator.md#git-lfs),
ATC streams verified payloads from private storage into the detached
checkout before preparation. Every source validation compares expanded
bytes with the pinned pointer. Replacing a payload with its pointer
invalidates the result. When Git LFS is installed, the runner sets up
its clean command with separate temporary storage so Git diffs inside
a check can recognize expanded files. The temporary cache holds one copy
per distinct payload in the selected revision, including on warm runs.
This lets a check run `git lfs fsck` without relying on the developer's
cache. Changing or removing the helper can make a receipt outdated.
A tracking change can require fresh preparation even when the pointer
and an ordinary file happen to share a Git blob ID.

Internal tracked symlinks must
resolve to tracked content. Watched paths must be free of symlinks.
Submodules, other content-transforming Git attributes and hard-linked installation
files are unsupported.

Inspect `atc receipt REQUEST --json` for the exact recipe, revision, validation
method, installation identity, reused steps and phase times in milliseconds.
When setup fails, `exit_code` reports the failing installer status if
available. A missing exit status appears as -1, including when setup
finished its commands but never launched the check.
`result.outcome` describes the command. A zero exit can still have
`result.valid = false` when inputs change. Check current applicability
separately. `atc logs REQUEST` reads private output. A receipt may include
a first diagnostic line number and flags for truncation or redaction.
Terminal output streams the retained log. For JSON or a short byte range,
see [log paging](operator.md#verification-and-receipts). Errors writing a
log invalidate the run.

A Linux child supervisor terminates and reaps descendants on cancellation or
coordinator loss. A background writer left by a command invalidates the run.
ATC quarantines interrupted slots and uses a fresh path on recovery.
`atc clean` removes known inactive scratch directories after checking ownership
and locks. It preserves a slot when the supervisor could not confirm shutdown,
and retains logs, history and receipts. A confirmed failure to start a
command leaves a disposable slot for explicit cleanup. Inspect unconfirmed
writers before manually handling quarantined data. When `clean` returns
exit 4 with `quarantined_slots`, it lists their IDs and reports how
many other slots it removed in `cleaned_slots`.
