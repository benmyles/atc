package gitstore

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// PlanningPath normalizes a task's expected scope. Directories have a trailing
// slash. For a path that does not exist yet, the caller supplies that slash to
// distinguish a directory from a file. A planning scope grants no ownership.
func (r *Repo) PlanningPath(cwd, name string) (string, error) {
	if name == "" || !filepath.IsAbs(cwd) {
		return "", fmt.Errorf("invalid planning path %q", name)
	}
	wantDir := directorySpelling(name)
	base := "/"
	if !filepath.IsAbs(name) {
		var err error
		base, err = filepath.EvalSymlinks(cwd)
		if err != nil {
			return "", err
		}
		if !within(r.Root, base) {
			return "", errors.New("working directory outside checkout")
		}
	}

	// Resolve only leading parent components from a checkout subdirectory.
	// Cleaning a path like link/../port first could hide symlink traversal.
	parts := strings.Split(name, "/")
	components := parts[:0]
	for _, part := range parts {
		switch part {
		case "", ".":
		case "..":
			if len(components) != 0 || base == r.Root || filepath.IsAbs(name) {
				return "", fmt.Errorf("unsafe traversal in %q", name)
			}
			base = filepath.Dir(base)
		default:
			components = append(components, part)
		}
	}
	path, err := filepath.Rel(r.Root, filepath.Join(base, strings.Join(components, "/")))
	if err != nil {
		return "", err
	}
	if err := validateName(path); err != nil {
		return "", err
	}

	// Include the last component in the directory walk. A nested repository
	// itself must be rejected just as a file beneath it would be.
	const flags = unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_PATH
	dir, err := unix.Open(r.Root, flags, 0)
	if err != nil {
		return "", err
	}
	defer func() { unix.Close(dir) }()
	if r.rootID != "" {
		id, err := directoryID(dir)
		if err != nil {
			return "", err
		}
		if id != r.rootID {
			return "", errors.New("checkout root replaced during planning")
		}
	}
	parts = strings.Split(path, "/")
	for i, part := range parts {
		next, err := unix.Openat(dir, part, flags, 0)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				if wantDir {
					return path + "/", nil
				}
				return path, nil
			}
			if !wantDir && i == len(parts)-1 && errors.Is(err, unix.ENOTDIR) {
				return r.Path(r.Root, path)
			}
			return "", fmt.Errorf("unsafe directory in %q: %w", path, err)
		}
		unix.Close(dir)
		dir = next
		if err := CheckNested(dir); err != nil {
			return "", fmt.Errorf("%w at %q", err, path)
		}
	}
	return path + "/", nil
}
