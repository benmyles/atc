package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

// ValidateWatched compares membership and types for explicitly declared
// inputs on both the live and private checkout. Callers independently hash
// all tracked file contents. Git ignore rules do not apply here. A declared
// directory includes all descendants, including unexpected ignored files.
func ValidateWatched(root string, files map[string]gitstore.Entry, recipe Recipe) error {
	names := recipe.watched()
	if len(names) == 0 {
		return nil
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, name := range names {
		if !localPath(name) {
			return fmt.Errorf("unsafe watched input %q", name)
		}
		if err := validateWatched(dir, files, name); err != nil {
			return err
		}
	}
	return nil
}

func validateWatched(root *os.Root, files map[string]gitstore.Entry, name string) error {
	// Directory entries are implicit in Git trees. An absent optional path
	// must stay absent, including when an ancestor is replaced by a link.
	expected := map[string]string{}
	if entry, ok := files[name]; ok {
		expected[name] = entry.Mode
	} else {
		for path, entry := range files {
			if !within(path, name) {
				continue
			}
			expected[path] = entry.Mode
			for p := filepath.Dir(path); within(p, name); p = filepath.Dir(p) {
				expected[p] = "directory"
			}
		}
	}
	path := ""
	for _, part := range strings.Split(name, "/") {
		path = filepath.Join(path, part)
		fi, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) && len(expected) == 0 {
			return nil
		}
		if err != nil {
			return fmt.Errorf("watched input %q: %w", path, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || path != name && !fi.IsDir() {
			return fmt.Errorf("unsafe watched input %q", path)
		}
	}
	err := fs.WalkDir(root.FS(), name, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		want, ok := expected[path]
		if !ok {
			return fmt.Errorf("untracked verification input: %q", path)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case fi.IsDir() && want == "directory":
		case fi.Mode().IsRegular() && want == "100644" && fi.Mode().Perm()&0100 == 0:
		case fi.Mode().IsRegular() && want == "100755" && fi.Mode().Perm()&0100 != 0:
		default:
			return fmt.Errorf("watched input changed type, mode or links: %q", path)
		}
		delete(expected, path)
		return nil
	})
	if err != nil {
		return err
	}
	for path := range expected {
		return fmt.Errorf("missing verification input: %q", path)
	}
	return nil
}
