package gitstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestStatusIgnoresUncommittedConversionRules(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.init()
			f.write(".git/info/exclude", ".gitattributes\n")
			f.write(".gitattributes", "auth text eol=lf\n")
			f.write("auth", "old-api\r\n")
			index := read(t, filepath.Join(f.repo.GitDir, "index"))
			for _, scan := range []func() (map[string]string, error){f.repo.Changes, func() (map[string]string, error) { return f.repo.ChangesFrom(f.base) }} {
				got, err := scan()
				must(t, err)
				if !reflect.DeepEqual(got, map[string]string{"auth": " M"}) {
					t.Fatalf("ignored conversion rule hid the actual bytes: %v", got)
				}
			}
			other := filepath.Join(f.dir, "linked")
			f.git("worktree", "add", "-q", "--detach", other, "HEAD")
			linked, err := Discover(other)
			must(t, err)
			f.write(".git/info/attributes", "auth text eol=lf\n")
			if _, err = linked.Changes(); !errors.Is(err, ErrUnsupportedCheckout) {
				t.Fatal("missed shared conversion policy", err)
			}
			f.write(".git/info/attributes", "auth -diff\n")
			_, err = linked.Changes()
			must(t, err)
			if !reflect.DeepEqual(index, read(t, filepath.Join(f.repo.GitDir, "index"))) {
				t.Fatal("changed live index")
			}
		})
	}
}

func TestProbesAndStatusKeepTemporaryDataOutsideTheCheckout(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	alias := filepath.Join(f.dir, "temp-alias")
	must(t, os.Symlink(f.repo.GitDir, alias))
	for _, path := range []string{f.root, alias, f.repo.Store, filepath.Join(f.dir, "missing")} {
		t.Setenv("TMPDIR", path)
		dir, err := f.repo.scratchDir("test-scratch-")
		must(t, err)
		if filepath.Dir(dir) != f.dir {
			t.Errorf("unsafe scratch location: %s", dir)
		}
		must(t, os.Remove(dir))
		must(t, f.repo.DeliveryCapabilities())
	}
	// No directory inside the protected root is an acceptable fallback.
	all := Repo{Root: "/"}
	if path, err := all.scratchDir("test-scratch-"); err == nil || path != "" {
		t.Fatal("accepted a protected directory", path)
	}
}

func TestScratchStatusWithUnavailableTempDir(t *testing.T) {
	f := newFixture(t, "sha256")
	f.init()
	f.write("other", "changed\n")
	t.Setenv("TMPDIR", filepath.Join(f.dir, "missing"))
	before := read(t, filepath.Join(f.repo.GitDir, "index"))
	got, err := f.repo.Changes()
	must(t, err)
	if !reflect.DeepEqual(got, map[string]string{"other": " M"}) || !reflect.DeepEqual(before, read(t, filepath.Join(f.repo.GitDir, "index"))) {
		t.Fatal("wrong status or changed index", got)
	}
}

func TestScratchStatusPreservesSplitIndex(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.git("config", "core.splitIndex", "true")
			file := filepath.Join(f.root, "auth")
			at := time.Unix(1000000000, 0)
			f.write("auth", "before\n")
			must(t, os.Chtimes(file, at, at))
			f.git("add", "--", "auth")
			f.git("commit", "-qm", "timestamp")
			f.write("human", "staged only\n")
			f.git("add", "--", "human")
			f.write("tab\tname", "pending\n")
			f.git("add", "--intent-to-add", "--", "tab\tname")
			f.git("update-index", "--split-index")
			f.write("auth", "edited\n")
			must(t, os.Chtimes(file, at, at))
			f.write("line\nbreak", "new\n")
			snapshot := func() map[string]string {
				t.Helper()
				out := map[string]string{}
				must(t, filepath.WalkDir(f.repo.GitDir, func(path string, d fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if d.Type().IsRegular() {
						out[path] = string(read(t, path))
					}
					return nil
				}))
				return out
			}
			t.Setenv("TMPDIR", f.root)
			before := snapshot()
			got, err := f.repo.Changes()
			must(t, err)
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("inspection modified Git metadata")
			}
			want := map[string]string{"auth": " M", "human": "M ", "tab\tname": " A", "line\nbreak": "??"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("wrong classifications: %q", got)
			}
		})
	}
}

func TestIntentToAddDistinctFromStagedEmpty(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			name := "empty\t[one]\nfile"
			f.write(name, "")
			f.git("add", "--", name)
			f.git("commit", "-qm", "tracked empty")
			f.discover()
			f.init()
			digest := func() string {
				t.Helper()
				index := filepath.Join(f.repo.GitDir, "index")
				before := string(read(t, index))
				key, err := f.repo.IndexDigest()
				must(t, err)
				if before != string(read(t, index)) {
					t.Fatal("digest changed live index")
				}
				return key
			}
			clean := digest()
			f.git("rm", "-q", "--cached", "--", name)
			f.git("add", "--intent-to-add", "--", name)
			intent := digest()
			if intent == clean {
				t.Error("intent flag lost for tracked empty file")
			}
			if err := f.repo.CheckIndex(f.base, []string{name}); err == nil {
				t.Error("selected an intent-only entry over a tracked empty file")
			}
			changes, err := f.repo.Changes()
			must(t, err)
			if changes[name] != "DA" {
				t.Errorf("missing protected deletion: %v", changes)
			}
			f.git("add", "--", name)
			if digest() != clean {
				t.Fatal("returning to original index changed digest")
			}
			f.write("new", "")
			f.git("add", "-N", "--", "new")
			added := digest()
			f.write("new", "edited but unstaged\n")
			if digest() != added {
				t.Fatal("unstaged edit changed intent fingerprint")
			}
			f.write("new", "")
			f.git("add", "--", "new")
			if digest() == added {
				t.Fatal("intent indistinguishable from a staged addition")
			}
			must(t, f.repo.CheckIndex(f.base, []string{name}))
		})
	}
}
