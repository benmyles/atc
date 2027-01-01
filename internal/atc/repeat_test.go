package atc

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitTrustWithoutPolicyKeepsRecordedApproval(t *testing.T) {
	d := newLab(t, "")
	for i := 0; i < 2; i++ {
		m := d.ok("init", "--trust")
		if m["trusted"] != false || m["trusted_digest"] != "" || !strings.Contains(encode(m["guidance"]), "atc.toml") {
			t.Errorf("empty approval looks successful: trusted=%v guidance=%v", m["trusted"], m["guidance"])
		}
	}
	const cfg = "lease_seconds=45\n" + policy
	d.put("atc.toml", cfg)
	m := d.ok("init", "--trust")
	id := m["trusted_digest"].(string)
	if m["trusted"] != true || id == "" {
		t.Error("missing grant", m["trusted"])
	}
	if err := os.Remove(filepath.Join(d.root, "atc.toml")); err != nil {
		t.Fatal(err)
	}
	if r := d.invoke(nil, "init", "--trust"); r.code != prerequisite || !strings.Contains(string(r.output), "atc.toml") {
		t.Error("silently replaced a recorded approval", r.code)
	}
	if x := d.ok("init"); obj(x["project"])["lease_seconds"] != float64(45) || obj(x["project"])["trusted_digest"] != id {
		t.Error("removed approval or reset lease")
	}
	if d.ok("doctor")["trusted"] != false {
		t.Error("a missing policy is not available")
	}
	d.expect(prerequisite, "quick")
	d.put("atc.toml", cfg)
	if d.ok("doctor")["trusted"] != true {
		t.Error("lost matching grant")
	}
	d.ok("quick")
}

func TestApprovalRechecksPolicyAtCommit(t *testing.T) {
	d := newLab(t, "lease_seconds=40\n"+policy)
	first := d.ok("init", "--trust")
	d.put("atc.toml", "lease_seconds=60\n"+policy)
	approved := d.ok("doctor")["config_digest"].(string)
	before := d.ok("status")["sequence"]
	result := d.pausedCommand("trust-in-transaction", func() {
		d.put("atc.toml", "lease_seconds=90\n"+policy)
	}, "trust", "--digest", approved)
	if result.code != coordination || !strings.Contains(string(result.output), "atc.toml") {
		t.Fatalf("policy changed during approval, exit=%d", result.code)
	}
	m := obj(d.ok("init")["project"])
	if m["lease_seconds"] != float64(40) || m["trusted_digest"] != first["trusted_digest"] || d.ok("status")["sequence"] != before {
		t.Error("incomplete rollback of changed approval")
	}
	now := d.ok("doctor")["config_digest"].(string)
	d.ok("trust", "--digest", now)
	if obj(d.ok("init")["project"])["lease_seconds"] != float64(90) {
		t.Fatal("fresh grant did not set the lease")
	}
}

func TestInitTrustRepeatHasConsistentResult(t *testing.T) {
	d := newLab(t, "lease_seconds=45\n"+policy)
	first := d.ok("init", "--trust")
	d.start("W", 1)
	d.commit("W", "auth", "private edit\n")
	again := d.ok("init", "--trust")
	if again["existing"] != true || first["state"] != again["state"] || encode(first["project"]) != encode(again["project"]) {
		t.Fatalf("trusted retry lost project or state: %v", again)
	}
	d.put("atc.toml", "lease_seconds=60\n"+policy)
	changed := d.ok("init", "--trust")
	p := obj(changed["project"])
	if changed["state"] != first["state"] || p["lease_seconds"] != float64(60) || p["trusted_digest"] != changed["trusted_digest"] || p["trusted_digest"] == obj(first["project"])["trusted_digest"] {
		t.Fatal("trust response does not describe newly accepted policy", changed)
	}
	d.assertGen(1)
}

func TestRepeatedDonePreservesFinal(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "finished\n")
	original := d.ok("--as", "W", "done")
	request := requestID(d.ok("check", "all", "--workspace", "--final"))
	at := d.ok("status")["sequence"]
	if v := d.ok("--as", "W", "done"); encode(v) != encode(original) {
		t.Fatal(v)
	}
	if r := d.ok("receipt", request); r["applicable"] != true {
		t.Errorf("duplicate done invalidated the final: %v", r["outdated"])
	}
	if seq := d.ok("status")["sequence"]; seq != at {
		t.Errorf("duplicate event: %v -> %v", at, seq)
	}
	d.ok("--as", "W", "start", "1")
	if d.ok("receipt", request)["applicable"] == true {
		t.Fatal("actually reopening a task should invalidate the final")
	}
}

func TestRepeatAssignmentDoesNotResetHandoffOrApproval(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Original", 1)
	d.commit("Original", "auth", "from the first worker\n")
	d.ok("--as", "Original", "handoff", "1", "--to", "Receiver", "--note", "Check the expiry boundary")
	session := d.ok("--as", "Receiver", "start", "1")["session"].(string)
	d.ok("--as", "Receiver", "done")
	final := requestID(d.ok("check", "all", "--workspace", "--final"))
	before := d.ok("status")
	result := d.ok("task", "assign", "1", "--to", "Receiver")
	if task := obj(result["task"]); task["note"] != "Check the expiry boundary" || task["done"] != true {
		t.Error("duplicate assignment changed task", task)
	}
	after := d.ok("status")
	if after["sequence"] != before["sequence"] || encode(after["sessions"]) != encode(before["sessions"]) {
		t.Error("duplicate assignment closed a session or sent another handoff")
	}
	if d.ok("receipt", final)["applicable"] != true {
		t.Error("invalidated final evidence")
	}
	d.ok("--as", "Receiver", "--session", session, "start", "1")
	d.ok("--as", "Receiver", "claim", "other")
	d.ok("task", "assign", "1", "--owner", "Receiver")
	d.expect(coordination, "task", "assign", "1", "--to", "Next")
	d.ok("--as", "Receiver", "--session", session, "release")
	d.ok("task", "assign", "1", "--to", "Next")
	d.expect(coordination, "--as", "Receiver", "--session", session, "status")
	d.ok("--as", "Next", "start", "1")
}

func TestTaskRollbackDoesNotPrintProvisionalState(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "saved\n")
	before := d.ok("status")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER stop_task BEFORE UPDATE ON workspace
	BEGIN SELECT RAISE(ABORT,'injected write failure'); END`); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--as", "A", "done"}, {"task", "assign", "1", "--to", "B"}, {"--as", "A", "handoff", "1", "--to", "B", "--note", "resume"}} {
		reply := d.expect(internal, args...)
		if reply["task"] != nil || reply["tip"] != nil || reply["id"] != nil || !strings.Contains(encode(reply["error"]), "injected write failure") {
			t.Errorf("published provisional reply for %v", args)
		}
		cmd := exec.Command(d.bin, args...)
		cmd.Env, cmd.Dir = d.env, d.root
		if out, err := cmd.Output(); err == nil || len(out) != 0 {
			t.Errorf("provisional output for %v: %q", args, out)
		}
	}
	if after := d.ok("status"); after["sequence"] != before["sequence"] || encode(after["tasks"]) != encode(before["tasks"]) || encode(after["sessions"]) != encode(before["sessions"]) {
		t.Error("rollback changed task, event or session")
	}
	if _, err = db.Exec("DROP TRIGGER stop_task"); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "A", "done")
}

func TestTaskListDoesNotProcessExpiry(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "save for review\n")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE workspace SET state=json_set(state,'$.claims.auth.expires',1)"); err != nil {
		t.Fatal(err)
	}
	initial := d.ok("status")
	d.ok("task", "list")
	view := d.ok("status")
	if encode(initial["claims"]) != encode(view["claims"]) || view["sequence"] != initial["sequence"] {
		t.Fatal("listing tasks ended an expired lease and created notices")
	}
	d.ok("--as", "W", "read", "auth")
	if obj(obj(d.ok("status")["drafts"])["auth"])["needs_review"] != true {
		t.Fatal("the next editing operation must still expire the lease")
	}
}
