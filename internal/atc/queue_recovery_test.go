package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func (d *lab) interruptedQueueJob() string {
	d.t.Helper()
	submitted := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all")
	if submitted.err != nil || submitted.code != 0 {
		d.t.Fatal(string(submitted.output))
	}
	waitFile(d.t, filepath.Join(d.base, "crashed-runner-dequeued"))
	return requestID(submitted.data)
}

func TestRecoveryRejectsExhaustedQueuedAttempt(t *testing.T) {
	d := newLab(t, "")
	marker := filepath.Join(d.base, "invoked")
	d.put("atc.toml", fmt.Sprintf("[checks.all]\ncommand=[\"touch\",%q]\n", marker))
	d.git("add", "atc.toml")
	d.git("commit", "-qm", "check marker")
	d.init()
	db := d.receiptDB()
	id := d.interruptedQueueJob()
	d.crash("runner-dequeued", "run")
	// The first recovery may reopen the job. A stale queue status
	// restored over the second attempt must not grant a third one.
	if _, err := db.Exec("UPDATE jobs SET status='queued' WHERE id=1 AND attempts=2"); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("doctor")
	d.expectEvidenceProblem("recover", "--preview")
	d.expectEvidenceProblem("receipt", id)
	d.expectEvidenceProblem("run")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("command exceeded the recovery attempt limit")
	}
	d.expectEvidenceProblem("check", "all")
	if _, err := db.Exec("UPDATE jobs SET status='running' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	d.ok("run")
	d.expect(prerequisite, "wait", id)
	d.ok("doctor")
}

func TestRecoveryRejectsAmbiguousDispatch(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	db := d.receiptDB()
	id := d.interruptedQueueJob()
	if _, err := db.Exec(`UPDATE jobs SET result='{"phase":"unknown"}'`); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("doctor")
	d.expectEvidenceProblem("recover", "--preview")
	d.expectEvidenceProblem("receipt", id)
	d.expectEvidenceProblem("logs", id)
	d.expectEvidenceProblem("check", "all")
	d.expectEvidenceProblem("cancel", id)
	var n int
	if err := db.QueryRow("SELECT count(*) FROM requests").Scan(&n); err != nil || n != 1 {
		t.Fatalf("joined ambiguous execution: %d %v", n, err)
	}
	if _, err := db.Exec("UPDATE jobs SET result=NULL"); err != nil {
		t.Fatal(err)
	}
	d.ok("run")
	d.ok("wait", id)
	d.ok("doctor")
}

func TestRecoveryRechecksDispatchBeforeReopening(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	db := d.receiptDB()
	id := d.interruptedQueueJob()
	out := d.pausedCommand("runner-recovery-selected", func() {
		if _, err := db.Exec("UPDATE jobs SET result=?", dispatchMarker); err != nil {
			t.Fatal(err)
		}
	}, "run")
	if out.err != nil || out.code != prerequisite || actionCount(d.ok("events"), "runner-recovery") != 0 {
		t.Fatal("reopened an attempt after its dispatch marker appeared")
	}
	// Preserve the running state so the next recovery can retire the
	// interrupted attempt without reissuing its command.
	if d.ok("run")["executions"] != float64(0) {
		t.Fatal("repeated ambiguous execution")
	}
	done := d.expect(prerequisite, "wait", id)
	if rec := receiptOf(done); rec["attempt"] != float64(1) || obj(rec["result"])["outcome"] != "setup" {
		t.Fatal("did not retire the original attempt")
	}
	d.ok("doctor")
}

func TestRestoredActiveStatusCannotHideLatestFailure(t *testing.T) {
	d := newLab(t, "")
	fail := filepath.Join(d.base, "fail")
	d.put("atc.toml", fmt.Sprintf("[checks.all]\ncommand=[\"test\",\"!\",\"-f\",%q]\n", fail))
	d.git("add", "atc.toml")
	d.git("commit", "-qm", "controlled failure")
	d.init()
	d.start("Owner", 1)
	d.commit("Owner", "auth", "saved\n")
	d.ok("check", "all", "--task", "1", "--wait")
	if err := os.WriteFile(fail, nil, 0600); err != nil {
		t.Fatal(err)
	}
	d.expect(assertion, "check", "all", "--task", "1", "--wait")
	db := d.receiptDB()
	// A stale running flag hides the more recent failure from the
	// finished-jobs index even though it has a terminal receipt.
	if _, err := db.Exec("UPDATE jobs SET status='running' WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("status")
	d.expectEvidenceProblem("review", "--task", "1")
	d.expectEvidenceProblem("run")
	if _, err := db.Exec("UPDATE jobs SET status='finished' WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if obj(list(d.ok("status")["tasks"])[0])["ready_for_review"] != false {
		t.Fatal("restored failure did not block review")
	}
	d.ok("doctor")
}

func TestRestoredActiveStatusCannotHideExportFailure(t *testing.T) {
	fail := filepath.Join(t.TempDir(), "fail")
	d := newDeliveryLab(t, fmt.Sprintf("[checks.all]\ncommand=[\"test\",\"!\",\"-f\",%q]\n", fail))
	id := d.apply(d.exportArgs()...)["export"].(string)
	preview := append(d.publishArgs(id), "--preview")
	d.ok("check", "all", "--export", id, "--wait")
	d.ok(preview...)
	if err := os.WriteFile(fail, nil, 0600); err != nil {
		t.Fatal(err)
	}
	d.expect(assertion, "check", "all", "--export", id, "--wait")
	d.expect(prerequisite, preview...)
	db := d.receiptDB()
	if _, err := db.Exec("UPDATE jobs SET status='queued' WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem(preview...)
	if _, err := db.Exec("UPDATE jobs SET status='finished' WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	d.expect(prerequisite, preview...)
	if d.upstreamRefs() != "" {
		t.Fatal("publication preview changed the remote")
	}
	d.assertCleanDelivery()
}
