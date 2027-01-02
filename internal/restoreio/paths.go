package restoreio

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

// An addition can need new directories. Remember the deepest existing
// ancestor before beginning, then constrain recovery to that same directory.
type anchor struct {
	Depth int
	ID    directory
}

var errMount = errors.New("restore requires the checkout, target and private state on one mount. Separate bind mounts cannot exchange files. Preserve the files and state. Ask the operator to expose the checkout and ATC_STATE_DIR through one shared mount, then preview again")

func sortedChanges(changes []Change) []Change {
	changes = slices.Clone(changes)
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return changes
}

// Preflight checks the current mount layout without creating a journal,
// staging a file or creating missing live directories. Apply repeats the
// checks against the actual operation directory immediately before writing.
func Preflight(r *gitstore.Repo, changes []Change) error {
	state, err := openState(r)
	if err != nil {
		return err
	}
	defer unix.Close(state)
	parent, err := privateChild(state, "restore", false)
	if errors.Is(err, unix.ENOENT) {
		parent = state
	} else if err != nil {
		return err
	} else {
		defer unix.Close(parent)
	}
	id, err := identify(parent)
	if err != nil {
		return err
	}
	changes = sortedChanges(changes)
	if err = validate(r, changes); err != nil {
		return err
	}
	j := journal{repo: r, id: id}
	for _, c := range changes {
		if _, _, err := j.checkDestination(c); err != nil {
			return fmt.Errorf("cannot restore %q: %w", c.Path, err)
		}
	}
	return nil
}

func (j *journal) checkDestination(c Change) (anchor, uint32, error) {
	fd, pos, err := j.walk(c.Path, nil, false)
	if err != nil {
		return pos, 0, err
	}
	if fd >= 0 {
		defer unix.Close(fd)
	} else if c.Before.OID != "" {
		return pos, 0, errors.New("parent changed during preflight")
	}
	mode, err := permissions(fd, c)
	return pos, mode, err
}

// walk opens the parent of path one component at a time. It returns fd=-1
// when an ancestor is missing and creation is forbidden. The path has already
// passed gitstore's canonical file path validation.
func (j *journal) walk(path string, expected *anchor, create bool) (int, anchor, error) {
	fd, err := openDir(j.repo.Root)
	if err != nil {
		return -1, anchor{}, err
	}
	defer func() {
		if fd >= 0 {
			unix.Close(fd)
		}
	}()
	var pos anchor
	parts := strings.Split(path, "/")
	for i, p := range parts {
		id, e := identify(fd)
		if e != nil {
			return -1, pos, e
		}
		if id.Mount != j.id.Mount {
			return -1, pos, errMount
		}
		// A mount ID can change across reboot or namespace boundaries.
		// Compare it in this process only. Device, inode and birth time
		// identify the directory for recovery.
		id.Mount = 0
		pos = anchor{i, id}
		if expected != nil && i == expected.Depth && pos != *expected {
			return -1, pos, errors.New("restore parent directory replaced")
		}
		if i > 0 {
			if e = gitstore.CheckNested(fd); e != nil {
				return -1, pos, e
			}
		}
		if i == len(parts)-1 {
			if expected != nil && i < expected.Depth {
				return -1, pos, errors.New("invalid restore ancestry")
			}
			// A single file can itself be a bind mount on the same device.
			var st unix.Statx_t
			if e = unix.Statx(fd, p, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &st); e == nil {
				if st.Mask&unix.STATX_MNT_ID == 0 || st.Mnt_id != j.id.Mount {
					return -1, pos, errMount
				}
			} else if !errors.Is(e, unix.ENOENT) {
				return -1, pos, e
			}
			result := fd
			fd = -1
			return result, pos, nil
		}
		next, e := unix.Openat(fd, p, dirFlags, 0)
		if errors.Is(e, unix.ENOENT) {
			if expected != nil && i < expected.Depth {
				return -1, pos, errors.New("restore parent directory disappeared")
			}
			if !create {
				return -1, pos, nil
			}
			if e = unix.Mkdirat(fd, p, 0755); e != nil {
				return -1, pos, e
			}
			if e = unix.Fsync(fd); e != nil {
				return -1, pos, e
			}
			next, e = unix.Openat(fd, p, dirFlags, 0)
		}
		if e != nil {
			return -1, pos, e
		}
		unix.Close(fd)
		fd = next
	}
	return -1, pos, errors.New("invalid restore path")
}

func permissions(parent int, c Change) (uint32, error) {
	// New files use ordinary create permissions subject to the user's umask.
	// For replacements, never grant additional read/write permissions.
	mode := uint32(0666)
	if c.Before.OID != "" {
		var s unix.Stat_t
		if err := unix.Fstatat(parent, filepath.Base(c.Path), &s, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return 0, err
		}
		if s.Mode&unix.S_IFMT != unix.S_IFREG || s.Nlink != 1 || s.Mode&07000 != 0 || s.Uid != uint32(os.Geteuid()) {
			return 0, fmt.Errorf("refuse nonordinary or foreign file %q", c.Path)
		}
		mode = s.Mode & 0666
	}
	if c.After.Mode == "100755" {
		mode |= (mode & 0444) >> 2
	}
	return mode, nil
}

// The two inodes exchange names. Use the reviewed conversions on either
// side even if another step has already restored .gitattributes.
func (c Change) capture(r *gitstore.Repo, path string) (gitstore.Captured, error) {
	before, after := c.Before.LFS != nil, c.LFS != nil
	f, err := r.CaptureAs(path, before)
	// A rule change can leave the raw contents identical. Only the
	// original inode may use the original rule in that case.
	if before != after && (err != nil || !moved(c.Before, f)) {
		f, err = r.CaptureAs(path, after)
	}
	f.Data = nil
	return f, err
}

func exact(a, b gitstore.Captured) bool {
	return a.Entry == b.Entry && a.Identity == b.Identity && sameRepresentation(a, b)
}

func moved(a, b gitstore.Captured) bool {
	if a.OID == "" {
		return exact(a, b)
	}
	return a.SameAfterRename(b) && sameRepresentation(a, b)
}

// A pointer and an expanded asset can share both their Git entry and
// length. Rename changes ctime, so even the file stamp cannot distinguish
// a same-size substitution made by an editor preserving mtime.
func sameRepresentation(a, b gitstore.Captured) bool {
	if a.Pointer != b.Pointer || (a.LFS == nil) != (b.LFS == nil) {
		return false
	}
	return a.LFS == nil || *a.LFS == *b.LFS
}

// Compare cheap descriptor-relative metadata on both sides of the longer
// content checks. Never use the pathname to follow a replaced symlink.
type fileID struct {
	Device, Inode     uint64
	Mode              uint32
	Size              int64
	Modified, Changed unix.Timespec
}

func identifyFile(parent int, name string) (fileID, error) {
	var st unix.Stat_t
	err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return fileID{}, nil
	}
	if err != nil {
		return fileID{}, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return fileID{}, errors.New("unsafe file type or link count")
	}
	return fileID{st.Dev, st.Ino, st.Mode, st.Size, st.Mtim, st.Ctim}, nil
}

func validate(r *gitstore.Repo, changes []Change) error {
	if len(changes) == 0 {
		return errors.New("empty restore selection")
	}
	seen := make(map[string]bool, len(changes))
	for _, c := range changes {
		if !filepath.IsLocal(c.Path) || filepath.Clean(c.Path) != c.Path || len(c.Path) > 4095 ||
			len(c.Before.Identity) > 256 || c.Before.Entry == c.After {
			return fmt.Errorf("invalid restore selection %q", c.Path)
		}
		path, err := r.Path(r.Root, c.Path)
		if err != nil {
			return err
		}
		if path != c.Path {
			return errors.New("noncanonical restore path")
		}
		// changes are in lexicographic order, so parents sort before children
		for p := c.Path; p != "."; p = filepath.Dir(p) {
			if seen[p] {
				return fmt.Errorf("duplicate or overlapping path %q", p)
			}
		}
		seen[c.Path] = true
		for _, entry := range []gitstore.Entry{c.Before.Entry, c.After} {
			if entry != (gitstore.Entry{}) && (entry.OID == "" || (entry.Mode != "100644" && entry.Mode != "100755")) {
				return fmt.Errorf("unsupported restore entry at %q", c.Path)
			}
		}
		if (c.Before.OID == "") != (c.Before.Identity == "") {
			return fmt.Errorf("missing or unexpected identity for %q", c.Path)
		}
	}
	return nil
}
