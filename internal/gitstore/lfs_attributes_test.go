package gitstore

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestLFSLocalOverrideBeforeClaim(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.write(".gitattributes", "[attr]asset filter=lfs -text\n*.bin asset\n")
			f.git("add", ".gitattributes")
			f.git("commit", "-qm", "rules before first asset")
			f.discover()
			f.init()
			r := f.repo
			index := read(t, filepath.Join(r.GitDir, "index"))
			const path = "art/new asset.bin"
			for _, rule := range []string{"*.bin !filter", "*.bin -filter", "[attr]asset -filter"} {
				f.write(".git/info/attributes", rule+"\n")
				must(t, r.CheckSettings()) // no tracked file matches yet
				err := r.CheckPaths([]string{"auth", path})
				if !errors.Is(err, ErrUnsupportedCheckout) || !strings.Contains(err.Error(), "info/attributes") || !strings.Contains(err.Error(), path) {
					t.Errorf("missed local mask %q for new path: %v", rule, err)
				}
			}
			f.write(".git/info/attributes", "*.dat filter=lfs -text\n")
			if err := r.CheckPaths([]string{"art/new.dat"}); !errors.Is(err, ErrUnsupportedCheckout) || !strings.Contains(err.Error(), "info/attributes") {
				t.Errorf("missed local tracking of an ordinary addition: %v", err)
			}
			f.write(".git/info/attributes", "*.bin -diff\n")
			must(t, r.CheckPaths([]string{path}))
			if !bytes.Equal(index, read(t, filepath.Join(r.GitDir, "index"))) {
				t.Fatal("changed live index")
			}
			f.write(path, "expanded asset")
			f.checkpoint(f.base, path)
		})
	}
}

func TestLFSLocalMacroCannotActivateTracking(t *testing.T) {
	f := newFixture(t, "sha1")
	f.write(".gitattributes", "[attr]asset -filter\nauth asset\n")
	f.git("add", ".gitattributes")
	f.git("commit", "-qm", "ordinary file with a macro")
	f.discover()
	f.write(".git/info/attributes", "[attr]asset filter=lfs -text\n")
	if err := f.repo.CheckSettings(); !errors.Is(err, ErrUnsupportedCheckout) || !strings.Contains(err.Error(), "info/attributes") {
		t.Errorf("accepted a local macro activating Git LFS on an ordinary file: %v", err)
	}
	f.write(".git/info/attributes", "[attr]asset -diff\n")
	f.init()
}

func TestLFSTreeAttributeBatches(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.write(".gitattributes", "*.bin filter=lfs -text\n*.unsupported ident\n")
			f.git("add", ".gitattributes")
			f.git("commit", "-qm", "versioned attributes")
			f.discover()
			paths := make([]string, attributeBatchSize+1)
			for i := range paths {
				paths[i] = fmt.Sprintf("assets/%d.txt", i)
			}
			paths[0] = "assets/first.bin"
			paths[attributeBatchSize] = "assets/last.bin"
			calls := 0
			run := func(in []byte, args ...string) ([]byte, error) {
				calls++
				return (command{dir: f.root, input: in}).run(args...)
			}
			got, err := ReadTreeAttributes(f.base, paths, run)
			must(t, err)
			if calls != 2 || !maps.Equal(got, map[string]bool{"assets/first.bin": true, "assets/last.bin": true}) {
				t.Fatalf("wrong tracking across %d batches: %v", calls, got)
			}
			paths[attributeBatchSize] = "assets/last.unsupported"
			if partial, err := ReadTreeAttributes(f.base, paths, run); !errors.Is(err, ErrUnsupportedCheckout) || partial != nil {
				t.Fatalf("lost failure in final batch or returned partial tracking: %v", err)
			}
		})
	}
}

func TestLFSTreeAttributeBatchesRejectChangedOverride(t *testing.T) {
	f := newFixture(t, "sha1")
	f.write(".git/info/attributes", "*.bin -diff\n")
	git, err := exec.LookPath("git")
	must(t, err)
	// An override installed after Git reads the first batch invalidates
	// the complete observation, even if each invocation succeeds.
	script := "#!/bin/sh\n'" + strings.ReplaceAll(git, "'", "'\\''") + "' \"$@\" || exit $?\nprintf '*.bin -filter\\n' > .git/info/attributes\n"
	must(t, os.WriteFile(filepath.Join(f.dir, "git"), []byte(script), 0700))
	t.Setenv("PATH", f.dir+":"+os.Getenv("PATH"))
	paths := make([]string, attributeBatchSize+1)
	for i := range paths {
		paths[i] = fmt.Sprintf("file-%d.bin", i)
	}
	got, err := f.repo.treeAttributes(f.root, f.base, paths)
	if err == nil || !strings.Contains(err.Error(), "info/attributes") || got != nil {
		t.Fatalf("accepted inconsistent attribute observations: %v", err)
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
