package atc

import (
	"strings"
	"testing"
)

func TestReviewUsesRecordedParent(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Base", 1)
	d.start("Child", 2)
	d.commit("Base", "auth", "only the parent\n")
	d.commit("Child", "other", "only the child\n")
	d.apply("depends", "2", "1")
	patch := d.ok("diff", "--task", "2")["diff"].(string)
	if !strings.Contains(patch, "only the child") || strings.Contains(patch, "only the parent") {
		t.Fatal(patch)
	}
	db := d.receiptDB()
	// A partially restored task map can name the right tip but drop
	// the code parent. The generation's tip map cannot detect this.
	if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,
		'$.tasks."2".parent',0,'$.tasks."2".parent_tip',json_extract(state,'$.project.base'))`); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"diff", "review"} {
		r := d.invoke(nil, cmd, "--task", "2")
		if r.err != nil || r.code != prerequisite || strings.Contains(string(r.output), "only the parent") {
			t.Errorf("%s exposed parent edits as the child's contribution, exit %d", cmd, r.code)
		}
	}
	parent := obj(list(d.ok("review", "--task", "1")["tasks"])[0])
	if !strings.Contains(parent["diff"].(string), "only the parent") {
		t.Error("unrelated review lost its contribution")
	}
}

func TestReviewRequiresCurrentCheckpointRecord(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.commit("A", "auth", "one\n")
	d.commit("B", "other", "two\n")
	d.ok("check", "all", "--each", "--wait")
	d.ok("check", "all", "--workspace", "--wait")
	db := d.receiptDB()
	if _, err := db.Exec("CREATE TABLE saved AS SELECT * FROM checkpoints WHERE task=1; DELETE FROM checkpoints WHERE task=1"); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"status", "next"} {
		tasks := list(d.ok(cmd)["tasks"])
		for _, raw := range tasks {
			view := obj(raw)
			want := view["id"] == float64(2)
			evidence := obj(list(view["evidence"])[0])
			if view["ready_for_review"] != want || evidence["current"] != want || evidence["passed"] != want {
				t.Errorf("%s: task %v ready=%v current=%v", cmd, view["id"], view["ready_for_review"], evidence["current"])
			}
		}
	}
	for _, request := range []string{"1", "2", "3"} {
		m := d.ok("receipt", request)
		if m["applicable"] != (request == "2") {
			t.Errorf("request %s applicable=%v", request, m["applicable"])
		}
	}
	d.expectEvidenceProblem("check", "all", "--workspace", "--wait")
	if _, err := db.Exec("INSERT INTO checkpoints SELECT * FROM saved"); err != nil {
		t.Fatal(err)
	}
	if got := d.ok("receipt", "1"); got["applicable"] != true {
		t.Fatal("restored record did not recover the original evidence")
	}
	d.ok("review", "--task", "1")
	d.ok("doctor")
}

func TestPassedCheckpointWithReleasedDraft(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "dashboard", "# saved\nexit 0\n")
	d.ok("--as", "W", "claim", "dashboard")
	d.put("dashboard", "exit 1\n")
	d.ok("--as", "W", "release")
	id := requestID(d.ok("check", "all", "--task", "1", "--wait"))
	task := obj(list(d.ok("explain", "1")["tasks"])[0])
	e := obj(list(task["evidence"])[0])
	if task["ready_for_review"] != false || e["newer_draft"] != true || e["passed"] != true {
		t.Fatalf("wrong checkpoint or readiness: %v", task)
	}
	before := d.ok("receipt", id)
	if before["applicable"] != true {
		t.Fatal("released draft invalidated the saved checkpoint")
	}
	for _, args := range [][]string{{"wait", id}, {"receipt", id}, {"status", "--mine"}, {"review", "--task", "1"}} {
		out := d.queueText(0, append([]string{"--as", "W"}, args...)...)
		if !strings.Contains(out, "PASSED") || !strings.Contains(out, "newer draft") || !strings.Contains(out, "review") {
			t.Errorf("%v did not explain the outstanding draft:\n%s", args, out)
		}
	}
	d.ok("--as", "W", "claim", "dashboard")
	if out := d.queueText(0, "--as", "W", "wait", id); !strings.Contains(out, "active claims") || !strings.Contains(out, "atc --as W explain 1") {
		t.Errorf("reclaimed draft: %s", out)
	}
	d.put("dashboard", "# saved\nexit 0\n")
	d.ok("--as", "W", "release")
	if obj(list(d.ok("status")["tasks"])[0])["ready_for_review"] != true {
		t.Fatal("restored draft still blocked review")
	}
	if strings.Contains(d.queueText(0, "wait", id), "newer draft") ||
		encode(before["receipt"]) != encode(d.ok("receipt", id)["receipt"]) {
		t.Fatal("review advice was stored in the immutable receipt")
	}
}
