package atc

import (
	"fmt"
	"strings"
	"testing"
)

func TestHandoffToActiveCollaboratorKeepsNativeClients(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "A", "--collaborator", "B", "--collaborator", "C")
	sessions := map[string]string{}
	for _, worker := range []string{"A", "B", "C"} {
		d.native(worker, "PreToolUse", "Bash", "start", M{"command": "atc --as " + worker + " start 1"}, false)
		sessions[worker] = d.ok("--as", worker, "start", "1")["session"].(string)
	}
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "shared work\n")
	d.ok("--as", "A", "release")
	d.ok("--as", "B", "read", "auth")
	d.ok("--as", "C", "read", "auth")
	d.ok("--as", "A", "handoff", "1", "--to", "B", "--note", "Check the new API")

	// The departing owner cannot make more changes. Both remaining
	// clients still belong to the task, but need a fresh draft review.
	d.native("A", "PreToolUse", "Edit", "late", M{"file_path": "other"}, true)
	d.expect(coordination, "--as", "A", "--session", sessions["A"], "start", "1")
	for _, worker := range []string{"B", "C"} {
		d.native(worker, "PreToolUse", "Bash", "inbox", M{"command": "atc --as " + worker + " inbox"}, false)
		inbox := d.ok("--as", worker, "--session", sessions[worker], "inbox")
		want := "atc --as " + worker + " explain 1"
		if worker == "B" {
			want = "atc --as B start 1"
		}
		if actionCount(inbox, "handoff") != 1 || !strings.Contains(encode(inbox), want) {
			t.Errorf("missing ownership notice for %s: %v", worker, inbox)
		}
		start := d.ok("--as", worker, "--session", sessions[worker], "start", "1")
		if task := obj(start["task"]); task["owner"] != "B" || fmt.Sprint(task["collaborators"]) != "[C]" || task["note"] != "Check the new API" {
			t.Fatal(task)
		}
		d.expect(coordination, "--as", worker, "claim", "--review", "auth")
	}
	d.ok("--as", "B", "read", "auth")
	d.ok("--as", "B", "claim", "--review", "auth")
	d.native("C", "PreToolUse", "Edit", "edit", M{"file_path": "other"}, false)
	d.put("other", "peer contribution\n")
	d.ok("--as", "C", "checkpoint", "-m", "peer contribution")
	d.ok("--as", "B", "checkpoint", "-m", "finish handoff")
	d.ok("--as", "B", "done")
}

func TestReassignmentRejectsInFlightCollaboratorClaim(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "A", "--collaborator", "B")
	session := d.ok("--as", "B", "start", "1")["session"].(string)
	r := d.pausedCommand("claim-before-transaction", func() {
		d.ok("task", "assign", "1", "--to", "C")
	}, "--as", "B", "--session", session, "claim", "auth")
	if r.err != nil || r.code != coordination || len(obj(d.ok("status")["claims"])) != 0 {
		t.Fatalf("claim crossed an ownership change: %v %s", r.err, r.output)
	}
	d.ok("task", "assign", "1", "--to", "C")
	for _, worker := range []string{"A", "B", "C"} {
		if inbox := d.ok("--as", worker, "inbox"); actionCount(inbox, "handoff") != 1 {
			t.Errorf("assignment notices for %s: %v", worker, inbox)
		}
	}
	d.ok("--as", "B", "--session", session, "claim", "auth")
}
