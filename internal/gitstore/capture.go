package gitstore

import (
	"crypto/sha1" // Git's existing sha1 object format.
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Entry is comparable. Its zero value represents absence in a tree, index or
// live checkout. A zero-length regular file has both a mode and a blob ID.
type Entry struct {
	Mode string `json:"mode"`
	OID  string `json:"oid"`
}

// ValidObservation checks a saved LiveEntry without consulting today's
// checkout. A deletion has neither a mode nor a blob ID.
func (e Entry) ValidObservation(path, format string) bool {
	if validateName(path) != nil {
		return false
	}
	switch e.Mode {
	case "":
		return e.OID == ""
	case "100644", "100755", "120000":
		r := Repo{Format: format}
		return r.validateOID(e.OID) == nil && strings.Trim(e.OID, "0") != ""
	default:
		return false
	}
}

// Captured binds the bytes written by Commit to their reviewed Git entry and
// observed file identity. Never serialize file contents into state or logs.
type Captured struct {
	Entry
	Data     []byte     `json:"-"`
	Identity string     `json:"identity"`
	LFS      *LFSObject `json:"lfs,omitempty"`
	Pointer  bool       `json:"pointer,omitempty"`
	Content  []byte     `json:"-"`
	// Alternate is used only to correlate moves across the LFS boundary.
	Alternate string `json:"-"`
}

// SameAfterRename compares the reviewed version of a displaced regular file
// with the one found in the restore journal. Rename updates ctime. All other
// stamp fields and the content must still match.
func (c Captured) SameAfterRename(other Captured) bool {
	if c.Entry != other.Entry || c.OID == "" {
		return false
	}
	i, j := strings.LastIndexByte(c.Identity, '/'), strings.LastIndexByte(other.Identity, '/')
	return i > 0 && j > 0 && i < len(c.Identity)-1 && j < len(other.Identity)-1 &&
		strings.Count(c.Identity, "/") == 6 && c.Identity[:i] == other.Identity[:j]
}

func blobID(format string, data []byte) (string, error) {
	return gitObjectID(format, "blob", data)
}

func objectHash(format, kind string, size int64) (hash.Hash, error) {
	var h hash.Hash
	switch format {
	case "sha1":
		h = sha1.New()
	case "sha256":
		h = sha256.New()
	default:
		return nil, fmt.Errorf("unsupported object format %q", format)
	}
	fmt.Fprintf(h, "%s %d\x00", kind, size)
	return h, nil
}

func gitObjectID(format, kind string, data []byte) (string, error) {
	h, err := objectHash(format, kind, int64(len(data)))
	if err != nil {
		return "", err
	}
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validateName(path string) error {
	if !utf8.ValidString(path) || strings.IndexByte(path, 0) >= 0 ||
		path == "." || !filepath.IsLocal(path) || filepath.Clean(path) != path {
		return fmt.Errorf("unsafe checkout path %q", path)
	}
	for _, part := range strings.Split(path, "/") {
		// Keep Git's administrative names and NTFS aliases out of all trees.
		part = strings.TrimRight(part, " .")
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, "git~1") {
			return fmt.Errorf("reserved Git path %q", path)
		}
	}
	return nil
}

// A trailing slash or dot component requires a directory. Do this check
// before filepath.Join can turn a spelling like "src/." into a file name.
func directorySpelling(name string) bool {
	return strings.HasSuffix(name, "/") || strings.HasSuffix(name, "/.")
}

// Path resolves and inspects a file in the current checkout.
func (r *Repo) Path(cwd, name string) (string, error) {
	p, err := r.RevisionPath(cwd, name)
	if err != nil {
		return "", err
	}
	if err = r.inspect(p); err != nil {
		return "", err
	}
	return p, nil
}

// RevisionPath resolves a name for inspection inside a retained tree.
// Only the caller's directory has to exist in today's checkout.
// A leading ../ is useful from a subdirectory. Reject embedded traversal as a
// lexical collapse of link/../file need not name the file the editor follows.
func (r *Repo) RevisionPath(cwd, name string) (string, error) {
	if name == "" || !filepath.IsAbs(cwd) || directorySpelling(name) {
		return "", fmt.Errorf("invalid checkout path %q", name)
	}
	seenName := false
	for _, part := range strings.Split(name, "/") {
		switch part {
		case "..":
			if seenName {
				return "", fmt.Errorf("ambiguous traversal in %q", name)
			}
		case "", ".":
		default:
			seenName = true
		}
	}
	if !filepath.IsAbs(name) {
		canonical, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			return "", err
		}
		if !within(r.Root, canonical) {
			return "", errors.New("working directory outside checkout")
		}
		name = filepath.Join(canonical, name)
	}
	p, err := filepath.Rel(r.Root, name)
	if err != nil {
		return "", err
	}
	if err := validateName(p); err != nil {
		return "", err
	}
	return p, nil
}

// openFile walks one component at a time, anchored by open descriptors. A
// symlink replacement between validation and use cannot redirect a capture.
// ENOENT is a normal absent entry, including missing parent directories.
func (r *Repo) openFile(path string, read, allowLink bool) (*os.File, error) {
	if err := validateName(path); err != nil {
		return nil, err
	}
	const dirFlags = unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_PATH
	dir, err := unix.Open(r.Root, dirFlags, 0)
	if err != nil {
		return nil, fmt.Errorf("checkout root: %w", err)
	}
	defer func() { unix.Close(dir) }()
	if r.rootID != "" {
		id, err := directoryID(dir)
		if err != nil {
			return nil, err
		}
		if id != r.rootID {
			return nil, errors.New("checkout root replaced during capture")
		}
	}
	parts := strings.Split(path, "/")
	for _, component := range parts[:len(parts)-1] {
		next, err := unix.Openat(dir, component, dirFlags, 0)
		if errors.Is(err, unix.ENOENT) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("unsafe directory in %q: %w", path, err)
		}
		unix.Close(dir)
		dir = next
		if err := CheckNested(dir); err != nil {
			return nil, fmt.Errorf("%w at %q", err, path)
		}
	}
	name := parts[len(parts)-1]
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect %q: %w", path, err)
	}
	isLink := st.Mode&unix.S_IFMT == unix.S_IFLNK
	if st.Mode&unix.S_IFMT != unix.S_IFREG && !(isLink && allowLink) || st.Nlink != 1 {
		return nil, fmt.Errorf("%q must be a regular file without links", path)
	}
	flags := unix.O_PATH
	if read && !isLink {
		flags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOCTTY
	}
	fd, err := unix.Openat(dir, name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	var opened unix.Stat_t
	if err := unix.Fstat(fd, &opened); err != nil || !sameFile(&st, &opened) {
		f.Close()
		return nil, fmt.Errorf("%q changed while opening", path)
	}
	return f, nil
}

// CheckNested rejects working-tree boundaries without following a symlink.
// Codex can mount an empty read-only directory over the reserved name .git
// at a writable root. Such a mount contains no repository. Merely seeing an
// empty directory or a chmod'd path is insufficient to classify a mount.
// The .git path itself always remains reserved.
func CheckNested(parent int) error {
	var st unix.Stat_t
	err := unix.Fstatat(parent, ".git", &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	blocked := errors.New("nested or inaccessible Git repository")
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0222 != 0 {
		return blocked
	}
	fd, err := unix.Openat(parent, ".git", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return blocked
	}
	f := os.NewFile(uintptr(fd), ".git")
	defer f.Close()
	var fs unix.Statfs_t
	if err = unix.Fstatfs(fd, &fs); err != nil || fs.Flags&unix.ST_RDONLY == 0 {
		return blocked
	}
	var dir, child unix.Statx_t
	for handle, info := range map[int]*unix.Statx_t{parent: &dir, fd: &child} {
		if err = unix.Statx(handle, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID|unix.STATX_INO, info); err != nil || info.Mask&unix.STATX_MNT_ID == 0 {
			return blocked
		}
	}
	if dir.Mnt_id == child.Mnt_id || st.Ino != child.Ino {
		return blocked
	}
	if entries, e := f.ReadDir(1); len(entries) != 0 || e != io.EOF {
		return blocked
	}
	return nil
}

func (r *Repo) inspect(path string) error {
	f, err := r.openFile(path, false, false)
	if f != nil {
		return f.Close()
	}
	return err
}

func stamp(s *unix.Stat_t) string {
	return fmt.Sprintf("%d/%d/%d/%d/%d/%d.%09d/%d.%09d", s.Dev, s.Ino,
		s.Nlink, s.Mode, s.Size, s.Mtim.Sec, s.Mtim.Nsec, s.Ctim.Sec, s.Ctim.Nsec)
}

// CheckFileVersion reopens an already captured path for metadata only.
// An empty identity represents an absent file. Use this after content
// review to catch a save while waiting for a transaction or checking
// the other files of a group. It never reads the file body.
func (r *Repo) CheckFileVersion(path, identity string) error {
	f, err := r.openFile(path, false, false)
	if err != nil {
		return err
	}
	var seen string
	if f != nil {
		defer f.Close()
		st, e := fileStat(f)
		if e != nil {
			return e
		}
		seen = stamp(&st)
	}
	if seen != identity {
		return fmt.Errorf("file version changed at %q", path)
	}
	return nil
}

func sameFile(a, b *unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Nlink == b.Nlink &&
		a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func fileStat(f *os.File) (unix.Stat_t, error) {
	var s unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &s)
	if err == nil && (s.Nlink != 1 || s.Size < 0) {
		err = fmt.Errorf("invalid file identity or size for %q", f.Name())
	}
	return s, err
}

// Capture reads the exact single buffer later supplied to hash-object. Check
// the descriptor as well as the final path. An editor may save with rename.
func (r *Repo) Capture(path string) (Captured, error) {
	return r.capture(path, false, false)
}

// ReadCapture includes bounded live bytes for an explicit worker read.
// Large LFS files return their reviewed pointer and payload metadata.
func (r *Repo) ReadCapture(path string) (Captured, error) {
	return r.capture(path, false, true)
}

// CaptureAs uses a known projection, even when the file is temporarily
// named by the restore journal or the live attributes have changed.
func (r *Repo) CaptureAs(path string, lfs bool) (Captured, error) {
	return r.captureFile(path, false, false, lfs)
}

// IsLiveLFSPointer recognizes an already-read policy file in a
// skip-smudge checkout. A pointer example in an ordinary file must still
// go through the normal policy parser. Do not fetch or expand the file.
func IsLiveLFSPointer(root, path string, data []byte) bool {
	if len(data) >= pointerLimit {
		return false
	}
	if _, err := parsePointer(data); err != nil {
		return false
	}
	tracked, err := attributes(root, "", []string{path}, false)
	return err == nil && tracked[path]
}

// LiveEntry compares raw worktree content to tree entries for status and
// final verification. A symlink contributes its stored target text, never
// the contents of its referent. Ownership still requires Capture.
func (r *Repo) LiveEntry(path string) (Entry, error) {
	c, err := r.capture(path, true, false)
	return c.Entry, err
}

func (r *Repo) capture(path string, allowLink, include bool) (Captured, error) {
	if err := validateName(path); err != nil {
		return Captured{}, err
	}
	tracked := r.liveLFS
	if tracked == nil && r.GitDir != "" {
		var err error
		tracked, err = attributes(r.Root, "", []string{path}, false)
		if err != nil {
			return Captured{}, err
		}
	}
	return r.captureFile(path, allowLink, include, tracked[path])
}

func (r *Repo) captureFile(path string, allowLink, include, lfs bool) (Captured, error) {
	f, err := r.openFile(path, true, allowLink)
	if err != nil || f == nil {
		return Captured{}, err
	}
	defer f.Close()
	before, err := fileStat(f)
	if err != nil {
		return Captured{}, err
	}
	isLink := before.Mode&unix.S_IFMT == unix.S_IFLNK
	var data, content []byte
	var object *LFSObject
	var stub bool
	var alternate string
	if (!lfs || isLink) && before.Size > maxFile {
		return Captured{}, fmt.Errorf("%q exceeds capture limit of %d bytes", path, maxFile)
	}
	if isLink {
		// O_PATH|O_NOFOLLOW pins the link inode itself on Linux. Reading
		// through the fd with an empty pathname avoids reopening by name.
		data = make([]byte, before.Size+1)
		n, err := unix.Readlinkat(int(f.Fd()), "", data)
		if err != nil {
			return Captured{}, err
		}
		data = data[:n]
	} else if lfs && before.Size != 0 {
		raw, err := objectHash(r.Format, "blob", before.Size)
		if err != nil {
			return Captured{}, err
		}
		data, content, stub, err = cleanLFS(f, before.Size, include, raw)
		if !stub {
			alternate = hex.EncodeToString(raw.Sum(nil))
		}
		if err != nil {
			return Captured{}, fmt.Errorf("capture Git LFS file %q: %w", path, err)
		}
		o, err := parsePointer(data)
		if err != nil {
			return Captured{}, err
		}
		object = &o
	} else {
		data = make([]byte, before.Size)
		if _, err := io.ReadFull(f, data); err != nil {
			return Captured{}, fmt.Errorf("read %q: %w", path, err)
		}
	}
	after, err := fileStat(f)
	if err != nil {
		return Captured{}, err
	}
	if object == nil && int64(len(data)) != before.Size || !sameFile(&before, &after) {
		return Captured{}, fmt.Errorf("%q changed during capture", path)
	}
	now, err := r.openFile(path, false, allowLink)
	if err != nil {
		return Captured{}, err
	}
	if now == nil {
		return Captured{}, fmt.Errorf("%q disappeared during capture", path)
	}
	defer now.Close()
	current, err := fileStat(now)
	if err != nil {
		return Captured{}, err
	}
	if !sameFile(&current, &before) {
		return Captured{}, fmt.Errorf("%q replaced during capture", path)
	}
	mode := "100644"
	if isLink {
		mode = "120000"
	} else if before.Mode&unix.S_IXUSR != 0 {
		mode = "100755"
	}
	oid, err := blobID(r.Format, data)
	if err != nil {
		return Captured{}, err
	}
	if include && object == nil {
		content = data
	}
	return Captured{Entry: Entry{mode, oid}, Data: data, Identity: stamp(&current), LFS: object, Pointer: stub, Content: content, Alternate: alternate}, nil
}

// MoveCapture also identifies these bytes under the opposite tracking
// rule. A rename from a tracked pattern to an ordinary path (or back)
// must not break an existing claim or draft-origin check.
func (r *Repo) MoveCapture(path string, allowLink bool) (Captured, error) {
	f, err := r.capture(path, allowLink, false)
	if err == nil && f.LFS == nil && len(f.Data) > 0 && f.Mode != "120000" {
		o := LFSObject{fmt.Sprintf("%x", sha256.Sum256(f.Data)), int64(len(f.Data))}
		f.Alternate, err = blobID(r.Format, o.pointer())
	}
	return f, err
}
