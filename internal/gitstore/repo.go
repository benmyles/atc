package gitstore

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Repo describes one worktree. The caller supplies Store after resolving
// private state. Linked worktrees share CommonDir, but not GitDir or Identity.
type Repo struct {
	Root      string `json:"root"`
	GitDir    string `json:"git_dir"`
	CommonDir string `json:"common_dir"`
	Format    string `json:"format"`
	Identity  string `json:"identity"`
	Store     string `json:"store"`
	rootID    string
	liveLFS   map[string]bool
	storage   string // Resolved once per import or checkout inspection.
}

func Version() (string, error) {
	return command{dir: "/"}.line("version")
}

// Capabilities uses built-in help rather than assuming a vendor's version
// string is an accurate description of the features in the installed binary.
func Capabilities() error {
	if _, err := (command{dir: "/"}).run("--attr-source=HEAD", "version"); err != nil {
		return fmt.Errorf("pinned diffs require Git with --attr-source support: %w", err)
	}
	for _, p := range []struct {
		cmd   string
		flags []string
	}{
		{"merge-tree", []string{"write-tree", "merge-base"}},
		{"check-attr", []string{"source", "stdin"}},
		{"for-each-ref", []string{"stdin"}},
		{"init", []string{"object-format"}},
		{"fetch", []string{"write-fetch-head"}},
	} {
		s, err := (command{dir: "/", probe: true}).line(p.cmd, "-h")
		if err != nil {
			return err
		}
		for _, flag := range p.flags {
			if !strings.Contains(s, flag) {
				return fmt.Errorf("installed Git needs %s --%s support", p.cmd, flag)
			}
		}
	}
	return nil
}

// scratchDir keeps temporary indexes and probe repositories outside the
// live checkout and both Git directories, even when the checkout occupies
// /tmp or TMPDIR is a symlink into it. Never create a missing parent.
func (r *Repo) scratchDir(prefix string) (string, error) {
	options := []string{os.TempDir()}
	if filepath.IsAbs(r.Store) {
		options = append(options, filepath.Dir(r.Store))
	}
	options = append(options, "/tmp", "/var/tmp")
	for _, dir := range options {
		if !filepath.IsAbs(dir) {
			continue
		}
		parent, err := filepath.EvalSymlinks(dir)
		if err != nil || within(r.Root, parent) || within(r.GitDir, parent) || within(r.CommonDir, parent) || within(r.Store, parent) {
			continue
		}
		if tmp, e := os.MkdirTemp(parent, prefix); e == nil {
			return tmp, nil
		}
	}
	return "", fmt.Errorf("%w. Set TMPDIR to a writable directory outside the checkout and Git metadata", ErrUnsupportedCheckout)
}

// DeliveryCapabilities probes Git independently of a specific checkout.
func DeliveryCapabilities() error {
	return (&Repo{}).DeliveryCapabilities()
}

// DeliveryCapabilities probes optional commands for ordinary export. The
// update-ref help text doesn't advertise individual transaction verbs. Parse
// an aborted transaction in a disposable repository to test symref-update
// without touching live or retained metadata.
func (r *Repo) DeliveryCapabilities() error {
	temp, err := r.scratchDir("atc-git-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	cmd := command{dir: temp}
	if _, err := cmd.run("init", "--bare", "--quiet", "--template=", "--initial-branch=atc-probe"); err != nil {
		return err
	}
	if _, err := cmd.run("show-ref", "--exists", "refs/heads/atc-probe"); !exited(err, 2) {
		return errors.New("delivery requires git show-ref --exists")
	}
	cmd.input = []byte("start\noption no-deref\nsymref-update HEAD refs/heads/new ref refs/heads/atc-probe\nabort\n")
	if _, err := cmd.run("update-ref", "--stdin"); err != nil {
		return fmt.Errorf("delivery requires update-ref symref-update: %w", err)
	}
	return nil
}

func within(root, path string) bool {
	name, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(name)
}

func directoryID(fd int) (string, error) {
	// Prefer statx birth time to distinguish recently recycled inode numbers.
	// Do not include ctime. Every edit to a directory changes it.
	var s unix.Statx_t
	err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_INO|unix.STATX_BTIME, &s)
	if err != nil {
		return "", fmt.Errorf("inspect directory identity: %w", err)
	}
	return fmt.Sprintf("%d/%d/%d/%d.%09d", s.Dev_major, s.Dev_minor, s.Ino,
		s.Btime.Sec, s.Btime.Nsec), nil
}

func canonicalDir(path string) (string, string, error) {
	if !filepath.IsAbs(path) || !utf8.ValidString(path) {
		return "", "", errors.New("invalid directory returned by Git")
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", err
	}
	fd, err := unix.Open(dir, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return "", "", err
	}
	defer unix.Close(fd)
	id, err := directoryID(fd)
	return dir, id, err
}

// Discover reads only repository metadata. Even with an unborn HEAD or a
// conflicted index this supplies enough information for diagnostics.
func Discover(cwd string) (*Repo, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	cwd, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	out, err := (command{dir: cwd}).line("rev-parse", "--is-inside-work-tree",
		"--show-toplevel", "--absolute-git-dir", "--path-format=absolute",
		"--git-common-dir", "--show-object-format")
	if err != nil {
		return nil, fmt.Errorf("discover Git checkout: %w", err)
	}
	fields := strings.Split(out, "\n")
	if len(fields) != 5 || fields[0] != "true" {
		return nil, errors.New("expected a Git worktree with unambiguous directory names")
	}
	r := &Repo{Format: fields[4]}
	if r.Format != "sha1" && r.Format != "sha256" {
		return nil, fmt.Errorf("unsupported Git object format %q", r.Format)
	}
	h := sha256.New()
	for i, field := range []*string{&r.Root, &r.GitDir, &r.CommonDir} {
		dir, id, err := canonicalDir(fields[i+1])
		if err != nil {
			return nil, err
		}
		*field = dir
		if i == 0 {
			r.rootID = id
		}
		fmt.Fprintf(h, "%s\x00%s\x00", dir, id)
	}
	if !within(r.Root, cwd) {
		return nil, errors.New("working directory outside Git checkout")
	}
	r.Identity = fmt.Sprintf("%x", h.Sum(nil))
	return r, nil
}

func (r *Repo) Head() (string, error) {
	oid, err := (command{dir: r.Root}).oid("rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", fmt.Errorf("checkout needs a committed HEAD: %w", err)
	}
	return oid, nil
}

// HeadState observes both the committed base and the checkout's branch
// identity in one Git invocation. Git reports HEAD for detached checkouts.
func (r *Repo) HeadState() (string, string, error) {
	out, err := (command{dir: r.Root}).line("rev-parse", "--revs-only", "HEAD^{commit}", "--symbolic-full-name", "HEAD")
	if err != nil {
		return "", "", fmt.Errorf("inspect live HEAD: %w", err)
	}
	oid, ref, ok := strings.Cut(out, "\n")
	if !ok || r.validateOID(oid) != nil || !utf8.ValidString(ref) || strings.ContainsAny(ref, "\r\n\x00") || ref != "HEAD" && !strings.HasPrefix(ref, "refs/") {
		return "", "", errors.New("expected a committed HEAD and an unambiguous branch or detached checkout")
	}
	return oid, ref, nil
}

// LiveTree inspects a pinned live commit prior to reconciliation. Its objects
// need not exist in the private store yet.
func (r *Repo) LiveTree(base string) (string, error) {
	if err := r.validateOID(base); err != nil {
		return "", err
	}
	return command{dir: r.Root}.oid("rev-parse", "--verify", base+"^{commit}^{tree}")
}

func (r *Repo) validateOID(oid string) error {
	if !validOID(oid) || r.Format == "sha1" && len(oid) != 40 || r.Format == "sha256" && len(oid) != 64 {
		return errors.New("expected a full Git object ID")
	}
	return nil
}

// Check the actual write destination, not just the enclosing state directory.
// A replaced bare store, linked worktree or borrowed object database is not
// an independent retention root. WriteTree alone may intentionally stage an
// ordinary export into a separate linked worktree's metadata.
func (r *Repo) checkStore(export bool) error {
	if !filepath.IsAbs(r.Store) || filepath.Clean(r.Store) != r.Store {
		return errors.New("invalid private Git store path")
	}
	real, err := filepath.EvalSymlinks(r.Store)
	if err != nil || real != r.Store {
		return errors.New("private Git store is missing or redirected")
	}
	for _, live := range []string{r.Root, r.CommonDir, r.GitDir} {
		if live != "" && (within(live, real) || within(real, live)) {
			return errors.New("private Git store overlaps the live repository")
		}
	}
	var root unix.Stat_t
	if err := unix.Lstat(real, &root); err != nil || root.Mode&unix.S_IFMT != unix.S_IFDIR ||
		root.Uid != uint32(os.Geteuid()) {
		return errors.New("invalid private Git store owner or type")
	}
	if export && r.Root == "" {
		if info, err := os.Lstat(filepath.Join(real, "commondir")); err == nil && info.Mode().IsRegular() {
			return nil
		}
	}
	if root.Mode&0077 != 0 {
		return errors.New("private Git store permissions expose project data")
	}
	for _, name := range []string{"objects", "refs", "objects/info", "objects/pack", "refs/atc", "refs/atc/pins"} {
		info, err := os.Lstat(filepath.Join(real, name))
		if errors.Is(err, os.ErrNotExist) && name != "objects" && name != "refs" {
			continue
		}
		if err != nil || !info.IsDir() {
			return fmt.Errorf("missing or redirected Git directory %q", name)
		}
	}
	// Git follows symlinked loose object directories on hash-object -w.
	// Inspect the fanout before any private write, including new commits
	// and merges whose object IDs aren't known in advance.
	for _, name := range []string{"objects", "objects/pack"} {
		children, err := os.ReadDir(filepath.Join(real, name))
		if errors.Is(err, os.ErrNotExist) && name == "objects/pack" {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range children {
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("redirected Git object storage in %q", name)
			}
		}
	}
	for _, name := range []string{"HEAD", "config", "packed-refs"} {
		info, err := os.Lstat(filepath.Join(real, name))
		if errors.Is(err, os.ErrNotExist) && name == "packed-refs" {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing or redirected Git metadata %q", name)
		}
	}
	for _, name := range []string{"commondir", ".git", "shallow", "objects/info/alternates",
		"objects/info/http-alternates", "info/grafts", "info/attributes"} {
		if _, err := os.Lstat(filepath.Join(real, name)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("unexpected Git storage override %q", name)
		}
	}
	return nil
}

// Init installs a completely imported bare store by no-replace rename. An
// interrupted import can only leave a private temporary sibling. Never reuse
// or remove an existing destination, even if it appears to be empty.
func (r *Repo) Init(base string) error {
	if err := r.validateOID(base); err != nil {
		return err
	}
	if !filepath.IsAbs(r.Store) || filepath.Clean(r.Store) != r.Store {
		return errors.New("expected an absolute private store path")
	}
	parent := filepath.Dir(r.Store)
	real, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	if real != parent || within(r.Root, r.Store) || within(r.CommonDir, r.Store) || within(r.GitDir, r.Store) {
		return errors.New("private store must be outside checkout and Git metadata without symlink aliases")
	}
	if _, err := os.Lstat(r.Store); !errors.Is(err, os.ErrNotExist) {
		return errors.New("private store already exists or is inaccessible")
	}
	if err := Capabilities(); err != nil {
		return err
	}
	head, err := r.Head()
	if err != nil {
		return err
	}
	if base != head {
		return errors.New("HEAD moved before import")
	}
	index, err := r.IndexDigest()
	if err != nil {
		return err
	}
	if err := r.CheckCheckout(base); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, ".atc-import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	tmp := *r
	tmp.Store = temp
	if _, err := (command{dir: temp}).run("init", "--bare", "--quiet", "--template=",
		"--object-format="+r.Format, "--initial-branch=atc"); err != nil {
		return fmt.Errorf("initialize private store: %w", err)
	}
	if err := tmp.Import(r.Root, base); err != nil {
		return err
	}
	after, err := Discover(r.Root)
	if err != nil {
		return err
	}
	if after.Identity != r.Identity {
		return errors.New("checkout replaced during import")
	}
	if head, err = r.Head(); err != nil || base != head {
		return errors.New("HEAD changed or became unavailable during import")
	}
	if current, err := r.IndexDigest(); err != nil || current != index {
		return errors.New("index changed or became unavailable during import")
	}
	if err := unix.Renameat2(unix.AT_FDCWD, temp, unix.AT_FDCWD, r.Store, unix.RENAME_NOREPLACE); err != nil {
		return fmt.Errorf("install private store: %w", err)
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// Import transports exactly one commit from an explicit local path. No remote,
// FETCH_HEAD, branch or live reference is created.
func (r *Repo) Import(localDir, oid string) error {
	if err := r.checkStore(false); err != nil {
		return err
	}
	if err := r.validateOID(oid); err != nil {
		return err
	}
	if !filepath.IsAbs(localDir) {
		return errors.New("import requires an absolute local repository")
	}
	if _, err := (command{dir: r.Store}).run("fetch", "--no-tags", "--no-write-fetch-head",
		"--no-recurse-submodules", "--no-auto-maintenance", "--quiet", "--", localDir, oid); err != nil {
		return fmt.Errorf("import committed revision: %w", err)
	}
	// A live .git/info/attributes rule can mask filters defined by committed
	// files. Check the source independently as the private checkout sees it.
	objects, err := r.LFSObjects(oid)
	if err != nil {
		return err
	}
	if len(objects) > 0 {
		source, err := Discover(localDir)
		if err != nil {
			return err
		}
		source.Store = r.Store
		source.storage, err = source.LFSStorage()
		if err != nil {
			return err
		}
		for o, paths := range mediaSources(objects) {
			if err = r.retainLFS(source, paths, o, "", false); err != nil {
				return err
			}
		}
	}
	return r.Pin(oid)
}
