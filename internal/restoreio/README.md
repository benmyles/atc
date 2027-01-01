# Recovering a restore

ATC reserves a reviewed set of paths and pins the candidate and integration
before calling `restoreio.Apply` to write the selected live files.
The coordinator serializes history changes and publishes the new checkpoint
after all paths validate. Keep the SQLite intent and private directory together
until the coordinator confirms completion.

## Preconditions

The live paths and private project state must share one Linux mount that
supports `openat2`, `statx` mount IDs, `renameat2` exchange and no-replace
renames, file sync and directory sync. Cross-mount restores stop before
changing any live path. Choose a private `ATC_STATE_DIR` on the project's
mount before initialization. Only regular, singly linked files owned by the
user are replaceable. No parent component may be a symlink or nested Git
repository. Files must fit the Git store capture limit.

Each restore writes fresh files for additions and replacements. The reviewed
Git mode determines executability. Existing read and write permission bits
limit the replacement's permissions, subject to the user's umask. Git does
not capture ACLs, extended attributes, original timestamps or full Unix modes.
Projects relying on those should review how to provision them separately.

## How to inspect a stopped operation

Each file moves atomically. Interrupting a group can leave some files updated
and other files awaiting recovery. Pause writers to the affected paths. Read
the diagnostic, then inspect `atc recover --preview` before applying a recovery
plan. Preserve the operation directory outside the checkout. Its path is
`<project-state>/restore/<operation-hash>/`. A conflict during installation
reports the full private path for the affected file.

- `plan.json` binds the worktree identity and complete sorted change set.
- `*.before.json` maps each live `Path` to a random private `Payload` filename.
  Before an exchange the private file holds the staged target. After an
  exchange or deletion the private file holds the displaced original.
- `pending.json` precedes creation of any missing live directories.
  `*.active.json` binds the live parent before an individual file move.
  `*.after.json` records both observed entries after syncing the move.
- `applied.json` follows validation of the entire group. `finished.json`
  acknowledges the coordinator's SQLite commit.

The private side can contain a late editor save even if the live file looks
correct. Inspect both sides before resolving a mismatch. Preserve all versions
when uncertain. The implementation deliberately retains displaced inodes,
including any writes made through old editor handles. Size private storage for
both staged and displaced versions. Neither a missing marker nor an ambiguous
filesystem state justifies overwriting the current live file.

Before any live write, a changed source identity, content, index or path
policy invalidates approval. Recovery can retire that candidate without
touching the newer file. Once a write has started, recovery inspects the
recorded pair of live and displaced files at each path without performing a
move. ATC holds the operation lock from the last content inspection through
the SQLite transaction. It rechecks the metadata of both files and the
live parent just before committing. A late save
through the old editor handle or replacement of the live inode leaves the
operation pending for inspection even when the live bytes look correct.

## Validation

Run `go vet ./internal/restoreio` and `go test -race -count=1 ./internal/restoreio`.
Tests cover true subprocess loss around a live rename, simulated disk full
at five boundaries, stale inputs, open writers, in-flight replacements,
journal damage and repeat recovery. They do not simulate a power cut or
establish exclusion of arbitrary external writers.
