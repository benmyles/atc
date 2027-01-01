package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileRefusesDisappearingUntrackedFile(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.put("untracked", "human edit\n")
	r := d.pausedCommand("reconcile-before-observation", func() {
		if err := os.Remove(filepath.Join(d.root, "untracked")); err != nil {
			t.Fatal(err)
		}
	}, "reconcile", "--preview")
	if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "disappeared") {
		t.Fatalf("accepted missing untracked file: %s", r.output)
	}
	d.assertGen(0)
	d.put("untracked", "updated human edit\n")
	d.apply("reconcile")
	d.assertGen(1)
}

func TestReconcileKeepsSourceOfNewPointerInReleasedDraft(t *testing.T) {
	d := newLFSLab(t)
	const from, to = "plain", "art/new.bin"
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.ok("--as", "A", "claim", from)
	d.put(from, d.get("art/data.bin"))
	d.ok("--as", "A", "read", from)
	d.ok("--as", "B", "claim", to)
	d.put(to, "unrelated draft\n")
	d.ok("--as", "B", "release")
	if err := os.Remove(filepath.Join(d.root, from)); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "A", "release")
	// These pointers were not present when B released the draft. Keep
	// unresolved origins until the payload can be compared, then preserve
	// any actual match with the newly observed pointer.
	var preview M
	for _, pointer := range []string{examplePointer("unavailable"), d.git("show", "HEAD:art/data.bin") + "\n"} {
		d.put(to, pointer)
		preview = d.ok("reconcile", "--preview")
		if obj(obj(preview["review"])["reconcile"])["retire_draft_origins"] != nil {
			t.Fatal("lost an unresolved ordinary source")
		}
	}
	d.ok("reconcile", "--apply", preview["plan"].(string))
	d.ok("--as", "B", "read", to)
	d.ok("--as", "B", "claim", "--review", to)
	d.expect(coordination, "--as", "B", "checkpoint", "--preview")
	d.assertGen(1)
}

// Moving a draft across the tracking boundary gives the same live bytes a
// different Git blob ID. Reconciliation must keep the original observation.
func TestReconcilePreservesLFSDraftOrigin(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		changed        bool
	}{
		{"to-plain", "art/new.bin", "plain", false},
		{"to-lfs", "plain", "art/new.bin", false},
		{"edited-after-release", "art/new.bin", "plain", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newLFSLab(t)
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			d.ok("--as", "A", "claim", tc.from)
			d.put(tc.from, "uncommitted\n")
			d.ok("--as", "A", "read", tc.from)
			d.ok("--as", "B", "claim", tc.to)
			if err := os.Rename(filepath.Join(d.root, tc.from), filepath.Join(d.root, tc.to)); err != nil {
				t.Fatal(err)
			}
			d.ok("--as", "A", "release")
			d.ok("--as", "B", "release")
			if tc.changed {
				d.put(tc.to, "changed after release\n")
			}
			preview := d.ok("reconcile", "--preview")
			if obj(obj(preview["review"])["reconcile"])["retire_draft_origins"] != nil {
				t.Fatal("reconciliation would forget the source of a moved draft")
			}
			d.ok("reconcile", "--apply", preview["plan"].(string))
			if tc.changed {
				d.put(tc.to, "uncommitted\n")
			}
			d.ok("--as", "B", "claim", tc.to)
			d.expect(coordination, "--as", "B", "checkpoint", "--preview")
			d.assertGen(1)
		})
	}
}
