package gitstore

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRawStatusPreservesTypeChanges(t *testing.T) {
	f := newFixture(t, "sha1")
	link := filepath.Join(f.root, "shortcut")
	must(t, os.Symlink("auth", link))
	f.git("add", "shortcut")
	f.git("commit", "-qm", "tracked symlink")
	f.discover()
	f.init()
	f.git("config", "core.symlinks", "false")
	index := read(t, filepath.Join(f.repo.GitDir, "index"))
	must(t, os.Remove(link))
	f.write("shortcut", "auth")
	for _, scan := range []func() (map[string]string, error){f.repo.Changes, func() (map[string]string, error) { return f.repo.ChangesFrom(f.base) }} {
		got, err := scan()
		must(t, err)
		if got["shortcut"] != " T" {
			t.Errorf("missed a type change under core.symlinks=false: %q", got)
		}
	}
	stat, err := f.repo.LiveStat(f.base, []string{"shortcut"})
	must(t, err)
	if len(stat.Files) != 1 || stat.Files[0].Path != "shortcut" {
		t.Errorf("wrong statistics for a type change: %v", stat)
	}
	must(t, os.Remove(link))
	must(t, os.Symlink("auth", link))
	got, err := f.repo.Changes()
	must(t, err)
	if len(got) != 0 || !bytes.Equal(index, read(t, filepath.Join(f.repo.GitDir, "index"))) {
		t.Fatal("did not recover without touching the live index", got)
	}
}
