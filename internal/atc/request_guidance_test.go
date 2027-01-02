package atc

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func (d *lab) queueText(want int, args ...string) string {
	d.t.Helper()
	cmd := exec.Command(d.bin, args...)
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
		d.t.Fatalf("atc %q: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestEmptyLogExplainsResultWithoutChangingBytes(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	id := requestID(d.ok("check", "lint", "--workspace", "--wait"))
	if log := d.ok("logs", id); log["log"] != "" || log["bytes"] != float64(0) || log["next_offset"] != nil {
		t.Error(log)
	}
	var notice bytes.Buffer
	cmd := exec.Command(d.bin, "--as", "Reader", "logs", id)
	cmd.Dir, cmd.Env, cmd.Stderr = d.root, d.env, &notice
	raw, err := cmd.Output()
	if err != nil || len(raw) != 0 || !strings.Contains(notice.String(), "empty log") || !strings.Contains(notice.String(), "atc --as Reader receipt "+id) {
		t.Errorf("empty log: output %q notice %q error %v", raw, notice.String(), err)
	}
	if out := d.queueText(0, "--as", "Reader", "receipt", id); !strings.Contains(out, "PASSED") {
		t.Error(out)
	}
}

// A shared job skews the numbering. Job 2 fails but "logs 2" returns
// another job's successful output. Exercise the commands shown to a worker.
func TestRequestGuidanceAcrossSharedJobs(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("Owner", 1)
	d.commit("Owner", "auth", "first\n")
	d.commit("Owner", "dashboard", "echo task-failed; exit 1\n")
	text := func(want int, args ...string) string {
		t.Helper()
		return d.queueText(want, append([]string{"--as", "Owner"}, args...)...)
	}
	if out := text(0, "check", "pause", "--workspace"); !strings.Contains(out, "Request 1  job 1  pause  workspace") || !strings.Contains(out, "atc --as Owner wait 1") {
		t.Fatal(out)
	}
	d.paused()
	defer d.unblock()
	if out := text(0, "logs", "1"); !strings.Contains(out, "no output yet") || !strings.Contains(out, "atc --as Owner wait 1") {
		t.Error(out)
	}
	d.ok("--as", "Reader", "check", "pause", "--workspace")
	d.ok("--as", "Peer", "check", "pause", "--workspace")
	if out := text(0, "cancel", "1"); !strings.Contains(out, "job 1") || !strings.Contains(out, "continues") {
		t.Fatal(out)
	}
	if out := text(0, "check", "all", "--task", "1"); !strings.Contains(out, "Request 4  job 2  all  task 1") || !strings.Contains(out, "atc --as Owner wait 4") {
		t.Fatal(out)
	}
	for _, cmd := range []string{"receipt", "logs"} {
		if out := text(prerequisite, cmd, "4"); !strings.Contains(out, "atc --as Owner wait 4") {
			t.Error(out)
		}
	}
	if out := text(0, "jobs", "--limit", "1"); !strings.Contains(out, "canceled [1]") || !strings.Contains(out, "atc --as Owner wait 2") || !strings.Contains(out, "jobs --after 0") {
		t.Fatal(out)
	}
	d.unblock()
	d.ok("wait", "2")
	d.expect(assertion, "wait", "4")
	if got := text(0, "logs", "2"); got != "first\n" {
		t.Fatal(got)
	}
	view := d.ok("--as", "Owner", "next", "--mine")
	task := obj(list(view["tasks"])[0])
	evidence := obj(list(task["evidence"])[0])
	if evidence["request"] != float64(4) || evidence["job"] != float64(2) || task["next"] != "atc --as Owner logs 4" {
		t.Fatal(task)
	}
	if out := text(0, "explain", "1"); !strings.Contains(out, "atc --as Owner logs 4") || !strings.Contains(out, "atc --as Owner receipt 2") {
		t.Error(out)
	}
	if got := d.queueText(0, strings.Fields(task["next"].(string))[1:]...); got != "task-failed\n" {
		t.Fatal(got)
	}
	if out := text(0, "jobs", "--after", "0", "--limit", "1"); !strings.Contains(out, "atc --as Owner receipt 2") || !strings.Contains(out, "jobs --after 1 --limit 1") {
		t.Error(out)
	}
	shared := obj(list(d.ok("--as", "Peer", "jobs", "--after", "0")["jobs"])[0])
	if shared["receipt_request"] != float64(3) || shared["wait_request"] != nil || encode(shared["canceled_requests"]) != "[1]" {
		t.Error(shared)
	}
	for _, cmd := range []string{"logs", "wait", "cancel", "receipt"} {
		if out := text(usage, cmd, "99"); !strings.Contains(out, "unknown request 99") || !strings.Contains(out, "atc --as Owner jobs") {
			t.Error(out)
		}
	}
}

func TestRequestGuidanceDistinguishesFinalAndHistoricalResults(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "changed\n")
	d.ok("check", "all", "--workspace", "--wait")
	if out := d.queueText(0, "check", "all", "--workspace", "--final"); !strings.Contains(out, "workspace final") {
		t.Fatal(out)
	}
	if inbox := d.ok("inbox"); !strings.Contains(encode(inbox), "request 2 all passed (final)") {
		t.Fatal(inbox)
	}
	for _, args := range [][]string{{"status"}, {"board", "--once"}, {"review"}, {"next"}, {"explain", "1"}} {
		out := d.queueText(0, args...)
		if strings.Count(out, "WORKSPACE") != 2 || strings.Count(out, "FINAL PASSED") != 1 || !strings.Contains(out, "atc --as lead receipt 2") {
			t.Errorf("%s: %s", args[0], out)
		}
	}
	d.ok("--as", "W", "claim", "auth")
	d.ok("--as", "W", "release", "auth")
	if out := d.queueText(0, "status"); !strings.Contains(out, "FINAL STALE") || strings.Contains(out, "FINAL PASSED") {
		t.Error(out)
	}
	if out := d.queueText(stale, "wait", "2"); !strings.Contains(out, "STALE") {
		t.Error(out)
	}
	if out := d.queueText(0, "receipt", "2"); !strings.Contains(out, "STALE") || !strings.Contains(out, "applicable now false") {
		t.Error(out)
	}
	if d.ok("receipt", "1")["applicable"] != true || d.ok("receipt", "2")["applicable"] != false {
		t.Error("ordinary and final evidence have separate freshness rules")
	}
	d.commit("W", "auth", "newer\n")
	if out := d.queueText(0, "check", "all", "--checkpoint", "1.1", "--wait"); !strings.Contains(out, "checkpoint 1.1") || !strings.Contains(out, "historical") {
		t.Fatal(out)
	}
	job := obj(list(d.ok("jobs", "--limit", "1")["jobs"])[0])
	if job["checkpoint"] != "1.1" || job["receipt_request"] != float64(3) {
		t.Error(job)
	}
}

func TestRequestGuidanceForInvalidInputs(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "validate", "--owner", "Worker", "--check", "mutate")
	d.ok("--as", "Worker", "start", "1")
	d.commit("Worker", "auth", "stable\n")
	if out := d.queueText(invalid, "check", "mutate", "--task", "1", "--wait"); !strings.Contains(out, "INVALID (command passed)") || strings.Contains(out, "PASSED") {
		t.Fatal(out)
	}
	v := obj(list(d.ok("next")["tasks"])[0])
	if v["ready_for_review"] != false || v["next"] != "atc --as lead receipt 1" {
		t.Fatal(v)
	}
	if out := d.queueText(0, "receipt", "1"); !strings.Contains(out, "inputs valid false") || !strings.Contains(out, "verification input changed") || !strings.Contains(out, "receipt 1 --json") {
		t.Fatal(out)
	}
	result := obj(obj(d.ok("receipt", "1")["receipt"])["result"])
	if result["valid"] != false || result["outcome"] != "passed" {
		t.Fatal(result)
	}
	if out := d.queueText(stale, "check", "mutate", "--workspace", "--final"); !strings.Contains(out, "STALE (invalid inputs, command passed)") {
		t.Fatal(out)
	}
}

func TestRequestSelectionErrorsExplainRecovery(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	out := d.queueText(prerequisite, "--as", "W", "check", "all", "--task", "1")
	if !strings.Contains(out, "task 1 has no checkpoint") || !strings.Contains(out, "atc --as W status") {
		t.Fatal(out)
	}
	d.commit("W", "auth", "ready\n")
	out = d.queueText(usage, "check", "all", "--task", "1", "--workspace")
	if !strings.Contains(out, "--task") || !strings.Contains(out, "--workspace") {
		t.Fatal(out)
	}
	if got := requestID(d.ok("check", "all", "--task", "1", "--wait")); got != "1" {
		t.Error("invalid selection admitted a check")
	}
}

func TestRequestGuidanceNamesExportAndTaskSeparately(t *testing.T) {
	d := newDeliveryLab(t, policy)
	id := d.apply(d.exportArgs()...)["export"].(string)
	if out := d.queueText(0, "check", "all", "--export", id, "--wait"); !strings.Contains(out, "export "+id+" (task 1)") {
		t.Fatal(out)
	}
	job := obj(list(d.ok("jobs")["jobs"])[0])
	if job["export"] != id || job["task"] != float64(1) {
		t.Fatal(job)
	}
}

func TestStatusNamesActiveTaskBeforeDone(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.start("W", 2)
	if out := d.queueText(0, "--as", "W", "status", "--mine"); !strings.Contains(out, "Active task 2 for W") {
		t.Error(out)
	}
	d.ok("--as", "W", "start", "1")
	if out := d.queueText(0, "--as", "W", "next", "--mine"); !strings.Contains(out, "Active task 1 for W") {
		t.Error(out)
	}
	d.ok("--as", "W", "stop")
	if out := d.queueText(0, "--as", "W", "status", "--mine"); !strings.Contains(out, "No active task for W") {
		t.Error(out)
	}
}

func TestStatusShowsResourceClaimAsAReleaseOption(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "--resource", "build")
	if claims := obj(d.ok("--as", "W", "status", "--mine")["claims"]); claims["//resource/build"] == nil {
		t.Fatal("lost the resource key in JSON")
	}
	for _, args := range [][]string{{"board", "--once"}, {"--as", "W", "status", "--mine"}} {
		out := d.queueText(0, args...)
		if strings.Contains(out, "//resource/build") || !strings.Contains(out, "CLAIM       W   --resource build") {
			t.Error(out)
		}
	}
	d.ok("--as", "W", "release", "--resource", "build")
	if out := d.queueText(0, "--as", "W", "status", "--mine"); strings.Contains(out, "CLAIM") {
		t.Error(out)
	}
}
