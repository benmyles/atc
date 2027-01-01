package atc

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func examplePointer(data string) string {
	return fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%x\nsize %d\n", sha256.Sum256([]byte(data)), len(data))
}

func TestLFSSameBlobConversionGuidance(t *testing.T) {
	for _, direction := range []string{"adding", "removing"} {
		t.Run(direction, func(t *testing.T) {
			d := newLab(t, policy)
			const path, data = "sample", "asset\n"
			before, after := "sample -filter -text\n", "sample filter=lfs -text\n"
			original, proposed := examplePointer(data), data
			if direction == "removing" {
				before, after = after, before
				original, proposed = proposed, original
			}
			d.put(".gitattributes", before)
			d.put(path, examplePointer(data))
			d.git("add", ".")
			d.git("commit", "-qm", "pointer blob")
			d.put(path, original)
			d.init()
			d.start("W", 1)
			d.ok("--as", "W", "claim", path, ".gitattributes")
			d.put(".gitattributes", after)
			d.put(path, proposed)
			got := d.expect(coordination, "--as", "W", "checkpoint", "--preview")
			message := obj(got["error"])["message"].(string)
			for _, want := range []string{direction, path, "Git blob and mode", "separate review"} {
				if !strings.Contains(message, want) {
					t.Errorf("missing %q in %q", want, message)
				}
			}
			explicit := d.expect(coordination, "--as", "W", "checkpoint", ".gitattributes", path, "--preview")
			message = obj(explicit["error"])["message"].(string)
			for _, want := range []string{path, "Git blob and mode", "separate review"} {
				if !strings.Contains(message, want) {
					t.Errorf("missing %q in explicit selection guidance %q", want, message)
				}
			}
			d.assertGen(0)
			if d.get(path) != proposed {
				t.Fatal("changed the unselected file")
			}
			d.put(path, "new content\n")
			d.ok("--as", "W", "checkpoint", "-m", "convert edited file")
			d.assertGen(1)
		})
	}
}

func TestLFSConversionWithModeChangeReviewsSelectedRules(t *testing.T) {
	d := newLab(t, policy)
	const path, data = "art/sample", "expanded bytes\n"
	d.put(path, examplePointer(data))
	d.git("add", "art")
	d.git("commit", "-qm", "ordinary pointer text")
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", path, ".gitattributes")
	d.put(".gitattributes", "art/sample filter=lfs -text\n")
	d.put(path, data)
	if err := os.Chmod(filepath.Join(d.root, path), 0755); err != nil {
		t.Fatal(err)
	}
	// The file alone is an ordinary edit. With its new rules selected,
	// the pointer blob is the same and only its Git mode changes.
	if got := d.ok("diff", path)["diff"].(string); !strings.Contains(got, "+"+data) {
		t.Fatalf("unselected rule hid an ordinary edit: %q", got)
	}
	d.expect(coordination, "--as", "W", "checkpoint", path, "--preview")
	before := d.ok("--as", "W", "diff", "--mine")["diff"].(string)
	stat := d.ok("--as", "W", "diff", "--mine", "--stat")["stat"]
	d.ok("--as", "W", "checkpoint", "-m", "track executable asset")
	if saved := d.ok("show", "1.1")["diff"].(string); saved != before || strings.Contains(before, data) || !strings.Contains(before, "new mode 100755") {
		t.Fatalf("review differs from the saved conversion: %q vs %q", before, saved)
	}
	if saved := d.ok("show", "1.1", "--stat")["stat"]; encode(stat) != encode(saved) {
		t.Fatal("wrong conversion statistics", stat, saved)
	}
}

func TestIgnoredLFSRuleCannotHideOrdinaryBytes(t *testing.T) {
	d := newLab(t, policy)
	const data = "ordinary bytes\n"
	pointer := examplePointer(data)
	d.put("art/sample", pointer)
	d.git("add", "art")
	d.git("commit", "-qm", "ordinary pointer example")
	d.init()
	d.start("W", 1)
	d.commit("W", "other", "checkpoint\n")
	d.ok("--as", "W", "done")
	d.put(".git/info/exclude", "art/.gitattributes\n")
	d.put("art/.gitattributes", "sample filter=lfs -text\n")
	d.put("art/sample", data)
	if changes := d.ok("status")["changes"]; !strings.Contains(encode(changes), "art/sample") {
		t.Errorf("ignored rule hid an edit in status: %v", changes)
	}
	for _, args := range [][]string{{"diff"}, {"diff", "art/sample"}} {
		if patch := d.ok(args...)["diff"].(string); !strings.Contains(patch, "+ordinary bytes") {
			t.Errorf("%q hid an ordinary edit: %q", args, patch)
		}
	}
	d.expect(coordination, "check", "all", "--workspace", "--final", "--wait")
	d.put("art/sample", pointer)
	d.ok("check", "all", "--workspace", "--final", "--wait")
}

func TestLFSTrackingLeavesUnselectedPointerTextAlone(t *testing.T) {
	d := newLab(t, policy)
	const data = "asset\n"
	d.put("art/sample", examplePointer(data))
	d.put("art/convert", data)
	d.git("add", "art")
	d.git("commit", "-qm", "ordinary files")
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "art/.gitattributes", "art/convert")
	d.put("art/.gitattributes", "convert filter=lfs -text\nsample filter=lfs -text\n")
	d.expect(coordination, "--as", "W", "checkpoint", "--preview")
	d.assertGen(0)
	d.put("art/.gitattributes", "convert filter=lfs -text\n")
	if patch := d.ok("--as", "W", "diff", "--mine")["diff"].(string); !strings.Contains(patch, "+oid sha256:") {
		t.Fatalf("conversion missing from review: %q", patch)
	}
	d.ok("--as", "W", "checkpoint", "-m", "track only the claimed file")
	if changes := d.ok("status")["changes"]; len(list(changes)) != 0 {
		t.Fatalf("wrong projection after conversion: %v", changes)
	}
}
