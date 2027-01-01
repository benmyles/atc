package gitstore

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestRejectGitLFSExtensionTransforms(t *testing.T) {
	f := newFixture(t, "sha1")
	for _, key := range []string{"lfs.extension.demo.clean", "lfs.extension.demo.smudge"} {
		f.git("config", key, "tr a-z A-Z")
		if err := f.repo.CheckSettings(); !errors.Is(err, ErrUnsupportedCheckout) {
			t.Errorf("accepted unsupported extension %q: %v", key, err)
		}
		f.git("config", "--unset", key)
		must(t, f.repo.CheckSettings())
	}
}

func TestRejectLocalGitLFSMasks(t *testing.T) {
	f := newFixture(t, "sha1")
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("sub/asset.bin", string(payload("original").pointer()))
	f.git("add", ".")
	f.git("commit", "-qm", "versioned LFS")
	f.discover()
	f.write("sub/asset.bin", "original")
	for _, rule := range []string{"*.bin -filter", "*.bin !filter", "[attr]raw !filter\n*.bin raw"} {
		f.write(".git/info/attributes", rule+"\n")
		if _, err := f.repo.InspectCheckout(f.base); !errors.Is(err, ErrUnsupportedCheckout) {
			t.Errorf("local override %q concealed required media: %v", rule, err)
		}
	}
	f.write(".git/info/attributes", "*.bin -diff\nauth -filter\n")
	objects, err := f.repo.InspectCheckout(f.base)
	must(t, err)
	if len(objects) != 1 || objects["sub/asset.bin"] != payload("original") {
		t.Fatal("harmless local attributes changed LFS projection")
	}
	f.write(".gitattributes", "auth filter=lfs -text\n")
	if err := f.repo.CheckSettings(); !errors.Is(err, ErrUnsupportedCheckout) {
		t.Error("missed a local override masking a new worktree rule")
	}
	f.git("add", ".gitattributes")
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	if err := f.repo.CheckSettings(); !errors.Is(err, ErrUnsupportedCheckout) {
		t.Error("missed a local override masking a staged rule")
	}
	f.git("rm", "--cached", "-q", "sub/asset.bin")
	f.write(".git/info/attributes", "*.bin !filter\n")
	if err := f.repo.CheckSettings(); !errors.Is(err, ErrUnsupportedCheckout) {
		t.Error("staged deletion concealed a local override on HEAD")
	}
}

func TestLiveLFSUsesDeletedAttributeRulesOnlyInSavedTree(t *testing.T) {
	f := newFixture(t, "sha1")
	const rules = "sub/.gitattributes"
	const ordinary, tracked = "sub/asset.bin", "sub/extra.dat"
	o := payload("original")
	f.write(".gitattributes", "*.dat filter=lfs -text\n")
	f.write(rules, "*.bin filter=lfs -text\n*.dat -filter\n")
	f.write(ordinary, string(o.pointer()))
	f.write(tracked, "data")
	f.git("add", ".")
	f.git("commit", "-qm", "nested rules")
	f.discover()
	f.write(ordinary, "original")
	f.init()
	r := f.repo
	before := read(t, filepath.Join(r.GitDir, "index"))
	must(t, os.Remove(filepath.Join(f.root, rules)))
	f.write(ordinary, "ordinary bytes")
	paths := []string{rules, ordinary, tracked}
	must(t, r.CheckPaths(paths))
	view, err := r.LiveView(paths)
	must(t, err)
	for _, source := range []*Repo{r, view} {
		a, err := source.Capture(ordinary)
		must(t, err)
		b, err := source.Capture(tracked)
		must(t, err)
		if a.LFS != nil || string(a.Data) != "ordinary bytes" || b.LFS == nil || *b.LFS != payload("data") {
			t.Fatal("deleted nested rules still active or parent rules lost")
		}
	}
	rev := f.checkpoint(f.base, paths...)
	for id, path := range map[string]string{f.base: ordinary, rev: tracked} {
		objects, err := r.LFSObjects(id)
		must(t, err)
		if len(objects) != 1 || objects[path].OID == "" {
			t.Fatalf("missing retained LFS projection for %q", path)
		}
	}
	if !bytes.Equal(before, read(t, filepath.Join(r.GitDir, "index"))) {
		t.Fatal("changed live index")
	}
}

func TestLFSStatusPreservesStagedClassification(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.write(".gitattributes", "*.bin filter=lfs -text\n")
			for _, path := range []string{"edit.bin", "both.bin", "mode.bin", "clean.bin", "dirty.bin"} {
				f.write(path, string(payload("original").pointer()))
			}
			f.git("add", ".")
			f.git("commit", "-qm", "base pointers")
			f.discover()
			r := f.repo
			f.write("sub/.gitattributes", "*.asset filter=lfs -text\n")
			for _, path := range []string{"edit.bin", "both.bin", "mode.bin", "sub/new.asset"} {
				f.write(path, string(payload("staged").pointer()))
			}
			f.git("add", ".")
			// Simulate the expanded form left after a normal Git LFS add.
			f.write("sub/.gitattributes", "*.asset -filter\n")
			f.write("edit.bin", "staged")
			f.write("sub/new.asset", "staged")
			f.write("both.bin", "second")
			f.write("mode.bin", "staged")
			must(t, os.Chmod(filepath.Join(f.root, "mode.bin"), 0755))
			f.write("clean.bin", "original")
			f.write("dirty.bin", "external")
			index := read(t, filepath.Join(r.GitDir, "index"))
			want := map[string]string{
				"edit.bin": "M ", "sub/new.asset": "A ", "both.bin": "MM",
				"sub/.gitattributes": "AM", "mode.bin": "MM", "dirty.bin": " M",
			}
			for _, scan := range []func() (map[string]string, error){r.Changes, r.ReportedChanges} {
				got, err := scan()
				must(t, err)
				if !maps.Equal(got, want) {
					t.Errorf("changes %q, want %q", got, want)
				}
			}
			f.write("edit.bin", "second")
			f.write("sub/new.asset", "second")
			got, err := r.Changes()
			must(t, err)
			if got["edit.bin"] != "MM" || got["sub/new.asset"] != "AM" {
				t.Fatal("lost real unstaged edits", got)
			}
			if !bytes.Equal(index, read(t, filepath.Join(r.GitDir, "index"))) {
				t.Fatal("changed live index")
			}
		})
	}
}
