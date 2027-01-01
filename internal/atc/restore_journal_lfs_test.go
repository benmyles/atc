package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreRefusesHiddenLFSEdit(t *testing.T) {
	d := newLFSLab(t)
	pointer := d.git("show", "HEAD:art/data.bin") + "\n"
	const path = "examples/sample"
	d.init()
	d.start("A", 1)
	d.commit("A", path, "original\n")
	d.commit("A", path, pointer)
	d.put(".git/info/exclude", "examples/.gitattributes\n")
	d.put("examples/.gitattributes", "sample filter=lfs -text\n")
	d.put(path, "base payload\n")
	// The ignored rule makes different raw bytes clean to exactly the
	// previous ordinary blob. That cannot authorize replacing this edit.
	d.expect(coordination, "restore", "1.1", "--preview")
	d.assertGen(2)
	if d.get(path) != "base payload\n" {
		t.Fatal("changed the external edit")
	}
	if err := os.Remove(filepath.Join(d.root, "examples/.gitattributes")); err != nil {
		t.Fatal(err)
	}
	d.put(path, pointer)
	d.apply("restore", "1.1")
	d.assertGen(3)
}

func TestRestoreRechecksTrackingOfAbsentAsset(t *testing.T) {
	for _, phase := range []string{"preview", "restore-before-write", "restore-after-write", "history-in-transaction"} {
		t.Run(phase, func(t *testing.T) {
			d := newLFSLab(t)
			const path, rules = "art/nested/new.bin", "art/nested/.gitattributes"
			d.put(".git/info/exclude", rules+"\n")
			d.init()
			d.start("A", 1)
			d.commit("A", path, "expanded\n")
			d.ok("--as", "A", "claim", path)
			if err := os.Remove(filepath.Join(d.root, path)); err != nil {
				t.Fatal(err)
			}
			d.ok("--as", "A", "checkpoint", "-m", "remove asset")
			plan := d.ok("restore", "1.1", "--preview")
			cmd := []string{"restore", "1.1", "--apply", plan["plan"].(string)}
			override := func() { d.put(rules, "*.bin -filter\n") }
			resume := false
			switch phase {
			case "preview":
				override()
				d.expect(coordination, "restore", "1.1", "--preview")
			case "restore-before-write":
				d.crash(phase, cmd...)
				override()
				if d.apply("recover")["aborted"] == nil {
					t.Fatal("recovery ignored a new override")
				}
			default:
				got := d.pausedCommand(phase, override, cmd...)
				if got.err != nil || got.code != coordination {
					t.Fatalf("credited a restore with different tracking: %s", got.output)
				}
				d.expect(coordination, "recover", "--preview")
				resume = true
			}
			d.assertGen(2)
			if err := os.Remove(filepath.Join(d.root, rules)); err != nil {
				t.Fatal(err)
			}
			if resume {
				d.apply("recover")
			} else {
				d.apply("restore", "1.1")
			}
			d.assertGen(3)
			if d.get(path) != "expanded\n" {
				t.Fatal("recovery did not preserve the expanded asset")
			}
		})
	}
}

func TestRecoverChecksRestoreProjectionBeforeWriting(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	d.start("A", 1)
	d.commit("A", "art/data.bin", "first\n")
	d.commit("A", "art/data.bin", "second\n")
	plan := d.ok("restore", "1.1", "--preview")
	d.crash("history-pinned", "restore", "1.1", "--apply", plan["plan"].(string), "--request-id", "prepared")
	d.damagedJournal("prepared", map[string]string{
		"wrong-baseline":        `intent=json_set(intent,'$.plan.before."art/data.bin".oid','different')`,
		"unexpected-pointer":    `intent=json_set(intent,'$.plan.proposed."art/data.bin".pointer',json('true'))`,
		"missing-target-object": `intent=json_remove(intent,'$.plan.proposed."art/data.bin".lfs')`,
		"missing-source-object": `intent=json_remove(intent,'$.plan.before."art/data.bin".lfs')`,
		"wrong-size":            `intent=json_set(intent,'$.plan.proposed."art/data.bin".lfs.size',999)`,
		"wrong-source":          `intent=json_set(intent,'$.plan.source','1.2','$.checkpoint.source','1.2')`,
	})
	if d.get("art/data.bin") != "second\n" {
		t.Fatal("inspection replaced the live asset")
	}
	d.apply("recover")
	if d.get("art/data.bin") != "first\n" {
		t.Fatal("recovery did not install the expanded asset")
	}
	d.assertGen(3)
}

func TestRecoverRejectsContradictoryRestorePhases(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	d.start("A", 1)
	d.commit("A", "art/data.bin", "first\n")
	d.commit("A", "art/data.bin", "second\n")
	plan := d.ok("restore", "1.1", "--preview")
	d.crash("restore-after-write", "restore", "1.1", "--apply", plan["plan"].(string), "--request-id", "written")
	d.damagedJournal("written", map[string]string{"regressed": "phase='pinned'"})
	dir := filepath.Join(d.state, "restore", digest("written"))
	raw, err := os.ReadFile(filepath.Join(dir, "applied.json"))
	if err != nil {
		t.Fatal(err)
	}
	finished := filepath.Join(dir, "finished.json")
	if err = os.WriteFile(finished, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if m := d.expect(coordination, "recover", "--preview"); !strings.Contains(encode(m), "journal") {
		t.Fatal(m)
	}
	if err = os.Remove(finished); err != nil {
		t.Fatal(err)
	}
	d.assertGen(2)
	d.apply("recover")
	d.assertGen(3)
	if d.get("art/data.bin") != "first\n" {
		t.Fatal("lost asset during recovery")
	}
}
