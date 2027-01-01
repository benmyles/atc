package atc

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDraftNeedsReadAfterEachTransfer(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "W1", "--collaborator", "W2")
	for _, worker := range []string{"W1", "W2"} {
		d.ok("--as", worker, "start", "1")
	}
	d.ok("--as", "W1", "claim", "auth")
	d.put("auth", "same bytes at every release\n")
	d.ok("--as", "W2", "read", "auth")
	d.ok("--as", "W1", "release")
	// Reading during another worker's edit cannot approve a later release.
	// After the next release, even the first author's old observation fails.
	for _, worker := range []string{"W2", "W1", "W2"} {
		msg := d.expect(coordination, "--as", worker, "claim", "--review", "auth", "other")
		if !strings.Contains(encode(msg), "needs review") {
			t.Fatal(msg)
		}
		if len(obj(d.ok("status")["claims"])) != 0 {
			t.Fatal("partial group on a missing review")
		}
		d.ok("--as", worker, "read", "auth")
		d.ok("--as", worker, "claim", "--review", "auth")
		d.ok("--as", worker, "release")
	}
	d.assertGen(0)
}

func TestReviewedDraftCanReturnToOriginalBytes(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "prior contents\n")
	d.ok("--as", "W", "read", "auth")
	d.put("auth", "revision at release\n")
	d.ok("--as", "W", "release", "auth")
	d.put("auth", "prior contents\n")
	d.expect(coordination, "--as", "W", "claim", "--review", "auth")
	d.ok("--as", "W", "read", "auth")
	d.expect(coordination, "--as", "W", "claim", "auth")
	d.ok("--as", "W", "claim", "--review", "auth")
	d.apply("--as", "W", "checkpoint", "auth", "-m", "reviewed version")
	d.assertGen(1)
	if d.get("auth") != "prior contents\n" {
		t.Fatal("lost same-path content")
	}
}

func TestOldTaskReadCannotApproveHandoff(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	d.start("W2", 2)
	d.ok("--as", "W1", "claim", "auth")
	d.put("auth", "handoff\n")
	d.ok("--as", "W1", "release")
	d.ok("--as", "W2", "read", "auth")
	d.ok("--as", "W1", "handoff", "1", "--to", "W2", "--note", "read after accepting")
	d.ok("--as", "W2", "start", "1")
	d.expect(coordination, "--as", "W2", "claim", "--review", "auth")
	d.ok("--as", "W2", "read", "auth")
	d.ok("--as", "W2", "start", "2")
	d.ok("--as", "W2", "start", "1")
	d.expect(coordination, "--as", "W2", "claim", "--review", "auth")
	d.ok("--as", "W2", "read", "auth")
	d.ok("--as", "W2", "claim", "--review", "auth")
	d.ok("--as", "W2", "checkpoint", "-m", "reviewed after task switch")
}

func TestVoluntaryDraftAfterTaskSwitchNeedsReview(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "partial\n")
	d.ok("--as", "W", "release")
	// An uninterrupted owner can still resume a voluntary release directly.
	d.ok("--as", "W", "claim", "auth")
	d.ok("--as", "W", "release")
	d.ok("--as", "W", "read", "auth")
	d.start("W", 2)
	resumed := d.ok("--as", "W", "start", "1")
	if obj(list(resumed["drafts"])[0])["needs_review"] != true {
		t.Error("the returned worker was told to resume without fresh review")
	}
	d.expect(coordination, "--as", "W", "claim", "auth", "--review")
	d.ok("--as", "W", "read", "auth")
	d.expect(coordination, "--as", "W", "claim", "auth")
	d.ok("--as", "W", "claim", "auth", "--review")
	d.ok("--as", "W", "checkpoint", "-m", "resume")
	if d.get("auth") != "partial\n" {
		t.Fatal("lost the voluntary draft")
	}
}

func TestReclaimedDraftSurvivesExpiry(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	d.start("W2", 2)
	d.ok("--as", "W1", "claim", "new")
	d.put("new", "held by one\n")
	d.ok("--as", "W1", "release")
	d.ok("--as", "W1", "claim", "new")
	d.ok("--as", "W2", "claim", "other")
	if err := os.Rename(filepath.Join(d.root, "new"), filepath.Join(d.root, "other")); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE workspace SET state=json_set(state, '$.claims.new.expires', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	d.ok("--as", "W2", "renew", "other")
	d.expect(coordination, "--as", "W2", "checkpoint", "other", "--preview")
	if _, ok := obj(d.ok("status")["claims"])["new"]; ok {
		t.Fatal("test never processed expiry")
	}
	d.assertGen(0)
	d.put("other", "initial\n")
	d.ok("--as", "W2", "release")
	d.apply("reconcile")
	d.commit("W2", "other", "held by one\n")
	d.assertGen(2)
}
