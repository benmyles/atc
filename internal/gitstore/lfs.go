package gitstore

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// LFSObject describes the payload. Its SHA-256 is independent of the Git
// repository's object format. The Git entry always identifies the pointer.
type LFSObject struct {
	OID  string `json:"oid"`
	Size int64  `json:"size"`
}

const lfsVersion = "version https://git-lfs.github.com/spec/v1\n"
const pointerLimit = 1024

func (o LFSObject) pointer() []byte {
	return fmt.Appendf(nil, lfsVersion+"oid sha256:%s\nsize %d\n", o.OID, o.Size)
}

func parsePointer(data []byte) (LFSObject, error) {
	var o LFSObject
	lines := strings.Split(string(data), "\n")
	if len(lines) == 4 {
		o.OID = strings.TrimPrefix(lines[1], "oid sha256:")
		n, err := strconv.ParseInt(strings.TrimPrefix(lines[2], "size "), 10, 64)
		o.Size = n
		if err == nil && o.valid() && bytes.Equal(o.pointer(), data) {
			return o, nil
		}
	}
	return LFSObject{}, fmt.Errorf("%w. Expected a canonical Git LFS v1 SHA-256 pointer", ErrUnsupportedCheckout)
}

func (o LFSObject) valid() bool {
	// Git LFS cleans an empty file to the ordinary empty blob.
	return len(o.OID) == 64 && validOID(o.OID) && o.Size > 0
}

// Git LFS also recognizes whitespace-padded and legacy pointers. They
// require review, just like other noncanonical versions. Never wrap one
// in an outer pointer that changes meaning when checked out again.
func looksLikePointer(data []byte) bool {
	if len(data) >= pointerLimit {
		return false
	}
	header := bytes.TrimSpace(data)
	return bytes.HasPrefix(header, []byte("version https://git-lfs.github.com/spec/")) ||
		bytes.HasPrefix(header, []byte("version https://hawser.github.com/spec/"))
}

// Clean is deliberately in-process. No configured driver, hook, storage
// extension or transport participates in discovery, capture or verification.
func cleanLFS(f *os.File, size int64, include bool, raw io.Writer) (data, content []byte, stub bool, err error) {
	if size < pointerLimit || include && size <= maxFile {
		content = make([]byte, size)
		if _, err = io.ReadFull(f, content); err != nil || size == 0 {
			return nil, content, false, err
		}
		if looksLikePointer(content) {
			_, err = parsePointer(content)
			return content, content, true, err
		}
	}
	h := sha256.New()
	if content != nil {
		h.Write(content)
		if _, err = raw.Write(content); err != nil {
			return nil, nil, false, err
		}
	} else if _, err = io.CopyN(io.MultiWriter(h, raw), f, size); err != nil {
		return nil, nil, false, err
	}
	o := LFSObject{fmt.Sprintf("%x", h.Sum(nil)), size}
	return o.pointer(), content, false, nil
}

// Read only the small Git blobs selected by the revision's own attributes.
// Check sizes first so an unconverted binary cannot fill a batch response.
// Git LFS represents an empty file by the ordinary empty blob.
func lfsPointers(dir, format string, entries map[string]Entry, tracked map[string]bool) (map[string]LFSObject, error) {
	return ReadLFSPointers(format, entries, tracked, func(in []byte, args ...string) ([]byte, error) {
		return (command{dir: dir, input: in}).run(args...)
	})
}

// ReadLFSPointers uses the caller's Git environment for a pinned manifest.
func ReadLFSPointers(format string, entries map[string]Entry, tracked map[string]bool, run func([]byte, ...string) ([]byte, error)) (map[string]LFSObject, error) {
	out := map[string]LFSObject{}
	paths := make([]string, 0, len(tracked))
	for path := range tracked {
		if e := entries[path]; e.OID != "" && e.Mode != "120000" {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for len(paths) > 0 {
		batch := paths[:min(4096, len(paths))]
		paths = paths[len(batch):]
		var ids strings.Builder
		for _, path := range batch {
			ids.WriteString(entries[path].OID + "\n")
		}
		input := []byte(ids.String())
		sizes, err := run(input, "cat-file", "--batch-check=%(objectsize)")
		if err != nil {
			return nil, err
		}
		lines := strings.Split(strings.TrimSuffix(string(sizes), "\n"), "\n")
		if len(lines) != len(batch) {
			return nil, errors.New("incomplete Git LFS size report")
		}
		for i, line := range lines {
			n, err := strconv.Atoi(line)
			if err != nil || n < 0 || n >= pointerLimit {
				return nil, fmt.Errorf("%w. Expected a Git LFS pointer at %q", ErrUnsupportedCheckout, batch[i])
			}
		}
		raw, err := run(input, "cat-file", "--batch")
		if err != nil {
			return nil, err
		}
		for i, path := range batch {
			n, _ := strconv.Atoi(lines[i])
			oid := entries[path].OID
			header, rest, ok := bytes.Cut(raw, []byte{'\n'})
			if !ok || string(header) != oid+" blob "+lines[i] || len(rest) <= n || rest[n] != '\n' {
				return nil, errors.New("invalid Git LFS blob report")
			}
			data := rest[:n]
			raw = rest[n+1:]
			if got, err := blobID(format, data); err != nil || got != oid {
				return nil, fmt.Errorf("corrupt Git LFS pointer at %q", path)
			}
			if n == 0 {
				continue
			}
			o, err := parsePointer(data)
			if err != nil {
				return nil, fmt.Errorf("%q: %w", path, err)
			}
			out[path] = o
		}
		if len(raw) != 0 {
			return nil, errors.New("unexpected Git LFS blob data")
		}
	}
	return out, nil
}

// LFSObjects resolves a complete immutable projection, including nested
// attribute rules. Never treat pointer-shaped text outside filter=lfs as LFS.
func (r *Repo) LFSObjects(rev string) (map[string]LFSObject, error) {
	return r.revisionObjects(r.Store, rev)
}

func (r *Repo) revisionObjects(dir, rev string) (map[string]LFSObject, error) {
	entries, err := r.entriesAt(dir, rev, nil)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(entries))
	hasAttrs := false
	for path := range entries {
		if filepath.Base(path) == ".gitattributes" {
			hasAttrs = true
		}
		paths = append(paths, path)
	}
	if !hasAttrs {
		return nil, nil
	}
	sort.Strings(paths)
	tracked, err := r.treeAttributes(dir, rev, paths)
	if err != nil {
		return nil, err
	}
	format := r.Format
	if format == "" {
		format = map[int]string{40: "sha1", 64: "sha256"}[len(rev)]
	}
	return lfsPointers(dir, format, entries, tracked)
}

func (o LFSObject) path(storage string) string {
	return filepath.Join(storage, "objects", o.OID[:2], o.OID[2:4], o.OID)
}

func (r *Repo) media() string { return filepath.Join(r.Store, "lfs") }

// LFSStorage is the ordinary repository's local media root. Git LFS resolves
// relative storage paths against the common Git directory in linked worktrees.
func (r *Repo) LFSStorage() (string, error) {
	if r.storage != "" {
		return r.storage, nil
	}
	name, err := (command{dir: r.Root}).line("config", "--get", "lfs.storage")
	if err != nil && !exited(err, 1) {
		return "", err
	}
	return r.ResolveLFSStorage(name)
}

// ResolveLFSStorage applies the same path and overlap checks to an effective
// lfs.storage supplied by the caller. Delivery uses ordinary Git configuration
// while private inspection and capture deliberately ignore global settings.
func (r *Repo) ResolveLFSStorage(name string) (string, error) {
	// Reject ambiguous settings before cleaning ".." components. Git LFS
	// can strip trailing spaces from a setting when reading Git config.
	if strings.ContainsAny(name, "\x00\r\n") || strings.HasSuffix(name, " ") {
		return "", fmt.Errorf("%w. Remove line breaks and trailing spaces from lfs.storage", ErrUnsupportedCheckout)
	}
	if name == "" {
		name = "lfs"
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(r.CommonDir, name)
	}
	// Git LFS joins "objects" to this directory. Compare the same
	// normalized path for both absolute and relative settings.
	name = filepath.Clean(name)
	if !filepath.IsAbs(name) {
		return "", fmt.Errorf("%w. Invalid Git LFS storage directory", ErrUnsupportedCheckout)
	}
	live := within(r.Root, name) && !within(r.CommonDir, name) || within(filepath.Join(name, "objects"), r.Root)
	if live || r.Store != "" && r.Store != r.Root && (within(r.Store, name) || within(name, r.Store)) {
		return "", fmt.Errorf("%w. Configured Git LFS storage overlaps the checkout or private store. Review lfs.storage", ErrUnsupportedCheckout)
	}
	// A cache rooted at the Git directory shares its "objects" directory
	// with Git. A cache below refs makes Git parse media files as refs.
	for _, dir := range []string{r.CommonDir, r.GitDir} {
		if dir != "" && (name == dir || within(filepath.Join(dir, "objects"), name) || within(filepath.Join(dir, "refs"), name)) {
			return "", fmt.Errorf("%w. Git LFS storage overlaps Git objects or refs. Choose a separate lfs.storage directory", ErrUnsupportedCheckout)
		}
	}
	return name, nil
}

func (o LFSObject) open(storage string, private bool) (*os.File, error) {
	if !o.valid() || !filepath.IsAbs(storage) {
		return nil, errors.New("invalid Git LFS object or storage path")
	}
	name := o.path(storage)
	fd, err := unix.Openat2(unix.AT_FDCWD, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := mediaStat(f)
	if err != nil || info.Size != o.Size || private && info.Nlink != 1 {
		f.Close()
		return nil, errors.New("unexpected Git LFS object type, link count or size")
	}
	return f, nil
}

// Local Git LFS transfers can hard-link media in two ordinary caches.
// Accept those read-only sources with a full hash and identity check.
// ATC always streams a separate copy into private storage.
func mediaStat(f *os.File) (unix.Stat_t, error) {
	var s unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &s)
	if err == nil && (s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink == 0) {
		err = errors.New("invalid Git LFS media identity")
	}
	return s, err
}

func (o LFSObject) copy(dst io.Writer, f *os.File) error {
	before, err := mediaStat(f)
	if err != nil || before.Size != o.Size {
		return errors.New("wrong Git LFS payload size or identity")
	}
	h := sha256.New()
	var small bytes.Buffer
	if o.Size < pointerLimit {
		dst = io.MultiWriter(dst, &small)
	}
	if _, err = io.CopyN(io.MultiWriter(dst, h), f, o.Size); err != nil {
		return err
	}
	after, err := mediaStat(f)
	if err != nil || !sameFile(&before, &after) || fmt.Sprintf("%x", h.Sum(nil)) != o.OID {
		return errors.New("invalid Git LFS payload. Its identity changed or the SHA-256 did not match")
	}
	if looksLikePointer(small.Bytes()) {
		return errors.New("expected expanded Git LFS bytes, found another pointer")
	}
	return nil
}

// WriteTo streams only verified content to a staging file. The caller must
// discard that file on any error, including a late checksum mismatch.
func (o LFSObject) WriteTo(storage string, dst io.Writer) error {
	if err := o.writeStored(storage, dst, false); err != nil {
		return fmt.Errorf("ordinary Git LFS object %s unavailable: %w", o.OID, err)
	}
	return nil
}

func (r *Repo) WriteLFS(o LFSObject, dst io.Writer) error {
	if err := o.writeStored(r.media(), dst, true); err != nil {
		return fmt.Errorf("private Git LFS object %s unavailable: %w", o.OID, err)
	}
	return nil
}

func (o LFSObject) writeStored(storage string, dst io.Writer, private bool) error {
	f, err := o.open(storage, private)
	if err != nil {
		return err
	}
	defer f.Close()
	before, err := mediaStat(f)
	if err != nil {
		return err
	}
	if err = o.copy(dst, f); err != nil {
		return err
	}
	// An entire directory can move without changing the open file's
	// metadata. Require the verified object to remain at its storage path.
	current, err := o.open(storage, private)
	if err != nil {
		return errors.New("stored Git LFS object disappeared during verification")
	}
	defer current.Close()
	after, err := mediaStat(current)
	if err != nil || !sameFile(&before, &after) {
		return errors.New("stored Git LFS object replaced during verification")
	}
	return nil
}

// Install atomically, without replacing an existing object or trusting a
// cache hit by size alone. Sync newly created directories before publishing.
func (o LFSObject) install(storage string, private bool, source func() (*os.File, error)) error {
	err := o.writeStored(storage, io.Discard, private)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	present := err == nil
	if present && private {
		return nil
	}
	f, err := source()
	if err != nil {
		return err
	}
	defer f.Close()
	// Even a valid ordinary cache hit might be a hard link to the private
	// object. Opening the private source above checks its independence.
	if present {
		return nil
	}
	name := o.path(storage)
	dir := filepath.Dir(name)
	if err = makeMediaDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".atc-lfs-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = o.copy(tmp, f)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	err = unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, name, unix.RENAME_NOREPLACE)
	if errors.Is(err, os.ErrExist) {
		return o.writeStored(storage, io.Discard, private)
	}
	if err != nil {
		return err
	}
	return syncMediaDir(dir)
}

func syncMediaDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func makeMediaDir(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || !info.IsDir() || real != dir {
			return errors.New("redirected Git LFS storage")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(dir)
	if err = makeMediaDir(parent); err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err = syncMediaDir(parent); err != nil {
		return err
	}
	return makeMediaDir(dir)
}

// A committed payload can appear at multiple paths. Resolve it once per
// import, but keep every path as a possible source after ordinary LFS pruning.
func mediaSources(objects map[string]LFSObject) map[LFSObject][]string {
	sources := make(map[LFSObject][]string)
	for path, o := range objects {
		sources[o] = append(sources[o], path)
	}
	for _, paths := range sources {
		sort.Strings(paths)
	}
	return sources
}

func (r *Repo) sourceLFS(paths []string, o LFSObject, identity string, stub bool) (*os.File, error) {
	if identity == "" || stub {
		root, err := r.LFSStorage()
		if err != nil {
			return nil, err
		}
		f, err := o.open(root, false)
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return f, err
		}
		if stub {
			return nil, err
		}
	}
	return r.expandedSource(paths, o, identity)
}

func (r *Repo) expandedSource(paths []string, o LFSObject, identity string) (*os.File, error) {
	// Only import can offer alternatives. An edited file may have exactly
	// the right size. Check its contents before ruling out later copies.
	// The caller always verifies the chosen descriptor while streaming it.
	for len(paths) > 1 {
		f, err := r.openMediaFile(paths[0], o, identity)
		paths = paths[1:]
		if err != nil {
			continue
		}
		if err = o.copy(io.Discard, f); err == nil {
			if _, err = f.Seek(0, io.SeekStart); err == nil {
				return f, nil
			}
		}
		f.Close()
	}
	return r.openMediaFile(paths[0], o, identity)
}

func (r *Repo) openMediaFile(path string, o LFSObject, identity string) (*os.File, error) {
	f, err := r.openFile(path, true, false)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, os.ErrNotExist
	}
	st, err := fileStat(f)
	if err != nil || st.Size != o.Size || identity != "" && stamp(&st) != identity {
		f.Close()
		return nil, errors.New("working file differs from the Git LFS object")
	}
	return f, nil
}

func (r *Repo) retainLFS(source *Repo, paths []string, o LFSObject, identity string, stub bool) error {
	err := o.install(r.media(), true, func() (*os.File, error) { return source.sourceLFS(paths, o, identity, stub) })
	if err != nil {
		return mediaInputError(paths[0], o, err)
	}
	return nil
}

func mediaInputError(path string, o LFSObject, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w. Git LFS object %s for %q is missing. Fetch or restore the matching object and retry", ErrUnsupportedCheckout, o.OID, path)
	}
	return fmt.Errorf("%w. Cannot verify Git LFS object %s for %q (%v). Inspect the object and lfs.storage", ErrUnsupportedCheckout, o.OID, path, err)
}

// ExportLFS copies exactly one reviewed object into the ordinary cache.
func (r *Repo) ExportLFS(storage string, o LFSObject) error {
	if err := o.install(storage, false, func() (*os.File, error) { return o.open(r.media(), true) }); err != nil {
		return fmt.Errorf("export Git LFS object %s: %w", o.OID, err)
	}
	return nil
}

var errMissingMedia = errors.New("missing or corrupt private Git LFS payload")

// One result per payload per audit. A large damaged object shared across
// many pins must not be rehashed for each pin. A new audit starts fresh.
type mediaAudit map[LFSObject]error

func (r *Repo) verifyMedia(rev string, checked mediaAudit) error {
	objects, err := r.LFSObjects(rev)
	if err != nil {
		return err
	}
	return r.verifyObjects(objects, checked)
}

func (r *Repo) verifyObjects(objects map[string]LFSObject, checked mediaAudit) error {
	for path, o := range objects {
		err, seen := checked[o]
		if !seen {
			err = r.WriteLFS(o, io.Discard)
			checked[o] = err
		}
		if err != nil {
			return fmt.Errorf("%w for %q (%s): %v", errMissingMedia, path, o.OID, err)
		}
	}
	return nil
}

// Hydrate installs a verified payload in a separate checkout. Preserve any
// unexpected content (including edits made by an ordinary checkout hook).
// A reused verification slot can already contain the expanded bytes.
func (r *Repo) Hydrate(path string, want Entry, object LFSObject) error {
	got, err := r.CaptureAs(path, true)
	if err != nil {
		return err
	}
	if got.Entry != want || got.LFS == nil || *got.LFS != object {
		return fmt.Errorf("unexpected Git LFS checkout contents at %q", path)
	}
	if !got.Pointer {
		return nil
	}
	name := filepath.Join(r.Root, path)
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("checkout Git LFS pointer replaced at %q", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), ".atc-hydrate-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = r.WriteLFS(object, tmp)
	if err == nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err = r.CheckFileVersion(path, got.Identity); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

// CheckLFSPointer verifies an explicit pointer before offering a plan.
// A preview may read either cache but never populates one.
func (r *Repo) CheckLFSPointer(path string, o LFSObject) error {
	if err := r.WriteLFS(o, io.Discard); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := r.streamOrdinaryPayload(o, io.Discard); err != nil {
		return fmt.Errorf("cannot verify Git LFS pointer at %q: %w", path, err)
	}
	return nil
}

// Only a missing object calls for a fetch. Report configuration, access
// and integrity errors as such. WriteTo also rechecks the cache path
// after streaming, so a replaced directory invalidates a preview.
func (r *Repo) streamOrdinaryPayload(o LFSObject, dst io.Writer) error {
	root, err := r.LFSStorage()
	if err != nil {
		return err
	}
	err = o.WriteTo(root, dst)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w. Ask the lead to fetch or restore the matching object before checkpointing", err)
	}
	return err
}
