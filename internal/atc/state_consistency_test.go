package atc

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// All mutations below affect only a disposable copy of local test state.
// Simulate a damaged backup whose JSON is still syntactically valid.
func TestIncompleteWorkspaceRefusesReadsAndWrites(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("One", 1)
	d.start("Two", 2)
	d.start("Three", 3)
	d.commit("One", "auth", "owned\n")
	d.ok("--as", "Two", "claim", "other")
	d.put("other", "unfinished\n")
	d.ok("--as", "Three", "claim", "new")
	d.put("new", "released\n")
	d.ok("--as", "Three", "release")
	index := d.get(".git/index")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	state := func() string {
		t.Helper()
		var raw string
		if err := db.QueryRow("SELECT state FROM workspace").Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	original := state()
	for _, tc := range []struct{ name, change string }{
		{"null-task", `json_set(state,'$.tasks."2"',NULL)`},
		{"missing-task", `json_remove(state,'$.tasks."2"')`},
		{"id", `json_set(state,'$.tasks."1".id',8)`},
		{"parent", `json_set(state,'$.tasks."3".parent',999)`},
		{"empty-parent", `json_set(state,'$.tasks."3".parent',2)`},
		{"missing-base", `json_remove(state,'$.tasks."3".parent_tip')`},
		{"empty-checks", `json_set(state,'$.tasks."1".checks',json('[]'))`},
		{"premature-done", `json_set(state,'$.tasks."3".done',json('true'))`},
		{"needs", `json_set(state,'$.tasks."3".prerequisites',json('[999]'))`},
		{"cycle", `json_set(state,'$.tasks."2".parent',3,'$.tasks."3".prerequisites',json('[2]'))`},
		{"null-session", `json_set(state,'$.sessions.One',NULL)`},
		{"session-generation", `json_set(state,'$.sessions.One.generation',0)`},
		{"claim-owner", `json_set(state,'$.claims.other.worker','One')`},
		{"claim-lease", `json_set(state,'$.claims.other.generation',0)`},
		{"null-draft", `json_set(state,'$.drafts.new',NULL)`},
		{"draft-owner", `json_set(state,'$.drafts.new.task',99)`},
		{"generation", `json_set(state,'$.generation',0)`},
		{"integration", `json_set(state,'$.integration',json_extract(state,'$.project.base'))`},
		{"members", `json_set(state,'$.tasks."1".tip',json_extract(state,'$.project.base'))`},
		{"lease", `json_set(state,'$.project.lease_seconds',0)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec("UPDATE workspace SET state=" + tc.change); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := db.Exec("UPDATE workspace SET state=?", original); err != nil {
					t.Fatal(err)
				}
			}()
			before := state()
			if before == original {
				t.Fatal("test did not change the data")
			}
			for _, cmd := range [][]string{{"status"}, {"task", "add", "must not write"}} {
				r := d.invoke(nil, cmd...)
				if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "backup") {
					t.Errorf("%s did not diagnose inconsistent workspace: code %d error %v", cmd[0], r.code, r.err)
				}
			}
			if state() != before {
				t.Error("updated a damaged workspace")
			}
		})
	}
	if d.get("other") != "unfinished\n" || d.get("new") != "released\n" || d.get(".git/index") != index {
		t.Fatal("touched live files")
	}
	d.assertGen(1)
}

func TestPartialWorkspaceCannotRedirectFirstCheckpoint(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.commit("A", "auth", "only A\n")
	d.ok("--as", "B", "claim", "other")
	d.put("other", "only B\n")
	db := d.receiptDB()
	// This other retained tip is a real pin with the same baseline for
	// "other". It is not the base of B's independent task.
	if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.tasks."2".parent_tip',json_extract(state,'$.tasks."1".tip'))`); err != nil {
		t.Fatal(err)
	}
	result := d.invoke(nil, "--as", "B", "checkpoint", "--preview")
	if result.err != nil || result.code != prerequisite || !strings.Contains(string(result.output), "parent") {
		t.Fatalf("offered to inherit A's contribution: exit %d, err %v", result.code, result.err)
	}
	if d.get("auth") != "only A\n" || d.get("other") != "only B\n" {
		t.Fatal("touched live work")
	}
}

func TestRestoredSessionCannotAliasAnotherClaim(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "team", "--owner", "Owner", "--collaborator", "Other")
	for _, w := range []string{"Owner", "Other"} {
		d.ok("--as", w, "start", "1")
	}
	d.ok("--as", "Owner", "claim", "auth")
	d.put("auth", "owner's draft\n")
	db := d.receiptDB()
	if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.sessions.Other.id',json_extract(state,'$.sessions.Owner.id'))`); err != nil {
		t.Fatal(err)
	}
	r := d.invoke(nil, "--as", "Other", "checkpoint", "auth", "--preview")
	if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "session") {
		t.Fatalf("offered another worker's draft: exit %d, err %v", r.code, r.err)
	}
	if d.get("auth") != "owner's draft\n" {
		t.Fatal("changed live work")
	}
}

func TestLostProfileListCannotRemoveExportChecks(t *testing.T) {
	d := newDeliveryLab(t, policy)
	id := d.apply(d.exportArgs()...)["export"].(string)
	args := append(d.publishArgs(id), "--preview")
	d.expect(prerequisite, args...)
	db := d.receiptDB()
	if _, err := db.Exec(`UPDATE workspace SET state=json_remove(state,'$.tasks."1".checks')`); err != nil {
		t.Fatal(err)
	}
	r := d.invoke(nil, args...)
	if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "check") {
		t.Fatalf("offered publication without the required check: exit %d, err %v", r.code, r.err)
	}
	if d.upstreamRefs() != "" {
		t.Fatal("changed target")
	}
}

func TestGenerationEvidenceDisagreementIsNotSilentlyAdopted(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "saved\n")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE generations SET members='{}' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range [][]string{{"recover", "--preview"}, {"doctor"}, {"--as", "A", "claim", "other"}} {
		r := d.invoke(nil, cmd...)
		if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "generation") {
			t.Errorf("missed generation damage on %v: %v %v", cmd, r.code, r.err)
		}
	}
}

func TestCheckpointEvidenceRequiresReviewedOperation(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Root", "Bridge", "Writer"} {
		d.start(w, i+1)
		d.commit(w, w, "first\n")
	}
	d.apply("depends", "2", "1")
	d.apply("depends", "3", "2")
	d.commit("Root", "Root", "new base\n")
	d.apply("restack", "1")
	d.commit("Writer", "other", "new contribution\n")
	db := d.receiptDB()
	for _, tc := range []struct{ label, change string }{
		{"3.3", `json_remove(data,'$.members."1"')`},
		{"3.4", `json_set(data,'$.members."1"',json_extract(data,'$.base'))`},
		{"3.4", `json_set(data,'$.previous',json_extract(data,'$.base'))`},
		{"3.4", `json_set(data,'$.worker','unrelated')`},
		{"3.4", `json_set(data,'$.operation','another')`},
		{"3.4", `json_set(data,'$.tree','other')`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var original string
			if err := db.QueryRow("SELECT data FROM checkpoints WHERE task||'.'||number=?", tc.label).Scan(&original); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE checkpoints SET data="+tc.change+" WHERE task||'.'||number=?", tc.label); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := db.Exec("UPDATE checkpoints SET data=? WHERE task||'.'||number=?", original, tc.label); err != nil {
					t.Fatal(err)
				}
			}()
			for _, args := range [][]string{{"show", tc.label, "--stat"}, {"history", "--task", "3"}, {"check", "all", "--checkpoint", tc.label, "--wait"}, {"doctor"}, {"recover", "--preview"}} {
				r := d.invoke(nil, args...)
				if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "checkpoint") || r.data["requests"] != nil || r.data["checkpoint"] != nil {
					t.Errorf("%s accepted mismatched checkpoint evidence: exit %d", args[0], r.code)
				}
			}
		})
	}
	d.ok("doctor")
	d.ok("check", "all", "--stack", "3", "--wait")
	d.ok("check", "all", "--checkpoint", "3.3", "--wait")
}

func TestDamagedCheckpointRowsAreDiagnosed(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "first\n")
	d.commit("A", "auth", "second\n")
	d.ok("--as", "A", "claim", "other")
	d.put("other", "candidate\n")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE pristine AS SELECT * FROM checkpoints"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, change string
		current      bool
	}{
		{"gap", "DELETE FROM checkpoints WHERE number=1", false},
		{"missing-tip", "DELETE FROM checkpoints WHERE number=2", true},
		{"mismatched-column", "UPDATE checkpoints SET commit_id=(SELECT commit_id FROM pristine WHERE number=1) WHERE number=2", true},
		{"missing-member", `UPDATE checkpoints SET data=json_remove(data,'$.members."1"') WHERE number=2`, true},
		{"mismatched-parent", `UPDATE checkpoints SET data=json_set(data,'$.parent_task',5) WHERE number=2`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec(tc.change); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := db.Exec("DELETE FROM checkpoints; INSERT INTO checkpoints SELECT * FROM pristine"); err != nil {
					t.Fatal(err)
				}
			}()
			commands := [][]string{{"doctor"}, {"recover", "--preview"}}
			if tc.current {
				commands = append(commands, []string{"--as", "A", "checkpoint", "--preview"}, []string{"check", "all", "--task", "1", "--wait"})
			}
			for _, cmd := range commands {
				r := d.invoke(nil, cmd...)
				if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "checkpoint") {
					t.Errorf("%v did not diagnose %s: exit %d, err %v", cmd, tc.name, r.code, r.err)
				}
			}
		})
	}
	d.ok("doctor")
	d.apply("--as", "A", "checkpoint", "-m", "retained")
	d.assertGen(3)
}
