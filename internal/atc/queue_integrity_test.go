package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A backup can contain a newer log directory than its queue database.
// The runner creates the log only after recording dispatch. Losing that
// marker must not cause a second execution of a command with side effects.
func TestInterruptedJobWithRetainedLogIsNeverReissued(t *testing.T) {
	for name, update := range map[string]string{
		"dispatched":     "result=NULL",
		"reopened":       "result=NULL,status='queued'",
		"unstarted":      "result=NULL,status='queued',attempts=0,log=NULL",
		"second-attempt": "result=NULL,status='queued',attempts=0,log=NULL",
	} {
		t.Run(name, func(t *testing.T) {
			d := newLab(t, "")
			count := filepath.Join(d.base, "count")
			d.put("atc.toml", fmt.Sprintf(`[checks.all]
command=["sh","-c",'echo run >> "$1"; echo completed',"check",%q]
`, count))
			d.git("add", "atc.toml")
			d.git("commit", "-qm", "test command")
			d.init()
			db := d.receiptDB()
			point := "runner-ambiguous"
			if name == "second-attempt" {
				point = "runner-dequeued"
			}
			r := d.invoke([]string{"ATC_TEST_CRASH=" + point}, "check", "all")
			if r.err != nil || r.code != 0 {
				t.Fatal(string(r.output))
			}
			waitFile(t, filepath.Join(d.base, "crashed-"+point))
			if name == "second-attempt" {
				d.crash("runner-ambiguous", "run")
			}
			var marker, log string
			var attempt int
			if err := db.QueryRow("SELECT result,log,attempts FROM jobs WHERE id=1").Scan(&marker, &log, &attempt); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE jobs SET " + update + " WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			d.expectEvidenceProblem("doctor")
			d.expectEvidenceProblem("recover", "--preview")
			d.expectEvidenceProblem("run")
			d.expectEvidenceProblem("check", "all")
			if got, err := os.ReadFile(count); err != nil || string(got) != "run\n" {
				t.Fatalf("an interrupted command ran again: %q %v", got, err)
			}
			// Restoring the matching marker permits ordinary recovery of
			// the interrupted execution, including the original log.
			if _, err := db.Exec("UPDATE jobs SET status='running',attempts=?,log=?,result=? WHERE id=1", attempt, log, marker); err != nil {
				t.Fatal(err)
			}
			d.ok("run")
			id := requestID(r.data)
			d.expect(prerequisite, "wait", id)
			if got := d.ok("logs", id)["log"]; got != "completed\n" {
				t.Fatalf("original log lost: %v", got)
			}
			d.ok("doctor")
		})
	}
}

func TestCanceledBeforeDispatchHasNoExecutionLog(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	r := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all")
	if r.err != nil || r.code != 0 {
		t.Fatal(string(r.output))
	}
	waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
	id := requestID(r.data)
	d.ok("cancel", id)
	d.ok("run")
	// An undispatched job reserves the name, but does not own a file.
	if err := os.WriteFile(filepath.Join(d.state, "logs", "1-1.log"), []byte("unrelated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if m := d.expect(prerequisite, "logs", id); m["log"] != nil {
		t.Error("reported output for a command that never started")
	}
	d.expect(canceled, "wait", id)
}

func TestCancelCannotHideMissingFailureReceipt(t *testing.T) {
	d := newLab(t, "")
	flag := filepath.Join(d.base, "fail")
	d.put("atc.toml", fmt.Sprintf(`[checks.all]
command=["test","!","-f",%q]
`, flag))
	d.git("add", "atc.toml")
	d.git("commit", "-qm", "controlled check")
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "saved\n")
	d.ok("check", "all", "--task", "1", "--wait")
	if err := os.WriteFile(flag, nil, 0600); err != nil {
		t.Fatal(err)
	}
	id := requestID(d.expect(assertion, "check", "all", "--task", "1", "--wait"))
	db := d.receiptDB()
	var failure string
	if err := db.QueryRow("SELECT receipt FROM requests WHERE id=?", id).Scan(&failure); err != nil {
		t.Fatal(err)
	}
	// Restoring just the job leaves the request without its terminal
	// receipt. Canceling this row would reveal the earlier passing job.
	if _, err := db.Exec("UPDATE requests SET receipt=NULL WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("status")
	d.expectEvidenceProblem("cancel", id)
	d.expectEvidenceProblem("doctor")
	if status := d.invoke(nil, "status"); status.code == 0 && obj(list(status.data["tasks"])[0])["ready_for_review"] == true {
		t.Fatal("cancel exposed an older passing result")
	}
	if _, err := db.Exec("UPDATE requests SET receipt=? WHERE id=?", failure, id); err != nil {
		t.Fatal(err)
	}
	d.expect(assertion, "wait", id)
	d.expect(coordination, "cancel", id)
	if obj(list(d.ok("status")["tasks"])[0])["ready_for_review"] != false {
		t.Fatal("failed task received verification credit")
	}
}

func TestCancelRequiresOriginalJobInput(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	db := d.receiptDB()
	r := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all")
	if r.err != nil || r.code != 0 {
		t.Fatal(string(r.output))
	}
	waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
	id := requestID(r.data)
	var input string
	if err := db.QueryRow("SELECT input FROM jobs WHERE id=1").Scan(&input); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE jobs SET input=json_set(input,'$.selector','checkpoint')`); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("cancel", id)
	d.expectEvidenceProblem("doctor")
	if _, err := db.Exec("UPDATE jobs SET input=? WHERE id=1", input); err != nil {
		t.Fatal(err)
	}
	d.ok("cancel", id)
	d.ok("run")
	d.expect(canceled, "wait", id)
}

func TestCompletionRechecksDispatchedJob(t *testing.T) {
	for name, change := range map[string]string{
		"lost-request": "DELETE FROM requests",
		"lost-marker":  "UPDATE jobs SET result=NULL",
		"altered-key":  "UPDATE jobs SET key='different'",
		"attempt":      "UPDATE jobs SET attempts=attempts+1",
		"cancel":       "",
	} {
		t.Run(name, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			db := d.receiptDB()
			submitted := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all")
			if submitted.err != nil || submitted.code != 0 {
				t.Fatal(string(submitted.output))
			}
			waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
			id := requestID(submitted.data)
			run := d.pausedCommand("runner-ambiguous", func() {
				if name == "cancel" {
					d.ok("cancel", id)
				} else if _, err := db.Exec(change); err != nil {
					t.Fatal(err)
				}
			}, "run")
			if name == "cancel" {
				if run.err != nil || run.code != 0 {
					t.Fatal("last requester could not withdraw", run.err, run.code)
				}
				d.expect(canceled, "wait", id)
				d.ok("doctor")
				return
			}
			if run.err != nil || run.code != prerequisite || run.data["executions"] != float64(0) {
				t.Fatalf("accepted a changed job: %d %v", run.code, run.err)
			}
			if n := actionCount(d.ok("events"), "receipt"); n != 0 {
				t.Errorf("sent %d receipt notices for an inconsistent job", n)
			}
			d.expectEvidenceProblem("run")
		})
	}
}
