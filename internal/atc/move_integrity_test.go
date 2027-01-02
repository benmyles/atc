package atc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAmbiguousMoveWithReplacementSource(t *testing.T) {
	for _, end := range []string{"release", "stop"} {
		t.Run(end, func(t *testing.T) {
			d := movedDraft(t, false)
			d.put("from", "new source\n")
			d.put("auth", d.get("to"))
			if end == "release" {
				d.expect(coordination, "--as", "W", "release")
				d.ok("--as", "W", "release", "from", "to")
				d.ok("--as", "W", "release", "auth")
			} else {
				d.ok("--as", "W", "stop")
			}
			d.ok("task", "assign", "1", "--to", "N")
			d.ok("--as", "N", "start", "1")
			for _, path := range []string{"from", "to", "auth"} {
				d.ok("--as", "N", "read", path)
			}
			d.expect(coordination, "--as", "N", "claim", "--review", "to")
			d.ok("--as", "N", "claim", "--review", "from", "to", "auth")
			d.apply("--as", "N", "checkpoint", "from", "to", "-m", "after replacement")
			d.assertGen(1)
		})
	}
}

func TestInterruptedPairRequiresBothAfterEditing(t *testing.T) {
	d := movedDraft(t, false)
	db := d.receiptDB()
	if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.claims.from.expires',1)`); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "W", "start", "1")
	d.ok("--as", "W", "release")
	for _, path := range []string{"from", "to"} {
		d.ok("--as", "W", "read", path)
	}
	d.ok("--as", "W", "claim", "--review", "from", "to")
	d.put("to", "edited after interruption\n")
	d.expect(coordination, "--as", "W", "checkpoint", "to", "--preview")
	d.expect(coordination, "--as", "W", "release", "from")
	d.apply("--as", "W", "checkpoint", "from", "to", "-m", "reviewed pair")
}

func TestDraftRetainsAlternativeObservationAcrossRelease(t *testing.T) {
	d := newLFSLab(t)
	const src, dest, rules = "art/new.bin", "plain", "art/.gitattributes"
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", src, dest, rules)
	d.put(src, "draft across tracking rules\n")
	d.ok("--as", "W", "read", src)
	old := d.get(rules)
	d.put(rules, "")
	d.ok("--as", "W", "release", src)
	d.ok("--as", "W", "claim", src)
	if err := os.Rename(filepath.Join(d.root, src), filepath.Join(d.root, dest)); err != nil {
		t.Fatal(err)
	}
	d.put(rules, old)
	d.apply("--as", "W", "checkpoint", src, dest, "-m", "same draft moved")
}

func TestMoveSourceDisappearsInsideTransaction(t *testing.T) {
	for _, source := range []string{"observed", "released", "preexisting"} {
		t.Run(source, func(t *testing.T) {
			d := newLFSLab(t)
			const from, to = "plain", "art/new.bin"
			const body = "not an independent copy\n"
			if source == "preexisting" {
				d.put(from, body)
			}
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			if source != "preexisting" {
				d.ok("--as", "A", "claim", from)
				d.put(from, body)
				if source == "released" {
					d.ok("--as", "A", "release")
				} else {
					d.ok("--as", "A", "read", from)
				}
			}
			d.ok("--as", "B", "claim", to)
			d.put(to, body)
			moved := d.pausedCommand("history-in-transaction", func() {
				if err := os.Remove(filepath.Join(d.root, from)); err != nil {
					t.Fatal(err)
				}
			}, "--as", "B", "checkpoint", to, "-m", "copy")
			if moved.err != nil || moved.code != coordination {
				t.Fatalf("missing source approved after preflight: %v %s", moved.err, moved.output)
			}
			d.assertGen(0)
			d.put(from, body)
			d.apply("--as", "B", "checkpoint", to, "-m", "independent copy")
			d.assertGen(1)
		})
	}
}

func TestCheckpointWatchesOnlyRelevantCopySources(t *testing.T) {
	for _, mode := range []string{"unchanged", "rules", "unrelated"} {
		t.Run(mode, func(t *testing.T) {
			d := newLFSLab(t)
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			const src, dst = "notes/plain", "art/new.bin"
			d.ok("--as", "A", "claim", src)
			d.put(src, "original source\n")
			d.ok("--as", "A", "read", src)
			d.ok("--as", "B", "claim", dst)
			body := d.get(src)
			if mode == "unrelated" {
				body = "independent asset\n"
			}
			d.put(dst, body)
			saved := d.pausedCommand("history-in-transaction", func() {
				switch mode {
				case "rules":
					d.put("notes/.gitattributes", "plain filter=lfs -text\n")
				case "unrelated":
					d.put(src, "still editing this unrelated file\n")
				}
			}, "--as", "B", "checkpoint", dst, "-m", "copy")
			if mode == "rules" {
				if saved.err != nil || saved.code != coordination {
					t.Fatalf("source rules changed at commit: %v %s", saved.err, saved.output)
				}
				d.assertGen(0)
				if err := os.Remove(filepath.Join(d.root, "notes/.gitattributes")); err != nil {
					t.Fatal(err)
				}
				d.apply("--as", "B", "checkpoint", dst, "-m", "reviewed")
			} else if saved.err != nil || saved.code != 0 {
				t.Fatalf("independent task: %v %s", saved.err, saved.output)
			}
			d.assertGen(1)
		})
	}
}
