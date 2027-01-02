package delivery

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

// Step is one reviewable task, possibly made of several private checkpoints.
// The caller selects its exact pinned tip and supplies a public commit message.
type Step struct {
	Task    int    `json:"task"`
	Tip     string `json:"tip"`
	Message string `json:"message"`
}

type ExportSpec struct {
	Root        string `json:"root"`
	Store       string `json:"store"`
	Base        string `json:"base"`
	Destination string `json:"destination"`
	Branch      string `json:"branch"`
	Steps       []Step `json:"steps"`
}

type Change struct {
	Task  int      `json:"task"`
	Tree  string   `json:"tree"`
	Paths []string `json:"paths"`
}

type ExportPlan struct {
	ExportSpec
	ID             string               `json:"id"`
	RootIdentity   string               `json:"root_identity"`
	HeadRef        string               `json:"head_ref"`
	Index          string               `json:"index"`
	Format         string               `json:"format"`
	ParentIdentity string               `json:"parent_identity"`
	StoreIdentity  string               `json:"store_identity"`
	Policy         Policy               `json:"policy"`
	Changes        []Change             `json:"changes"`
	LFS            []gitstore.LFSObject `json:"lfs_objects,omitempty"`
}

// Exported identifies only the ordinary worktree and its ordinary commits.
// It must come from the coordinator's committed export journal.
type Exported struct {
	PlanID        string   `json:"plan_id"`
	Root          string   `json:"root"`
	RootIdentity  string   `json:"root_identity"`
	StoreIdentity string   `json:"store_identity"`
	Destination   string   `json:"destination"`
	Identity      string   `json:"identity"`
	HeadRef       string   `json:"head_ref"`
	Branch        string   `json:"branch"`
	Base          string   `json:"base"`
	Commit        string   `json:"commit"`
	Tree          string   `json:"tree"`
	Commits       []string `json:"commits"`
}

// ErrExportUncertain means the local branch may exist. Retain the intent for
// inspection even when Git reported an error, just as for remote publication.
var ErrExportUncertain = errors.New("local export requires reconciliation, do not retry")

func directoryKey(path string) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err != nil || !filepath.IsAbs(path) || real != path {
		return "", errors.New("expected a canonical absolute directory without symlink aliases")
	}
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW,
		unix.STATX_TYPE|unix.STATX_INO|unix.STATX_BTIME, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "", errors.New("expected a directory")
	}
	return fingerprint([]any{path, st.Dev_major, st.Dev_minor, st.Ino, st.Btime.Sec, st.Btime.Nsec}), nil
}

func destination(r *gitstore.Repo, path string) (string, error) {
	if !filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsAny(path, "\r\n") ||
		filepath.Clean(path) != path {
		return "", errors.New("supply an absolute clean export destination")
	}
	if strings.EqualFold(filepath.Base(path), ".git") {
		return "", errors.New("choose a --dest outside Git metadata. The name .git is reserved")
	}
	for _, root := range []string{r.Root, r.GitDir, r.CommonDir, r.Store} {
		if rel, err := filepath.Rel(root, path); err != nil || filepath.IsLocal(rel) {
			return "", errors.New("choose a separate export destination outside the checkout and Git stores")
		}
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("export destination exists or is inaccessible. Preserve existing work and choose a new --dest path")
	}
	parent := filepath.Dir(path)
	key, err := directoryKey(parent)
	if err != nil {
		return "", errors.New("choose a new --dest path whose parent directory exists and has no symlink aliases")
	}
	for dir := parent; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) ||
			strings.EqualFold(filepath.Base(dir), ".git") {
			return "", errors.New("cannot nest an export in another checkout")
		}
		// Bare repositories and separate Git directories have no .git
		// entry. Ask Git to identify a possible store by its directory.
		if _, err := os.Lstat(filepath.Join(dir, "HEAD")); err == nil {
			if _, err := git(r.Root).read("rev-parse", "--resolve-git-dir", dir); err == nil {
				return "", errors.New("choose a --dest outside Git stores")
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return key, nil
}

func liveProject(root, identity, base, headRef string) (*gitstore.Repo, error) {
	r, err := gitstore.Discover(root)
	if err != nil {
		return nil, err
	}
	if r.Root != root || r.Identity != identity {
		return nil, errors.New("live checkout identity changed")
	}
	head, err := r.Head()
	if err != nil || head != base {
		return nil, errors.New("live base changed or became unavailable")
	}
	ref, err := git(root).head()
	if err != nil || ref != headRef {
		return nil, errors.New("live branch changed or became unavailable")
	}
	return r, nil
}

func (p ExportPlan) checkBase() error {
	r, err := liveProject(p.Root, p.RootIdentity, p.Base, p.HeadRef)
	if err != nil {
		return err
	}
	if index, err := r.IndexDigest(); err != nil || index != p.Index {
		return errors.New("live index entries changed or became unavailable")
	}
	return git(r.Root).unchanged(p.Policy)
}

func conflictingRef(ref, other string) bool {
	return strings.HasPrefix(other, ref+"/") || strings.HasPrefix(ref, other+"/")
}

func (g git) unusedTarget(branch, dest string) error {
	// --exists also detects a dangling symbolic ref. A missing target is no
	// reason to write through an alias to another branch.
	ref := "refs/heads/" + branch
	_, err := g.read("show-ref", "--exists", ref)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		return errors.New("review branch exists or is inaccessible. Choose an unused --branch")
	}
	// An absent exact name can still conflict with a parent or child
	// branch, including packed refs that have no corresponding loose file.
	first, _, _ := strings.Cut(branch, "/")
	refs, err := g.read("for-each-ref", "--format=%(refname)", "refs/heads/"+first)
	if err != nil {
		return err
	}
	for other := range strings.SplitSeq(refs, "\n") {
		if ref == other || conflictingRef(ref, other) {
			return errors.New("review branch conflicts with an existing branch prefix. Choose a different --branch")
		}
	}
	// An unborn branch has no ref. Protect both its HEAD and the
	// ability to create its first commit. A missing worktree can
	// also still have a registered path, even when detached.
	worktrees, err := g.read("worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	for field := range strings.SplitSeq(worktrees, "\x00") {
		if dest != "" && field == "worktree "+dest {
			return errors.New("export destination is already registered as a worktree. Preserve it and choose a new --dest")
		}
		if other, ok := strings.CutPrefix(field, "branch "); ok && (ref == other || conflictingRef(ref, other)) {
			return errors.New("review branch conflicts with a branch checked out in a worktree. Choose a different --branch")
		}
	}
	return nil
}

func (p ExportPlan) checkDestination(r *gitstore.Repo) error {
	if err := p.checkBase(); err != nil {
		return err
	}
	if err := git(p.Root).unusedTarget(p.Branch, p.Destination); err != nil {
		return err
	}
	key, err := destination(r, p.Destination)
	if err != nil {
		return err
	}
	if key != p.ParentIdentity {
		return errors.New("export parent changed since approval")
	}
	return nil
}

// PreviewExport is read-only. No worktree, temporary index or mutable Git ref
// is created until Export recomputes the plan and checks its approval.
func PreviewExport(spec ExportSpec) (ExportPlan, error) {
	var p ExportPlan
	if len(spec.Steps) == 0 {
		return p, errors.New("select at least one checkpointed task")
	}
	r, err := gitstore.Discover(spec.Root)
	if err != nil {
		return p, err
	}
	p.StoreIdentity, err = directoryKey(spec.Store)
	if err != nil {
		return p, fmt.Errorf("private Git store: %w", err)
	}
	r.Store = spec.Store
	p.ExportSpec, p.RootIdentity, p.Format = spec, r.Identity, r.Format
	p.ParentIdentity, err = destination(r, p.Destination)
	if err != nil {
		return p, err
	}
	g := git(r.Root)
	if err := g.branch(p.Branch); err != nil {
		return p, err
	}
	if err := g.unusedTarget(p.Branch, p.Destination); err != nil {
		return p, err
	}
	p.HeadRef, err = g.head()
	if err != nil {
		return p, err
	}
	if !strings.HasPrefix(p.HeadRef, "refs/heads/") && p.HeadRef != "HEAD" {
		return p, errors.New("unsupported live HEAD")
	}
	p.Index, err = r.IndexDigest()
	if err != nil {
		return p, err
	}
	p.Policy, err = g.policy()
	if err != nil {
		return p, err
	}
	if err := r.Verify(p.Base); err != nil {
		return p, err
	}
	previous := p.Base
	seen := make(map[int]bool)
	for _, step := range p.Steps {
		if step.Task <= 0 || seen[step.Task] || strings.TrimSpace(step.Message) == "" ||
			len(step.Message) > 64<<10 || strings.IndexByte(step.Message, 0) >= 0 || !utf8.ValidString(step.Message) {
			return p, errors.New("supply distinct tasks and a public message for each")
		}
		seen[step.Task] = true
		if err := r.Verify(step.Tip); err != nil {
			return p, fmt.Errorf("task %d: %w", step.Task, err)
		}
		chain, err := r.FirstParentChain(previous, step.Tip)
		if err != nil || len(chain) == 0 {
			return p, errors.New("export requires an ordered linear task stack with current parents")
		}
		tree, err := r.Tree(step.Tip)
		if err != nil {
			return p, err
		}
		paths, err := r.DiffPaths(previous, step.Tip)
		if err != nil {
			return p, err
		}
		if len(paths) == 0 {
			return p, fmt.Errorf("task %d has no net change to export", step.Task)
		}
		p.Changes = append(p.Changes, Change{Task: step.Task, Tree: tree, Paths: paths})
		previous = step.Tip
	}
	revisions := []string{p.Base}
	for _, step := range p.Steps {
		revisions = append(revisions, step.Tip)
	}
	p.LFS, err = mediaFor(r, revisions)
	if err != nil {
		return p, err
	}
	if len(p.LFS) > 0 {
		if _, err := deliveryStorage(r); err != nil {
			return p, err
		}
	}
	if err := g.relativeHooks(r, p.Base, p.Steps); err != nil {
		return p, err
	}
	if err := p.checkBase(); err != nil {
		return p, err
	}
	p.ID = fingerprint(p)
	return p, nil
}

// Include the base and every public step, including payloads superseded
// by a later step. Intermediate private checkpoints never enter the list.
func mediaFor(repo *gitstore.Repo, revisions []string) ([]gitstore.LFSObject, error) {
	seen := map[string]bool{}
	var objects []gitstore.LFSObject
	for _, rev := range revisions {
		files, err := repo.LFSObjects(rev)
		if err != nil {
			return nil, err
		}
		for _, o := range files {
			if !seen[o.OID] {
				objects = append(objects, o)
				seen[o.OID] = true
			}
		}
	}
	slices.SortFunc(objects, func(a, b gitstore.LFSObject) int { return strings.Compare(a.OID, b.OID) })
	return objects, nil
}

func verifyOrdinaryMedia(work *gitstore.Repo, objects []gitstore.LFSObject) error {
	if len(objects) == 0 {
		return nil
	}
	storage, err := deliveryStorage(work)
	if err != nil {
		return err
	}
	seen := map[gitstore.LFSObject]bool{}
	for _, o := range objects {
		if !seen[o] {
			if err := o.WriteTo(storage, io.Discard); err != nil {
				return fmt.Errorf("verify ordinary Git LFS object %s: %w", o.OID, err)
			}
			seen[o] = true
		}
	}
	return nil
}

func hydrate(private, work *gitstore.Repo, rev string, objects map[string]gitstore.LFSObject) error {
	if len(objects) == 0 {
		return nil
	}
	entries, err := private.Entries(rev, nil)
	if err != nil {
		return err
	}
	dst := *work
	dst.Store = private.Store
	for path, o := range objects {
		if err = dst.Hydrate(path, entries[path], o); err != nil {
			return err
		}
	}
	return nil
}

// Only reviewed file blobs cross the boundary. In particular we never fetch a
// private commit or expose a reference to private history in the human repo.
func (p ExportPlan) stage(private, work *gitstore.Repo, parent string, step Step, change Change) error {
	entries, err := private.Entries(step.Tip, change.Paths)
	if err != nil {
		return err
	}
	objects, err := private.LFSObjects(step.Tip)
	if err != nil {
		return err
	}
	var total int
	var changedMedia []gitstore.LFSObject
	selection := make(map[string]gitstore.Captured, len(change.Paths))
	for _, path := range change.Paths {
		if object, ok := objects[path]; ok {
			changedMedia = append(changedMedia, object)
		}
		entry := entries[path]
		c := gitstore.Captured{Entry: entry}
		if entry.OID != "" {
			if entry.Mode != "100644" && entry.Mode != "100755" {
				return fmt.Errorf("unsupported export entry at %q", path)
			}
			c.Data, err = private.Blob(entry.OID)
			if err != nil {
				return err
			}
			total += len(c.Data)
			if total > 128<<20 {
				return errors.New("one export step exceeds 128 MiB of file contents")
			}
		}
		selection[path] = c
	}
	ordinary := gitstore.Repo{Store: work.GitDir, Format: work.Format}
	tree, err := ordinary.WriteTree(parent, selection)
	if err != nil {
		return err
	}
	if tree != change.Tree {
		return errors.New("reconstructed Git tree differs from the approved task")
	}
	g := git(work.Root)
	// A previous commit hook can change a linked-only configuration.
	if err := g.unchanged(p.Policy); err != nil {
		return err
	}
	if _, err = g.read("read-tree", "-m", "-u", parent, tree); err != nil {
		return fmt.Errorf("stage approved tree in new checkout: %w", err)
	}
	if index, err := g.read("write-tree"); err != nil || index != tree {
		return errors.New("staged tree differs from the approved task")
	}
	// read-tree skips network smudging. Check the ordinary cache before
	// later Git commands can clean an expanded file back into that cache.
	if err := verifyOrdinaryMedia(work, changedMedia); err != nil {
		return err
	}
	if err = hydrate(private, work, step.Tip, objects); err != nil {
		return err
	}
	return projection(work, tree)
}

// Do not rely on status alone. In particular core.fileMode or racy stat
// entries can conceal an edit made by a hook. Inspect tracked symlink targets
// as link text, never as a path to follow.
func projection(work *gitstore.Repo, revision string) error {
	ordinary := gitstore.Repo{Store: work.Root, Format: work.Format}
	entries, err := ordinary.Entries(revision, nil)
	if err != nil {
		return err
	}
	objects, err := ordinary.LFSObjects(revision)
	if err != nil {
		return err
	}
	for path, want := range entries {
		var got gitstore.Entry
		if want.Mode == "120000" {
			got, err = work.LiveEntry(path)
		} else {
			_, lfs := objects[path]
			var f gitstore.Captured
			f, err = work.CaptureAs(path, lfs)
			if f.Pointer {
				return fmt.Errorf("unhydrated Git LFS file at %q", path)
			}
			got = f.Entry
		}
		if err != nil {
			return err
		}
		if got.OID != want.OID {
			return fmt.Errorf("unexpected edits at %q", path)
		}
		if got.Mode != want.Mode {
			return fmt.Errorf("unexpected mode change at %q", path)
		}
	}
	return nil
}

func clean(work *gitstore.Repo, revision string) error {
	if _, err := work.IndexDigest(); err != nil {
		return err
	}
	// projection compares every tracked entry independently.
	changes, err := work.ReportedChanges()
	if err != nil {
		return err
	}
	if err := projection(work, revision); err != nil {
		return err
	}
	if len(changes) != 0 {
		return errors.New("unexpected edits, staged changes or untracked files in the export checkout")
	}
	return nil
}

func commit(p ExportPlan, work *gitstore.Repo, parent string, i int) (string, error) {
	step, change := p.Steps[i], p.Changes[i]
	private := &gitstore.Repo{Store: p.Store, Format: p.Format}
	g := git(work.Root)
	if err := p.stage(private, work, parent, step, change); err != nil {
		return "", err
	}
	if err := g.unchanged(p.Policy); err != nil {
		return "", err
	}
	if ref, err := g.head(); err != nil || ref != "HEAD" {
		return "", errors.New("expected a detached export checkout")
	}
	message := strings.TrimRight(step.Message, "\n") + "\n"
	if _, err := g.run(message, "commit", "--quiet", "--cleanup=verbatim", "--file=-"); err != nil {
		return "", fmt.Errorf("ordinary commit failed, inspect hooks and signing policy: %w", err)
	}
	oid, err := work.Head()
	if err != nil {
		return "", err
	}
	if err := p.verifyCommit(g, parent, oid, i); err != nil {
		return "", err
	}
	if err := clean(work, oid); err != nil {
		return "", err
	}
	if err := p.checkBase(); err != nil {
		return "", err
	}
	return oid, nil
}

func (p ExportPlan) verifyCommit(g git, parent, oid string, i int) error {
	step := p.Steps[i]
	if actual, err := g.read("rev-list", "--parents", "-1", oid); err != nil || actual != oid+" "+parent || oid == step.Tip {
		return errors.New("ordinary commit does not have the expected public ancestry")
	}
	if tree, err := g.read("rev-parse", "--verify", oid+"^{tree}"); err != nil || tree != p.Changes[i].Tree {
		return errors.New("committed tree differs from the approved task, inspect hooks")
	}
	message := strings.TrimRight(step.Message, "\n") + "\n"
	if msg, err := g.read("show", "-s", "--no-show-signature", "--format=%B", oid); err != nil || msg != message {
		return errors.New("committed message differs from the approved task, inspect hooks")
	}
	ident, err := g.read("show", "-s", "--no-show-signature", "--format=%an <%ae>%x00%cn <%ce>", oid)
	if err != nil || fingerprint(ident) != p.Policy.IdentityDigest {
		return errors.New("commit author or committer differs from the approved identity")
	}
	if p.Policy.Signing {
		if _, err := g.read("verify-commit", oid); err != nil {
			return fmt.Errorf("ordinary commit signature could not be verified: %w", err)
		}
	}
	return nil
}

func (p ExportPlan) receipt(work *gitstore.Repo) Exported {
	return Exported{
		PlanID: p.ID, Root: p.Root, RootIdentity: p.RootIdentity, StoreIdentity: p.StoreIdentity,
		Destination: p.Destination, Identity: work.Identity, HeadRef: p.HeadRef, Branch: p.Branch,
		Base: p.Base, Tree: p.Changes[len(p.Changes)-1].Tree,
	}
}

// Export leaves any partially-created checkout in place on error. Hook output,
// new files and even detached commits may belong to the operator. Recovery
// inspects them before deciding what to retain. Never clean or reset them here.
func Export(spec ExportSpec, approval string) (Exported, error) {
	return ExportChecked(spec, approval, nil)
}

// ExportChecked lets the coordinator revalidate task state before the
// first write and again after any commit hooks, before creating the ref.
func ExportChecked(spec ExportSpec, approval string, check func() error) (Exported, error) {
	var e Exported
	p, err := PreviewExport(spec)
	if err != nil {
		return e, err
	}
	if approval == "" || approval != p.ID {
		return e, errors.New("export approval does not match the current plan, preview again")
	}
	r, err := liveProject(p.Root, p.RootIdentity, p.Base, p.HeadRef)
	if err != nil {
		return e, err
	}
	r.Store = p.Store
	if err := r.DeliveryCapabilities(); err != nil {
		return e, err
	}
	if check != nil {
		if err := check(); err != nil {
			return e, err
		}
	}
	if len(p.LFS) > 0 {
		storage, err := deliveryStorage(r)
		if err != nil {
			return e, err
		}
		// The cache location is part of the reviewed Git configuration.
		// Recheck it after coordination and before the first media write.
		if err = p.checkDestination(r); err != nil {
			return e, err
		}
		for _, o := range p.LFS {
			if err = r.ExportLFS(storage, o); err != nil {
				return e, fmt.Errorf("copy reviewed Git LFS object: %w", err)
			}
		}
		if check != nil {
			if err = check(); err != nil {
				return e, err
			}
		}
	}
	baseMedia, err := r.LFSObjects(p.Base)
	if err != nil {
		return e, err
	}
	if err := verifyOrdinaryMedia(r, slices.Collect(maps.Values(baseMedia))); err != nil {
		return e, err
	}
	if err = p.checkDestination(r); err != nil {
		return e, err
	}
	if err := os.Mkdir(p.Destination, 0700); err != nil {
		return e, err
	}
	if _, err := git(p.Root).read("worktree", "add", "--quiet", "--detach", "--no-checkout",
		"--", p.Destination, p.Base); err != nil {
		return e, fmt.Errorf("create separate review worktree: %w", err)
	}
	work, err := gitstore.Discover(p.Destination)
	if err != nil {
		return e, err
	}
	g := git(work.Root)
	live, err := liveProject(p.Root, p.RootIdentity, p.Base, p.HeadRef)
	if err != nil {
		return e, err
	}
	if work.Root != p.Destination || work.CommonDir != live.CommonDir || work.GitDir == live.GitDir {
		return e, errors.New("unexpected review worktree identity")
	}
	if head, err := work.Head(); err != nil || head != p.Base {
		return e, errors.New("review worktree did not start at the approved base")
	}
	if err := p.checkoutBase(r, work, baseMedia); err != nil {
		return e, err
	}
	// Git cached pointer stat data during checkout. Check the ordinary
	// media after post-checkout, before refreshing the linked index can
	// silently replace a removed object through the clean filter.
	if len(p.LFS) > 0 {
		if err := verifyOrdinaryMedia(work, slices.Collect(maps.Values(baseMedia))); err != nil {
			return e, err
		}
		if _, err = g.read("update-index", "--refresh"); err != nil {
			return e, fmt.Errorf("refresh Git LFS checkout: %w", err)
		}
	}
	if err := clean(work, p.Base); err != nil {
		return e, err
	}
	e = p.receipt(work)
	parent := p.Base
	for i, step := range p.Steps {
		oid, err := commit(p, work, parent, i)
		if err != nil {
			return e, fmt.Errorf("export task %d: %w", step.Task, err)
		}
		e.Commits = append(e.Commits, oid)
		parent = oid
	}
	e.Commit = parent
	if check != nil {
		if err := check(); err != nil {
			return e, err
		}
	}
	// A coordinator check may run long after the last commit hook. Keep
	// changed candidates detached and reserve uncertainty for ref writes.
	if err := inspectExport(e, "HEAD", p.LFS); err != nil {
		return e, err
	}
	if err := p.checkBase(); err != nil {
		return e, err
	}
	if err := g.unchanged(p.Policy); err != nil {
		return e, err
	}
	if err := g.unusedTarget(p.Branch, ""); err != nil {
		return e, err
	}
	if err := p.attach(g, e); err != nil {
		return e, fmt.Errorf("%w: %v", ErrExportUncertain, err)
	}
	return e, nil
}

func (p ExportPlan) checkoutBase(private, work *gitstore.Repo, media map[string]gitstore.LFSObject) error {
	g := git(work.Root)
	// A gitdir-specific include can change the filter commands or hooks
	// selected only inside the new worktree. Check its configuration before
	// checkout can invoke them. Relative hooks are populated by checkout.
	config, err := g.read("config", "--null", "--list", "--includes")
	if err != nil {
		return err
	}
	if liveConfig, err := git(p.Root).read("config", "--null", "--list", "--includes"); err != nil || liveConfig != config {
		return errors.New("linked worktree Git configuration differs from the reviewed policy")
	}
	if err := p.checkBase(); err != nil {
		return err
	}
	if _, err := g.read("read-tree", "-m", "-u", p.Base); err != nil {
		return fmt.Errorf("check out the approved base: %w", err)
	}
	if err := hydrate(private, work, p.Base, media); err != nil {
		return err
	}
	if err := g.unchanged(p.Policy); err != nil {
		return err
	}
	// Match worktree add's initial post-checkout arguments. Checking out
	// an already detached HEAD would report the base as both revisions.
	if _, err := g.read("hook", "run", "--ignore-missing", "post-checkout", "--",
		strings.Repeat("0", len(p.Base)), p.Base, "1"); err != nil {
		return fmt.Errorf("run review post-checkout hook: %w", err)
	}
	return g.unchanged(p.Policy)
}

func (p ExportPlan) attach(g git, e Exported) error {
	// Atomically require an absent review branch, the reviewed source branch
	// tip (when attached), and the detached checkout's exact final commit.
	// Detached live HEAD is checked immediately before and after publication.
	ref := "refs/heads/" + p.Branch
	tx := "start\noption no-deref\nsymref-update HEAD " + ref + " oid " + e.Commit +
		"\noption no-deref\ncreate " + ref + " " + e.Commit + "\n"
	if p.HeadRef != "HEAD" {
		tx += "verify " + p.HeadRef + " " + p.Base + "\n"
	}
	if _, err := g.run(tx+"prepare\ncommit\n", "update-ref", "--stdin"); err != nil {
		return fmt.Errorf("could not attach review branch, inspect local refs before recovery: %w", err)
	}
	if err := p.checkBase(); err != nil {
		return err
	}
	if err := g.unchanged(p.Policy); err != nil {
		return err
	}
	return inspectExport(e, ref, p.LFS)
}

// Valid reports whether the saved plan is internally consistent without
// inspecting a checkout that may have changed since the operation.
func (p ExportPlan) Valid() bool {
	id := p.ID
	p.ID = ""
	return len(p.Changes) != 0 && len(p.Changes) == len(p.Steps) && id == fingerprint(p)
}

// InspectPlannedExport reconstructs a candidate after a lost reply using the
// exact plan stored before Export ran. It makes no repairs and never creates a
// second worktree or branch. A match is evidence for an explicit recovery
// decision, not proof of which process created that history.
func InspectPlannedExport(p ExportPlan) (Exported, error) {
	var e Exported
	if !p.Valid() {
		return e, errors.New("invalid journaled export plan")
	}
	if err := p.checkBase(); err != nil {
		return e, err
	}
	if key, err := directoryKey(filepath.Dir(p.Destination)); err != nil || key != p.ParentIdentity {
		return e, errors.New("export parent changed since approval")
	}
	if key, err := directoryKey(p.Store); err != nil || key != p.StoreIdentity {
		return e, errors.New("private export store changed since approval")
	}
	work, err := gitstore.Discover(p.Destination)
	if err != nil {
		return e, err
	}
	if work.Root != p.Destination || work.Format != p.Format {
		return e, errors.New("unexpected recovery checkout")
	}
	e = p.receipt(work)
	e.Commit, err = work.Head()
	if err != nil {
		return e, err
	}
	ordinary := gitstore.Repo{Store: work.Root, Format: p.Format}
	e.Commits, err = ordinary.FirstParentChain(p.Base, e.Commit)
	if err != nil || len(e.Commits) != len(p.Steps) {
		return e, errors.New("export is incomplete or has an unexpected public history")
	}
	if err := inspectExport(e, "refs/heads/"+e.Branch, p.LFS); err != nil {
		return e, err
	}
	g := git(work.Root)
	if err := g.unchanged(p.Policy); err != nil {
		return e, err
	}
	private := gitstore.Repo{Store: p.Store, Format: p.Format}
	parent := p.Base
	for i, oid := range e.Commits {
		if err := private.Verify(p.Steps[i].Tip); err != nil {
			return e, err
		}
		if err := p.verifyCommit(g, parent, oid, i); err != nil {
			return e, err
		}
		parent = oid
	}
	return e, nil
}

// InspectExport checks the actual candidate again, independent of the private
// task tip and any mutable branch names handed to the CLI.
func InspectExport(e Exported) error {
	// Verification can use private copies after the ordinary cache has
	// been pruned. Export and recovery also check every planned payload.
	return inspectExport(e, "refs/heads/"+e.Branch, nil)
}

func inspectExport(e Exported, expectedRef string, media []gitstore.LFSObject) error {
	if e.PlanID == "" || len(e.Commits) == 0 || e.Commits[len(e.Commits)-1] != e.Commit {
		return errors.New("missing completed export receipt")
	}
	live, err := liveProject(e.Root, e.RootIdentity, e.Base, e.HeadRef)
	if err != nil {
		return err
	}
	work, err := gitstore.Discover(e.Destination)
	if err != nil {
		return err
	}
	if work.Identity != e.Identity || work.Root != e.Destination || work.CommonDir != live.CommonDir || work.GitDir == live.GitDir {
		return errors.New("review worktree identity changed")
	}
	g := git(work.Root)
	if ref, err := g.head(); err != nil || ref != expectedRef {
		return errors.New("unexpected review branch or detached HEAD")
	}
	if head, err := work.Head(); err != nil || head != e.Commit {
		return errors.New("approved export commit changed")
	}
	if tree, err := g.read("rev-parse", "--verify", "HEAD^{tree}"); err != nil || tree != e.Tree {
		return errors.New("approved export tree changed")
	}
	ordinary := gitstore.Repo{Store: work.Root, Format: work.Format}
	chain, err := ordinary.FirstParentChain(e.Base, e.Commit)
	if err != nil || !slices.Equal(chain, e.Commits) {
		return errors.New("public history no longer matches the approved stack")
	}
	if err := verifyOrdinaryMedia(work, media); err != nil {
		return err
	}
	return clean(work, e.Commit)
}

// PinExport retains the new ordinary commit for a fresh check, without
// crediting the original task's receipts or adding a remote to the store.
func PinExport(e Exported, store string) error {
	if err := InspectExport(e); err != nil {
		return err
	}
	if key, err := directoryKey(store); err != nil || key != e.StoreIdentity {
		return errors.New("private export store identity changed")
	}
	r := gitstore.Repo{Store: store}
	if err := r.Verify(e.Base); err != nil {
		return err
	}
	if err := r.Import(e.Destination, e.Commit); err != nil {
		return err
	}
	if err := r.Verify(e.Commit); err != nil {
		return err
	}
	return InspectExport(e)
}
