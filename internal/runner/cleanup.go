package runner

import (
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// removeScratch is only for disposable content in an owned, idle runner
// directory or a slot held by this writer. Normally one removal suffices.
// A module cache may contain populated directories without owner write
// permission. Repair only those directories before retrying the removal.
func removeScratch(root *os.Root, name string) error {
	// Go 1.25 can surface an internal, non-errno error instead of
	// EACCES when unlinking a symlink in a read-only directory.
	// Keep ordinary success and unrelated system errors on the fast path.
	var errno unix.Errno
	if err := root.RemoveAll(name); err == nil || errors.As(err, &errno) && errno != unix.EACCES {
		return err
	}
	base, err := root.Open(".")
	if err != nil {
		return err
	}
	defer base.Close()
	if err := writableDirectories(base, name); err != nil {
		return fmt.Errorf("remove read-only runner directory %q: %w", name, err)
	}
	return root.RemoveAll(name)
}

// Open directories relative to a pinned parent. Never follow links, cross
// a mount, or chmod a regular file (which could be a hard link).
func writableDirectories(parent *os.File, name string) error {
	fd, err := unix.Openat2(int(parent.Fd()), name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Uid != uint32(os.Geteuid()) {
		return errors.New("unowned runner directory")
	}
	if st.Mode&0700 != 0700 {
		if err = unix.Fchmod(fd, st.Mode&07777|0700); err != nil {
			return err
		}
	}
	for {
		entries, err := dir.ReadDir(256)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				if err := writableDirectories(dir, entry.Name()); err != nil {
					return err
				}
			}
		}
	}
}
