package atc

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcileRequiresCommittedHead(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "reviewed\n")
	d.put("human", "human save\n")
	before := d.get(".git/index")
	// Switch the branch reference without removing or changing any files.
	d.git("symbolic-ref", "HEAD", "refs/heads/unborn")
	for _, args := range [][]string{{"--as", "A", "claim", "other"}, {"reconcile", "--preview"}} {
		r := d.invoke(nil, args...)
		if r.code != coordination || r.err != nil || !strings.Contains(string(r.output), "HEAD") || !strings.Contains(string(r.output), "atc doctor") {
			t.Error(args, r.code, string(r.output))
		}
	}
	d.expect(prerequisite, "doctor")
	view := d.ok("status")
	if !strings.Contains(encode(view["drift"]), "atc doctor") {
		t.Error("missing usable guidance", view["drift"])
	}
	if d.get("auth") != "reviewed\n" || d.get("human") != "human save\n" || d.get(".git/index") != before || view["generation"] != float64(1) || view["pending"] != "" {
		t.Fatal("changed checkout or history")
	}
	d.git("symbolic-ref", "HEAD", "refs/heads/main")
	d.ok("doctor")
}

func TestSameCommitBranchSwitchRequiresReinspection(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	cp := d.commit("A", "auth", "reviewed\n")
	one := d.ok("check", "all", "--task", "1", "--wait")
	final := d.ok("check", "all", "--workspace", "--final")
	base := d.git("rev-parse", "HEAD")
	d.git("switch", "-q", "-c", "parallel")
	if d.git("rev-parse", "HEAD") != base {
		t.Fatal("fixture moved the committed tree")
	}
	got := d.ok("status")
	if !strings.Contains(got["drift"].(string), "HEAD") || got["head_ref"] != "refs/heads/parallel" || obj(got["project"])["head_ref"] != "refs/heads/main" {
		t.Errorf("missed same-commit branch change: head=%v recorded=%v drift=%v", got["head_ref"], obj(got["project"])["head_ref"], got["drift"])
	}
	d.expect(stale, "wait", requestID(final))
	d.expect(coordination, "--as", "A", "claim", "other")
	d.expect(prerequisite, "doctor")
	preview := d.ok("reconcile", "--preview")
	d.git("switch", "-q", "--detach", base)
	d.expect(coordination, "reconcile", "--apply", preview["plan"].(string))
	d.apply("reconcile")
	after := d.ok("status")
	if after["head_ref"] != "HEAD" || obj(after["project"])["head_ref"] != "HEAD" || obj(after["membership"])["1"] != cp["commit"] || after["drift"] != "" {
		t.Fatal("did not preserve task across detached HEAD", after)
	}
	if d.ok("receipt", requestID(one))["applicable"] != true || d.ok("receipt", requestID(final))["applicable"] != false {
		t.Fatal("lost task evidence or revived old final")
	}
	d.ok("--as", "A", "claim", "other")
	d.ok("--as", "A", "release")
}

func TestOlderProjectCanRecordBranchWithoutReimport(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE workspace SET state=json_remove(state,'$.project.head_ref')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	before := d.ok("status")
	if before["drift"] != "" || obj(before["project"])["head_ref"] != nil {
		t.Fatal(before)
	}
	d.apply("reconcile")
	if after := d.ok("status"); obj(after["project"])["head_ref"] != "refs/heads/main" || after["integration"] != before["integration"] {
		t.Fatal("did not record branch", after)
	}
	d.git("switch", "-q", "-c", "topic")
	d.expect(prerequisite, "doctor")
}
