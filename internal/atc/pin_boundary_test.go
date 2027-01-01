package atc

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Fault injection on a disposable private store while the CLI holds its
// history lock. Read the prepared candidate from its committed journal.
func (d *lab) prepared() intent {
	d.t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		d.t.Fatal(err)
	}
	defer db.Close()
	var text string
	if err := db.QueryRow("SELECT intent FROM operations WHERE phase IN ('pinned','writing')").Scan(&text); err != nil {
		d.t.Fatal(err)
	}
	var record intent
	if err = json.Unmarshal([]byte(text), &record); err != nil {
		d.t.Fatal(err)
	}
	return record
}
func (d *lab) losePin(oid string) {
	d.t.Helper()
	if len(oid) != 40 && len(oid) != 64 {
		d.t.Fatal("invalid fixture object ID")
	}
	if err := os.Remove(filepath.Join(d.state, "objects.git", "refs", "atc", "pins", oid)); err != nil {
		d.t.Fatal(err)
	}
}

func TestPinLossBeforeCheckpointPublication(t *testing.T) {
	for _, tc := range []struct{ point, target string }{
		{"history-pinned", "tip"}, {"history-before-transaction", "integration"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			d.commit("A", "auth", "one\n")
			d.ok("--as", "B", "claim", "other")
			d.put("other", "two\n")
			r := d.pausedCommand(tc.point, func() {
				prepared := d.prepared()
				if prepared.NewTip == prepared.Integration {
					t.Fatal("wanted distinct candidate commits")
				}
				if tc.target == "tip" {
					d.losePin(prepared.NewTip)
				} else {
					d.losePin(prepared.Integration)
				}
			}, "--as", "B", "checkpoint", "-m", "candidate")
			if r.err != nil || r.code != prerequisite {
				t.Fatalf("candidate published after losing %s: %s", tc.target, r.output)
			}
			got := d.ok("status")
			if got["pending"] != "" || obj(got["claims"])["other"] == nil || d.get("other") != "two\n" {
				t.Fatal("lost editable state", got)
			}
			d.assertGen(1)
			d.ok("--as", "B", "checkpoint", "-m", "save with both pins")
			d.assertGen(2)
		})
	}
}
func TestPinLossBeforeRestoreMustNotWrite(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "one\n")
	d.commit("A", "auth", "two\n")
	plan := d.ok("restore", "1.1", "--preview")
	r := d.pausedCommand("restore-before-write", func() { d.losePin(d.prepared().NewTip) }, "restore", "1.1", "--apply", plan["plan"].(string))
	if r.err != nil || r.code != prerequisite || d.get("auth") != "two\n" || d.ok("status")["pending"] != "" {
		t.Fatalf("wrote or stranded an unpinned restore: %s", r.output)
	}
	d.assertGen(2)
	d.apply("restore", "1.1")
	d.assertGen(3)
}
