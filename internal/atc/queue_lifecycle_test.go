package atc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRejectedCancelNeverClaimsSuccess(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	deny := func(w, id string, code int) {
		t.Helper()
		if r := d.expect(code, "--as", w, "cancel", id); r["canceled"] != nil {
			t.Errorf("rejected cancel still reports success %v", r)
		}
		cmd := exec.Command(d.bin, "--as", w, "cancel", id)
		cmd.Dir, cmd.Env = d.root, d.env
		if out, err := cmd.Output(); err == nil || len(out) != 0 {
			t.Errorf("unexpected output for refused request %s: %q %v", id, out, err)
		}
	}
	deny("lead", "1", usage)
	id := requestID(d.ok("--as", "W", "check", "pause", "--workspace"))
	d.paused()
	defer func() { d.unblock(); d.ok("run") }()
	deny("other", id, coordination)
	d.expect(prerequisite, "receipt", id)
	if m := d.ok("--as", "W", "cancel", id); fmt.Sprint(m["canceled"]) != id {
		t.Fatal(m)
	}
	deny("W", id, coordination)
	d.expect(canceled, "wait", id)
}

func TestUnmatchedQueueRecordsDoNotRun(t *testing.T) {
	for _, which := range []string{"missing-recipient", "altered-input", "missing-queued-recipient", "wrong-share", "already-dispatched"} {
		t.Run(which, func(t *testing.T) {
			d := newLab(t, "")
			flag := filepath.Join(d.base, "invoked")
			d.put("atc.toml", fmt.Sprintf("[checks.all]\ncommand=[\"touch\",%q]\n", flag))
			d.git("add", "atc.toml")
			d.git("commit", "-qm", "check marker")
			d.init()
			db := d.receiptDB()
			r := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all", "--workspace")
			if r.err != nil || r.code != 0 {
				t.Fatal(string(r.output))
			}
			waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
			change := map[string]string{
				"missing-recipient":        `DELETE FROM requests`,
				"missing-queued-recipient": `DELETE FROM requests;UPDATE jobs SET status='queued'`,
				"altered-input":            `UPDATE jobs SET input=json_set(input,'$.selector','checkpoint')`,
				"wrong-share":              `UPDATE jobs SET status='queued',input=json_set(input,'$.selector','checkpoint')`,
				"already-dispatched":       `UPDATE jobs SET status='queued',result='{"phase":"executing"}'`,
			}[which]
			if _, err := db.Exec(change); err != nil {
				t.Fatal(err)
			}
			d.expectEvidenceProblem("doctor")
			d.expectEvidenceProblem("recover", "--preview")
			if which == "wrong-share" || which == "altered-input" || which == "already-dispatched" {
				d.expectEvidenceProblem("receipt", requestID(r.data))
			}
			if which == "wrong-share" {
				d.expectEvidenceProblem("check", "all", "--workspace")
			}
			d.expectEvidenceProblem("run")
			if _, err := os.Stat(flag); !os.IsNotExist(err) {
				t.Error("ran a job without its submitted input and request")
			}
			var n int
			if err := db.QueryRow("SELECT count(*) FROM requests WHERE id>1").Scan(&n); err != nil || n != 0 {
				t.Errorf("joined an inconsistent job: %d %v", n, err)
			}
		})
	}
}

func TestDispatchRechecksTheSelectedRequest(t *testing.T) {
	for _, change := range []string{"recipient", "input", "cancel"} {
		t.Run(change, func(t *testing.T) {
			d := newLab(t, "")
			flag := filepath.Join(d.base, "invoked")
			d.put("atc.toml", fmt.Sprintf("[checks.all]\ncommand=[\"touch\",%q]\n", flag))
			d.git("add", "atc.toml")
			d.git("commit", "-qm", "check marker")
			d.init()
			db := d.receiptDB()
			r := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all", "--workspace")
			if r.err != nil || r.code != 0 {
				t.Fatal(string(r.output))
			}
			waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
			out := d.pausedCommand("runner-dequeued", func() {
				if change == "cancel" {
					d.ok("cancel", requestID(r.data))
					return
				}
				q := "DELETE FROM requests"
				if change == "input" {
					q = `UPDATE jobs SET input=json_set(input,'$.selector','checkpoint')`
				}
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}, "run")
			want := prerequisite
			if change == "cancel" {
				want = 0
				d.expect(canceled, "wait", requestID(r.data))
				info := d.expect(prerequisite, "logs", requestID(r.data))
				if msg := encode(info["error"]); !strings.Contains(msg, "canceled") || strings.Contains(msg, "lstat") {
					t.Errorf("canceled before any log was created: %s", msg)
				}
			}
			if out.err != nil || out.code != want || out.data["executions"] != float64(0) {
				t.Errorf("dispatch %s: %d %v", change, out.code, out.data)
			}
			if _, err := os.Stat(flag); !os.IsNotExist(err) {
				t.Error("command started without an unchanged request")
			}
		})
	}
}

func TestCancelWhileRunnerIsRecovering(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	r := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all", "--workspace")
	if r.err != nil || r.code != 0 {
		t.Fatal(string(r.output))
	}
	id := requestID(r.data)
	waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
	resumed := d.pausedCommand("runner-recovery-selected", func() { d.ok("cancel", id) }, "run")
	if resumed.err != nil || resumed.code != 0 || resumed.data["executions"] != float64(0) {
		t.Fatal(resumed)
	}
	d.expect(canceled, "wait", id)
	job := obj(list(d.ok("jobs")["jobs"])[0])
	if job["status"] != "canceled" || job["attempts"] != float64(1) || job["finished"] == float64(0) {
		t.Errorf("left a cancellation pending %v", job)
	}
	if got := actionCount(d.ok("events"), "runner-recovery"); got != 0 {
		t.Errorf("announced %d spurious retries", got)
	}
	if n := d.ok("status")["active_jobs"]; n != float64(0) {
		t.Error("phantom active job", n)
	}
}

func TestRecoveredJobRequiresSubmittingEnvironment(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	resp := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued", "COLOR=blue"}, "check", "color", "--workspace")
	if resp.err != nil || resp.code != 0 {
		t.Fatal(string(resp.output))
	}
	id := requestID(resp.data)
	waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
	// A different terminal can recover unfinished dispatch, but cannot
	// supply the color profile's pinned environment.
	wrong := d.invoke([]string{"COLOR=red"}, "run")
	if wrong.err != nil || wrong.code != prerequisite || !strings.Contains(string(wrong.output), "submitting environment") {
		t.Errorf("wrong recovery status: %s", wrong.output)
	}
	retained := func() {
		t.Helper()
		r := d.invoke(nil, "receipt", id)
		if r.err != nil || r.code != prerequisite || obj(r.data["request"])["status"] != "queued" {
			t.Fatalf("original job lost: %s", r.output)
		}
	}
	retained()
	preview := d.ok("recover", "--preview")
	review := obj(preview["review"])
	if review["resume_jobs"] != float64(0) || !strings.Contains(encode(review["guidance"]), "submitting environment") {
		t.Fatalf("review promises to run the job here: %v", review)
	}
	applied := d.ok("recover", "--apply", preview["plan"].(string))
	if applied["resumed_jobs"] != float64(0) || encode(applied["requires_environment"]) != "[1]" {
		t.Fatalf("wrong number of recovered jobs: %v", applied)
	}
	d.ok("check", "lint", "--wait")
	other := d.invoke([]string{"COLOR=red"}, "wait", id)
	if other.err != nil || other.code != prerequisite || !strings.Contains(string(other.output), "submitting environment") {
		t.Errorf("wrong waiter status: %s", other.output)
	}
	retained()
	right := d.invoke([]string{"COLOR=blue"}, "run")
	if right.err != nil || right.code != 0 || right.data["executions"] != float64(1) {
		t.Fatal(string(right.output))
	}
	finished := d.invoke([]string{"COLOR=blue"}, "wait", id)
	if finished.err != nil || finished.code != 0 || receiptOf(finished.data)["attempt"] != float64(2) {
		t.Fatal(string(finished.output))
	}
}

func TestCanceledFinalRetainsItsOutcome(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "first\n")
	blocker := requestID(d.ok("check", "pause", "--workspace"))
	d.paused()
	defer d.unblock()
	var canceledID string
	response := d.pausedCommand("wait-pending", func() {
		for _, raw := range list(d.ok("jobs")["jobs"]) {
			job := obj(raw)
			if job["final"] == true && job["status"] == "queued" {
				canceledID = fmt.Sprint(list(job["requests"])[0])
			}
		}
		if canceledID == "" {
			t.Fatal("final never queued")
		}
		d.ok("cancel", canceledID)
		d.ok("--as", "A", "claim", "auth")
	}, "check", "all", "--workspace", "--final")
	if response.err != nil || response.code != canceled {
		t.Errorf("cancellation masked by drift: %s", response.output)
	}
	saved := d.ok("receipt", canceledID)
	if saved["applicable"] != false || obj(obj(saved["receipt"])["result"])["outcome"] != "canceled" {
		t.Fatal(saved)
	}
	for _, raw := range list(d.ok("jobs")["jobs"]) {
		job := obj(raw)
		if job["final"] == true && (job["status"] != "canceled" || job["finished"] != obj(saved["receipt"])["finished"] || job["attempts"] != float64(0)) {
			t.Errorf("lost finish time on queued cancellation: %v", job)
		}
	}
	d.unblock()
	d.ok("wait", blocker)
	d.expect(canceled, "wait", canceledID)
}

func TestAdmittedJobOutlivesManualRunnerSession(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("Operator", 1)
	token := d.ok("--as", "Operator", "start", "1")["session"].(string)
	d.commit("Operator", "auth", "first\n")
	submitted := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "pause", "--task", "1")
	if submitted.err != nil || submitted.code != 0 {
		t.Fatal(string(submitted.output))
	}
	waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
	run := []string{"--as", "Operator", "--session", token, "run"}
	result := make(chan response, 1)
	go func() { result <- d.invoke(nil, run...) }()
	d.paused()
	defer d.unblock()
	d.ok("--as", "Operator", "stop")
	d.unblock()
	r := <-result
	if r.err != nil || r.code != 0 || r.data["executions"] != float64(1) {
		t.Errorf("lost result on worker stop: %s", r.output)
	}
	d.expect(coordination, run...)
	d.ok("run")
	id := requestID(submitted.data)
	done := d.ok("wait", id)
	if receiptOf(done)["attempt"] != float64(2) || d.ok("logs", id)["log"] != "first\n" {
		t.Fatal(done)
	}
}
