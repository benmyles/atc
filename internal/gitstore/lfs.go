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
	return len(o.OID) == 64 && validOID(o.OID) && o.Size >= 0
}

// Clean is deliberately in-process. No configured driver, hook, storage
// extension or transport participates in discovery, capture or verification.
func cleanLFS(f *os.File, size int64, include bool, raw io.Writer) (data, content []byte, stub bool, err error) {
	if size < pointerLimit || include && size <= maxFile {
		content = make([]byte, size)
		if _, err = io.ReadFull(f, content); err != nil || size == 0 {
			return nil, content, false, err
		}
		if size < pointerLimit && bytes.HasPrefix(content, []byte("version https://git-lfs.github.com/spec/")) {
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
	tracked, err := attributes(dir, rev, paths, true)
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
	if name == "" {
		name = "lfs"
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(r.CommonDir, name)
	}
	if !filepath.IsAbs(name) || name != filepath.Clean(name) || strings.ContainsAny(name, "\r\n") {
		return "", errors.New("invalid Git LFS storage directory")
	}
	if within(r.Root, name) && !within(r.CommonDir, name) || r.Store != "" && r.Store != r.Root && (within(r.Store, name) || within(name, r.Store)) {
		return "", errors.New("Git LFS storage overlaps the checkout or private store")
	}
	return name, nil
}

func (o LFSObject) open(storage string) (*os.File, error) {
	if !o.valid() || !filepath.IsAbs(storage) {
		return nil, errors.New("invalid Git LFS object or storage path")
	}
	name := o.path(storage)
	fd, err := unix.Openat2(unix.AT_FDCWD, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != o.Size {
		f.Close()
		return nil, errors.New("unexpected Git LFS object type or size")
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
	if _, err = io.CopyN(io.MultiWriter(dst, h), f, o.Size); err != nil {
		return err
	}
	after, err := mediaStat(f)
	if err != nil || !sameFile(&before, &after) || fmt.Sprintf("%x", h.Sum(nil)) != o.OID {
		return errors.New("Git LFS payload changed or SHA-256 mismatch")
	}
	return nil
}

// WriteTo streams only verified content to a staging file. The caller must
// discard that file on any error, including a late checksum mismatch.
func (o LFSObject) WriteTo(storage string, dst io.Writer) error {
	f, err := o.open(storage)
	if err != nil {
		return fmt.Errorf("Git LFS object %s unavailable: %w", o.OID, err)
	}
	defer f.Close()
	return o.copy(dst, f)
}

func (r *Repo) WriteLFS(o LFSObject, dst io.Writer) error {
	f, err := o.open(r.media())
	if err != nil {
		return fmt.Errorf("private Git LFS object %s unavailable: %w", o.OID, err)
	}
	defer f.Close()
	if _, err = fileStat(f); err != nil {
		return err
	}
	return o.copy(dst, f)
}

// Install atomically, without replacing an existing object or trusting a
// cache hit by size alone. Sync newly created directories before publishing.
func (o LFSObject) install(storage string, source func() (*os.File, error)) error {
	if err := o.WriteTo(storage, io.Discard); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := source()
	if err != nil {
		return err
	}
	defer f.Close()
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
		return o.WriteTo(storage, io.Discard)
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

func (r *Repo) sourceLFS(path string, o LFSObject, identity string, stub bool) (*os.File, error) {
	if identity == "" || stub {
		root, err := r.LFSStorage()
		if err != nil {
			return nil, err
		}
		f, err := o.open(root)
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return f, err
		}
		if stub {
			return nil, err
		}
	}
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

func (r *Repo) retainLFS(source *Repo, path string, o LFSObject, identity string, stub bool) error {
	err := o.install(r.media(), func() (*os.File, error) { return source.sourceLFS(path, o, identity, stub) })
	if err != nil {
		return fmt.Errorf("%w. Git LFS object %s for %q is missing or invalid. Fetch or restore the matching object before retrying: %v", ErrUnsupportedCheckout, o.OID, path, err)
	}
	return nil
}

// ExportLFS copies exactly one reviewed object into the ordinary cache.
func (r *Repo) ExportLFS(storage string, o LFSObject) error {
	return o.install(storage, func() (*os.File, error) { return o.open(r.media()) })
}

var errMissingMedia = errors.New("missing or corrupt private Git LFS payload")

func (r *Repo) verifyMedia(rev string, verified map[LFSObject]bool) error {
	objects, err := r.LFSObjects(rev)
	if err != nil {
		return err
	}
	return r.verifyObjects(objects, verified)
}

func (r *Repo) verifyObjects(objects map[string]LFSObject, verified map[LFSObject]bool) error {
	for path, o := range objects {
		if verified[o] {
			continue
		}
		if err := r.WriteLFS(o, io.Discard); err != nil {
			return fmt.Errorf("%w for %q (%s): %v", errMissingMedia, path, o.OID, err)
		}
		verified[o] = true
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
		return fmt.Errorf("Git LFS pointer replaced at %q", path)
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
	f, err := r.sourceLFS(path, o, "", true)
	if err != nil {
		return fmt.Errorf("Git LFS object %s for %q unavailable. Fetch the object before checkpointing", o.OID, path)
	}
	defer f.Close()
	return o.copy(io.Discard, f)
}
