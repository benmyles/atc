package gitstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLFSRawPointerRequiresMatchingRules(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.init()
			const rules = "*.bin filter=lfs diff=lfs merge=lfs -text\n"
			f.write(".gitattributes", rules)
			f.write("prior.bin", "asset")
			parent := f.checkpoint(f.base, ".gitattributes", "prior.bin")

			// A cache hit cannot authorize interpreting ordinary text as
			// media when the live tracking change was not selected.
			f.write(".gitattributes", "")
			f.write("new.bin", string(payload("asset").pointer()))
			raw := f.capture("new.bin")
			if raw.LFS != nil {
				t.Fatal("captured plain text as LFS")
			}
			if _, err := f.repo.Commit(parent, map[string]Captured{"new.bin": raw}, "plain text"); err == nil || !strings.Contains(err.Error(), ".gitattributes") {
				t.Fatalf("expected tracking disagreement for raw text, got %v", err)
			}

			// An empty file has the same representation in either tree.
			f.write("empty.bin", "")
			next := f.checkpoint(parent, "empty.bin")
			f.write(".gitattributes", rules)
			if c := f.capture("new.bin"); !c.Pointer || c.Entry != raw.Entry {
				t.Fatal("expected same Git blob under matching LFS rules")
			}
			f.checkpoint(next, "new.bin")
		})
	}
}

func TestComparisonUsesRetainedPointerMeaning(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	const data = "edited bytes"
	pointer := string(payload(data).pointer())
	f.write(".gitattributes", "tracked filter=lfs -text\n")
	f.write("tracked", data)
	f.write("example", pointer)
	f.write("convert", data)
	paths := []string{".gitattributes", "tracked", "example", "convert"}
	rev := f.checkpoint(f.base, paths...)
	entries, err := f.repo.Entries(rev, paths)
	must(t, err)
	if entries["tracked"] != entries["example"] {
		t.Fatal("expected identical saved blobs")
	}
	f.write(".gitattributes", "tracked filter=lfs -text\nexample filter=lfs -text\nconvert filter=lfs -text\n")
	f.write("example", data)
	must(t, os.Chmod(filepath.Join(f.root, "example"), 0755))
	view, err := f.repo.ComparisonView(rev, paths, entries)
	must(t, err)
	for _, capture := range []func(string, bool) (Captured, error){view.Capture, view.MoveCapture} {
		got, err := capture("example", true)
		must(t, err)
		if got.Mode != "100755" || got.LFS != nil || string(got.Data) != data || got.Alternate != entries["example"].OID {
			t.Fatalf("expected exact bytes under ordinary rules, got %v", got.Entry)
		}
		for _, path := range []string{"tracked", "convert"} {
			got, err = capture(path, false)
			must(t, err)
			if got.LFS == nil || got.Entry != entries["tracked"] {
				t.Fatalf("lost legitimate tracking at %q: %v", path, got.Entry)
			}
		}
	}
	stale := f.capture("example")
	f.write("example", "concurrent edit")
	if _, err := view.compare("example", stale, nil); err == nil {
		t.Fatal("combined two versions during comparison")
	}
}
