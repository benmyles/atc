package atc

import (
	"os"
	"path/filepath"
	"testing"
)

func movedLFSDraft(t *testing.T, from, to string) *lab {
	t.Helper()
	d := newLFSLab(t)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", from)
	d.put(from, "move across tracking boundary\n")
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "claim", from, to)
	if err := os.Rename(filepath.Join(d.root, from), filepath.Join(d.root, to)); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestLFSDraftMoveHandoff(t *testing.T) {
	for _, pair := range [][2]string{{"art/new.bin", "plain"}, {"plain", "art/new.bin"}} {
		from, to := pair[0], pair[1]
		t.Run(from, func(t *testing.T) {
			d := movedLFSDraft(t, from, to)
			for _, path := range pair {
				d.expect(coordination, "--as", "A", "release", path)
			}
			res := d.ok("--as", "A", "release")
			if len(list(res["drafts"])) != 2 {
				t.Fatal("lost the unchanged source", res)
			}
			d.ok("--as", "A", "handoff", "1", "--to", "B")
			d.ok("--as", "B", "start", "1")
			for _, path := range pair {
				d.ok("--as", "B", "read", path)
				d.expect(coordination, "--as", "B", "claim", "--review", path)
			}
			d.ok("--as", "B", "claim", "--review", from, to)
			d.put(to, "edited after review\n")
			d.expect(coordination, "--as", "B", "checkpoint", to, "--preview")
			d.crash("history-pinned", "--as", "B", "checkpoint", from, to, "-m", "move")
			d.apply("recover")
			if d.get(to) != "edited after review\n" || len(obj(d.ok("status")["claims"])) != 0 {
				t.Fatal("recovery did not finish the reviewed move")
			}
			d.assertGen(1)
		})
	}
}

func TestLFSDraftMoveInterruption(t *testing.T) {
	const from, to = "art/new.bin", "plain"
	for _, cause := range []string{"source expires", "target expires", "stop with identical edit"} {
		t.Run(cause, func(t *testing.T) {
			d := movedLFSDraft(t, from, to)
			paths := []string{from, to}
			if cause == "stop with identical edit" {
				d.ok("--as", "A", "claim", "art/copy.bin")
				d.put("art/copy.bin", d.get(to))
				paths = append(paths, "art/copy.bin")
				d.expect(coordination, "--as", "A", "release")
				d.ok("--as", "A", "stop")
			} else {
				first, second := from, to
				if cause == "target expires" {
					first, second = second, first
				}
				db := d.receiptDB()
				if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.claims."'||?||'".expires',1)`, first); err != nil {
					t.Fatal(err)
				}
				d.ok("--as", "A", "start", "1")
				d.expect(coordination, "--as", "A", "checkpoint", second, "--preview")
				d.ok("--as", "A", "release", second)
			}
			d.ok("task", "assign", "1", "--to", "B")
			d.ok("--as", "B", "start", "1")
			drafts := obj(d.ok("status")["drafts"])
			for _, p := range paths {
				if drafts[p] == nil || obj(drafts[p])["move_group"] == nil {
					t.Fatalf("lost interrupted move at %s: %v", p, drafts)
				}
				d.ok("--as", "B", "read", p)
			}
			d.expect(coordination, "--as", "B", "claim", "--review", to)
			d.ok(append([]string{"--as", "B", "claim", "--review"}, paths...)...)
			d.expect(coordination, "--as", "B", "checkpoint", to, "--preview")
			d.apply("--as", "B", "checkpoint", from, to, "-m", "both")
			d.assertGen(1)
		})
	}
}

func TestLFSMoveCopyAcrossTrackingBoundary(t *testing.T) {
	const from, to, copyPath = "art/new.bin", "plain", "art/copy.bin"
	for _, when := range []string{"joint review", "explicit release", "later copy"} {
		t.Run(when, func(t *testing.T) {
			d := movedLFSDraft(t, from, to)
			d.ok("--as", "A", "claim", copyPath)
			if when != "later copy" {
				d.put(copyPath, d.get(to))
			}
			d.ok("--as", "A", "release", from, to)
			if when == "later copy" {
				d.put(copyPath, d.get(to))
			}
			d.ok("--as", "A", "release", copyPath)
			if when != "joint review" {
				d.put(to, "changed before review\n")
			}
			for _, path := range []string{from, to, copyPath} {
				d.ok("--as", "A", "read", path)
			}
			d.ok("--as", "A", "claim", "--review", from, to, copyPath)
			d.put(to, "changed after review\n")
			if when == "later copy" {
				d.expect(coordination, "--as", "A", "checkpoint", from, to, "--preview")
				d.assertGen(0)
				return
			}
			d.apply("--as", "A", "checkpoint", from, to, "-m", "move")
			d.apply("--as", "A", "checkpoint", copyPath, "-m", "copy")
			d.assertGen(2)
		})
	}
}

func TestLFSPointerCannotAbsorbOrdinaryDraft(t *testing.T) {
	for _, stage := range []string{"observed", "released"} {
		t.Run(stage, func(t *testing.T) {
			d := newLFSLab(t)
			const from, to = "plain", "art/new.bin"
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			d.ok("--as", "A", "claim", from)
			d.put(from, d.get("art/data.bin"))
			if stage == "released" {
				d.ok("--as", "A", "release", from)
			} else {
				d.ok("--as", "A", "read", from)
			}
			d.ok("--as", "B", "claim", to)
			if err := os.Remove(filepath.Join(d.root, from)); err != nil {
				t.Fatal(err)
			}
			d.put(to, d.git("show", "HEAD:art/data.bin")+"\n")
			d.expect(coordination, "--as", "B", "checkpoint", to, "--preview")
			if stage == "observed" {
				d.ok("--as", "A", "release", from)
				released := d.ok("--as", "B", "release", to)
				if obj(list(released["drafts"])[0])["observed_alternate"] == nil {
					t.Fatal("lost evidence of a possible cross-task move", released)
				}
			}
			d.assertGen(0)
		})
	}
}

func TestLFSPointerMoveHandoffAfterCachePrune(t *testing.T) {
	d := newLFSLab(t)
	const from, to = "plain", "art/new.bin"
	data := d.get("art/data.bin")
	pointer := d.git("show", "HEAD:art/data.bin") + "\n"
	d.init()
	if err := os.Remove(mediaFile(filepath.Join(d.root, ".git"), data)); err != nil {
		t.Fatal(err)
	}
	d.start("A", 1)
	d.ok("--as", "A", "claim", from, to)
	d.put(from, data)
	d.ok("--as", "A", "read", from)
	if err := os.Remove(filepath.Join(d.root, from)); err != nil {
		t.Fatal(err)
	}
	d.put(to, pointer)
	d.expect(coordination, "--as", "A", "release", from)
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "handoff", "1", "--to", "B")
	d.ok("--as", "B", "start", "1")
	d.ok("--as", "B", "read", from)
	d.ok("--as", "B", "read", to)
	d.ok("--as", "B", "claim", "--review", from, to)
	d.crash("history-pinned", "--as", "B", "checkpoint", from, to, "-m", "pointer move")
	d.apply("recover")
	d.assertGen(1)
	if d.get(to) != pointer {
		t.Fatal("checkpoint unexpectedly hydrated pointer")
	}
}

func TestLFSPointerMoveRecheckedOnRecovery(t *testing.T) {
	d := newLFSLab(t)
	const from, to = "plain", "art/new.bin"
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.ok("--as", "A", "claim", from)
	d.put(from, d.get("art/data.bin"))
	d.ok("--as", "A", "read", from)
	d.ok("--as", "B", "claim", to)
	d.put(to, d.git("show", "HEAD:art/data.bin")+"\n")
	d.crash("history-pinned", "--as", "B", "checkpoint", to, "-m", "independent copy")
	if err := os.Remove(filepath.Join(d.root, from)); err != nil {
		t.Fatal(err)
	}
	if d.apply("recover")["aborted"] == nil {
		t.Fatal("source disappeared but the copy was credited")
	}
	d.assertGen(0)
}

func TestLFSMoveAfterReadingBothProjections(t *testing.T) {
	d := newLFSLab(t)
	const from, to, rules = "art/new.bin", "plain", "art/.gitattributes"
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", from, to, rules, "copy")
	d.put(from, d.get("art/data.bin"))
	d.ok("--as", "A", "read", from)
	original := d.get(rules)
	d.put(rules, "")
	d.ok("--as", "A", "read", from)
	d.put(rules, original)
	if err := os.Rename(filepath.Join(d.root, from), filepath.Join(d.root, to)); err != nil {
		t.Fatal(err)
	}
	// A different candidate matching only the pointer is still ambiguous.
	d.put("copy", d.git("show", "HEAD:art/data.bin")+"\n")
	d.expect(coordination, "--as", "A", "release")
	if err := os.Remove(filepath.Join(d.root, "copy")); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "--as", "A", "release", to)
	d.ok("--as", "A", "release", from, to)
	d.ok("--as", "A", "release", rules, "copy")
	d.ok("--as", "A", "handoff", "1", "--to", "B")
	d.ok("--as", "B", "start", "1")
	d.ok("--as", "B", "read", from)
	d.ok("--as", "B", "read", to)
	d.ok("--as", "B", "claim", "--review", from, to)
	d.apply("--as", "B", "checkpoint", from, to, "-m", "one reviewed move")
	d.assertGen(1)
}
