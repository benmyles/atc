# Review, export and publication

An ATC checkpoint stays private. Delivery has two separate approvals. The
first creates ordinary local history. The second authorizes one remote branch
update. Treat the approval IDs as fingerprints of reviewed operations. They
provide no access control against another process with the same user account.

## Create a local review branch

Review the task, its ordered code dependencies, public messages and check
receipts first. In this example the imported live base is still current.
Choose an unused short branch name and a new directory outside all checkouts
and Git stores, including bare repositories. Its parent must already
exist and resolve without symlinks. Pick a branch without a prefix
conflict. An existing `review` blocks `review/auth` and an existing
`review/auth` blocks `review`. Siblings such as `review/search` can coexist.

```sh
atc review --task 12
atc diff --task 12
atc export --task 12 --branch review/auth --dest "$HOME/src/auth-review" --preview
```

Read the plan before giving approval. The task names become public commit
messages. The plan identifies the base and worktree, live index entries,
ordered task tips, public messages, per-step paths and tree IDs, destination,
branch and effective Git policy. The preview creates
no branch, checkout or index. In JSON output the approval ID is the top-level
`plan` value. Set `export_plan` to that reviewed ID and run

```sh
atc export --task 12 --branch review/auth --dest "$HOME/src/auth-review" --apply "$export_plan"
```

ATC checks the plan again, creates a detached linked worktree and reconstructs
one ordinary commit per task. Each step starts at the prior public commit.
Only approved file blobs enter the shared repository. Private checkpoint
commits, private merge commits and private refs stay in ATC. Existing staged
and unstaged files in the development checkout stay in place.

Ordinary Git runs the project's hooks and configured commit signing. ATC
checks the actual parent, message, author and committer, tree, file modes and
working bytes. It verifies required signatures with Git. A changed hook,
rejected commit, edited source, stale base or unexpected branch blocks the
export. Git creates the local branch and attaches the review checkout in a
single ref transaction, conditional on the branch being absent. For a live
branch, that transaction also verifies its pinned tip. A detached live HEAD
is checked immediately before and after the transaction.

ATC checks task blockers and the initiating session before creating the
checkout and again after commit hooks. A stop or new blocker before
attachment leaves any partial checkout in place for inspection.

## Test the public commit

The new ordinary commit has a different identity. ATC imports it by full ID
into the private store for fresh verification. Use the top-level `export`
value returned for that operation as `export_id`. The `all` profile here is a
trusted project check. Run every required profile for the task and its
ancestors against this exact export. The successful export reply lists
those commands in `check_commands`. Use the returned `export` ID for
verification. Each preview's top-level `plan` is only for approval of
that operation. Inspect the check receipts before requesting publication.

```sh
atc check all --export "$export_id" --wait
atc publish --export "$export_id" --remote origin --branch review/auth --preview
```

Publication preview contacts the named remote to read the destination ref.
Review the exact public commit and tree, remote name, endpoint fingerprint,
target branch and expected previous commit. An empty previous ID requests
branch creation. Existing branches must be known ancestors of the proposed
commit. A changed candidate, policy, endpoint or remote tip requires another
review. Remote URLs and Git configuration values are omitted from output.

Only an operator who has authorized the specific remote change should run
the following command, using the publication preview's top-level `plan`
value in `publish_plan`.

```sh
atc publish --export "$export_id" --remote origin --branch review/auth --apply "$publish_plan"
```

After querying the target, ATC checks the current session, task stack,
policy and exact verification receipts again. If a newer required check
finished in the meantime, inspect the new receipts and preview again.
Once Git starts sending the update, a later worker stop cannot withdraw
it. ATC records confirmed results even if the initiating session has ended.

Git sends one public commit ID to one branch. A lease requires the approved
previous value or absence at the server. The native pre-push hook runs, tag
following and submodule pushes are disabled, and ATC checks the resulting
remote ref. The operation neither opens a pull request nor moves the live
branch. Reconcile the live base separately after the change lands.

## Git LFS delivery

Review `lfs_objects` in the export and publication plans. Each entry
gives the SHA-256 and size. The list covers the base and every exported
task tip, including earlier public steps superseded later in a stack.
Intermediate versions confined to private checkpoints stay private.

Export verifies the content and copies approved payloads into the ordinary
LFS cache before creating the linked checkout. It checks expanded files
and pointer blobs separately. The initial index update suppresses LFS
smudging to avoid an implicit download. A `post-index-change` hook can
see pointers at that stage. ATC expands retained payloads for checkout
and commit hooks and checks that the approved media remain available.

Publication checks remote branch prefix conflicts before uploading.
Keep branch and tracking refs direct. A fetch mapping for the published
branch must send any local update to a direct ref under `refs/remotes/`.
A symbolic tracking ref can redirect an otherwise ordinary push into
a local branch. Review the remote's fetch mapping before retrying.
ATC verifies the ordinary cache and uses Git LFS to upload the approved
object IDs to the named remote before pushing the ref. Review the
project's LFS endpoint, including any
`.lfsconfig`, and any lock policy. The normal Git pre-push hook still runs.

The LFS upload repository may differ from the Git push destination.
For a local upload, the plan includes `local_lfs_endpoint_digest`.
ATC checks the destination again before upload. Review a fresh preview
after changing it. Use an absolute path or a direct `file://` URL.
Use percent-encoded file URLs for local names containing `%`, `?` or
`#`. Avoid local URL rewrites. Review network routing and server policy
separately.

Look for `pre_push_may_upload_history` on a publication plan. An executable
pre-push hook and a base with parents can cause Git LFS to transfer objects
from older public history, especially on a new remote branch. Those earlier
commits are outside the explicit `lfs_objects` list. Review the hook, the
destination and any historical media before approval. A changed local
`.lfsconfig` can require a fresh preview even if that list is empty.

Export checks the effective filters, storage and linked checkout settings
before writing files. If a hook removes an approved object from ordinary
storage, inspect the failed export and restore the missing media before
recovery. Keep any partial checkout intact.

An upload and a Git ref update are separate operations. A failed upload
stops the ref update. A rejected push can leave media on the server.
Inspect the remote and the journal with `atc recover --preview` before
considering another publication. Never infer from an unchanged ref that
the server received no objects.

## Interruptions and policy limits

- Inspect `atc recover --preview` after a lost reply. Keep the journal and
  review directory intact. ATC can compare an attached public history with
  the original approved plan before adopting it. A partial or dirty checkout
  requires inspection. ATC leaves files and detached commits in place.
- Git can confirm an export or publication before SQLite records the
  confirmation. If ATC reports that the local record is uncertain, keep
  the operation ID and inspect the destination and `atc recover --preview`.
  Repeating the external write can duplicate an action that already succeeded.
- Scripts can supply a unique `--request-id` on each apply operation. The same
  ID, worker and arguments retrieve a completed operation's stored response.
  A pending operation still needs recovery. Its request ID remains closed
  after retirement. Inspect the actual destination before considering a
  separately approved operation.
- A transport failure can follow server acceptance. Check whether the
  remote names the approved commit, still names the old value, or has
  diverged. Recovery binds approval to the full `observed_tip`,
  including an empty value for an absent branch. Even a second
  divergent tip requires another preview. A current observation
  cannot establish every earlier update.
  Never retry an ambiguous push automatically.
- Use a recent Git supporting `show-ref --exists` and transactional
  `update-ref --stdin` with `symref-update`. Supply the author, committer and
  signing policy through ordinary Git configuration. SSH signature verification
  needs a configured allowed signers file. Inherited Git redirection variables
  are cleared. Commands use a five-minute per-process limit.
- The export supports linear task stacks and regular file changes. The
  per-file capture limit is 64 MiB, with 128 MiB of changed file contents per
  task. Only pointer bytes count toward these limits for LFS files.
  A tracked symlink that remains unchanged is checked as link text.
  Use regular files for the inspected Git hooks. Relative Git hooks must be
  present with identical bytes and modes across
  the live checkout, base and all exported steps. Commit-message rewrites
  need an updated review. Supply the same Git policy in linked worktrees.
- Configure one matching fetch and push endpoint on a named remote. Supported
  forms include canonical absolute local paths, file URLs, HTTPS and SSH.
  Mirroring, extra server push options, non-fast-forward updates and multiple
  push destinations are refused. The server must support atomic pushes.
- Hooks, credential helpers, signing programs and remote services must be
  trusted. The policy digest covers the effective configuration and the
  directly inspected hooks. It cannot constrain every program they invoke,
  prevent another process from changing configuration during transport or
  prove that a file was unchanged between observations.

## Local validation

From the repository root, run `go test -race -count=1 ./internal/delivery`.
The tests create disposable repositories and bare local remotes. They exercise
an ordered stack, private-history exclusion, hook and signing policy, branch
races, changed remote endpoints, interrupted replies and recovery. They spend
no model budget and contact no external hosting service.

To exercise recovery in a built CLI, run the following from the repository
root. The [test driver](../internal/delivery/testdata/recovery.py) kills only
its own export child after branch creation and simulates a lost reply after a
local bare remote accepts the update. It checks the signed-off recovery
decisions, fresh export receipt, idempotent response and original live index.

```sh
lab=$(mktemp -d)
go build -o "$lab/atc" ./cmd/atc
python3 -I internal/delivery/testdata/recovery.py "$lab/atc"
```
