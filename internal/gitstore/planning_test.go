package gitstore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPlanningPathScopes(t *testing.T) {
	root := t.TempDir()
	port := filepath.Join(root, "port")
	src := filepath.Join(port, "source files")
	must(t, os.MkdirAll(src, 0700))
	must(t, os.WriteFile(filepath.Join(src, "main.go"), []byte("package main\n"), 0600))
	must(t, os.WriteFile(filepath.Join(root, "notes"), nil, 0600))
	r := Repo{Root: root}

	for _, tc := range []struct{ cwd, name, want string }{
		{root, "port", "port/"},
		{root, "port/", "port/"},
		{root, "port/.", "port/"},
		{root, "./port//", "port/"},
		{root, src, "port/source files/"},
		{root, port + "/", "port/"},
		{root, "port/source files/main.go", "port/source files/main.go"},
		{root, "new file", "new file"},
		{root, "future/subdir/", "future/subdir/"},
		{root, "future/subdir/.", "future/subdir/"},
		{root, "future/subdir", "future/subdir"},
		{port, ".", "port/"},
		{port, "source files", "port/source files/"},
		{src, "main.go", "port/source files/main.go"},
		{src, "../", "port/"},
		{src, "../tests/", "port/tests/"},
		{src, "../../notes", "notes"},
		{src, "../../new", "new"},
	} {
		got, err := r.PlanningPath(tc.cwd, tc.name)
		if err != nil || got != tc.want {
			t.Errorf("planning %q from %q gave %q, %v; want %q", tc.name, tc.cwd, got, err, tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "future")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("planning materialized a missing directory")
	}
	for _, dir := range []string{"port", "port/", "port/source files", "future/", "future/.", "notes/.", root + "/notes/."} {
		if _, err := r.Path(root, dir); err == nil {
			t.Errorf("ordinary file ownership accepted directory %q", dir)
		}
		if _, err := r.Capture(dir); err == nil {
			t.Errorf("capture accepted directory %q", dir)
		}
	}
}

func TestPlanningPathRejectsUnsafeScopes(t *testing.T) {
	root := t.TempDir()
	port := filepath.Join(root, "port")
	must(t, os.Mkdir(port, 0700))
	must(t, os.WriteFile(filepath.Join(root, "file"), nil, 0600))
	must(t, os.Symlink("port", filepath.Join(root, "alias")))
	must(t, os.Symlink("file", filepath.Join(root, "file-link")))
	must(t, os.Symlink("absent", filepath.Join(root, "dangling")))
	must(t, os.MkdirAll(filepath.Join(root, "nested", ".git"), 0700))
	must(t, os.Mkdir(filepath.Join(root, "readonly"), 0700))
	must(t, os.Mkdir(filepath.Join(root, "readonly", ".git"), 0500))
	must(t, os.WriteFile(filepath.Join(root, "original"), nil, 0600))
	must(t, os.Link(filepath.Join(root, "original"), filepath.Join(root, "hardlink")))
	must(t, os.Mkdir(filepath.Join(root, "worktree"), 0700))
	must(t, os.WriteFile(filepath.Join(root, "worktree", ".git"), []byte("gitdir: other"), 0600))
	must(t, os.Mkdir(filepath.Join(root, "metadata-link"), 0700))
	must(t, os.Symlink("absent", filepath.Join(root, "metadata-link", ".git")))
	r := Repo{Root: root}

	for _, name := range []string{
		"", ".", "./", "/", root, root + "/", filepath.Dir(root), "../outside/",
		"port/../file", "port/../new/", "absent/../port", "alias/../file", "file/", "file/.", "file/subdir/",
		".git", ".git/", "port/.GiT/config", "missing/git~1/child/", "missing/.git /", "bad\x00name", "\xff/",
		"alias", "alias/", "alias/new/", "alias/new", "file-link", "dangling", "dangling/", "hardlink",
		"nested", "nested/", "nested/file", "nested/missing/", "readonly", "readonly/path",
		"worktree", "worktree/", "worktree/sub/", "metadata-link", "metadata-link/file",
	} {
		if got, err := r.PlanningPath(root, name); err == nil {
			t.Errorf("accepted unsafe scope %q as %q", name, got)
		}
	}
	for _, name := range []string{"..", "../", "../../escape", "child/../new"} {
		if got, err := r.PlanningPath(port, name); err == nil {
			t.Errorf("accepted unsafe subdirectory scope %q as %q", name, got)
		}
	}
}

func TestPlanningPathRejectsReplacedRoot(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "checkout")
	must(t, os.Mkdir(root, 0700))
	root, id, err := canonicalDir(root)
	must(t, err)
	r := Repo{Root: root, rootID: id}
	must(t, os.Rename(root, filepath.Join(dir, "old")))
	must(t, os.Mkdir(root, 0700))
	if _, err := r.PlanningPath(root, "new/"); err == nil {
		t.Fatal("accepted a planned path in a replacement checkout")
	}
}
