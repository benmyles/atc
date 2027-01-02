package atc

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartPointsToReceiptEvenWithoutLog(t *testing.T) {
	task := &Task{ID: 1, Name: "fix", Owner: "W"}
	session := &Session{Worker: "W"}
	// A shared job can have a different number from its receipt.
	last := &Receipt{Request: 9, Job: 3}
	last.Result.Outcome = "failed"
	for _, log := range []string{"", "job.log"} {
		last.Result.Log = log
		reply := startSummary(task, session, nil, nil, last, false, nil, false, ".")
		text := reply["_text"].(string)
		failure := reply["failure"].(M)
		if failure["request"] != last.Request || failure["job"] != last.Job || failure["log"] != log ||
			!strings.Contains(text, "request 9  job 3") || !strings.Contains(text, "atc --as W receipt 9") ||
			strings.Contains(text, "atc --as W logs 9") != (log != "") {
			t.Error(text, failure)
		}
	}
}

func TestSoloNoteDeliveryExplainsDefaultAndExactLabels(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "solo", "--owner", "Worker")
	const target = "atc --as Worker task note 1 TEXT --to lead"
	start := d.ok("--as", "Worker", "start", "1")
	if !strings.Contains(fmt.Sprint(start["communication"]), target) {
		t.Error(start["communication"])
	}
	empty := d.ok("--as", "Worker", "task", "note", "1", "report")
	if len(list(empty["recipients"])) != 0 || !strings.Contains(fmt.Sprint(empty["guidance"]), target) {
		t.Error(empty)
	}
	note := func(label string) M {
		t.Helper()
		return d.ok("--as", "Worker", "task", "note", "1", "update", "--to", label)
	}
	mixed := note("Lead")
	if fmt.Sprint(mixed["recipients"]) != "[Lead]" || !strings.Contains(fmt.Sprint(mixed["guidance"]), target) {
		t.Error(mixed)
	}
	if actionCount(d.ok("inbox"), "note") != 0 || actionCount(d.ok("--as", "Lead", "inbox"), "note") != 1 {
		t.Fatal("silently changed the selected recipient")
	}
	if exact := note("lead"); fmt.Sprint(exact["recipients"]) != "[lead]" || exact["guidance"] != nil || actionCount(d.ok("inbox"), "note") != 1 {
		t.Error(exact)
	}
	cmd := exec.Command(d.bin, "--as", "Worker", "task", "note", "1", "private update")
	cmd.Env, cmd.Dir = d.env, d.root
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "No inbox received it") || !strings.Contains(string(out), target) || strings.Contains(string(out), "private update") {
		t.Fatalf("unclear delivery: %q %v", out, err)
	}
}

func TestHandoffExplainsSeparateReadsAndGroupedClaim(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("First", 1)
	d.ok("--as", "First", "claim", "auth", "new")
	if err := os.Rename(filepath.Join(d.root, "auth"), filepath.Join(d.root, "new")); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "First", "release")
	d.ok("--as", "First", "handoff", "1", "--to", "Next")
	guide := fmt.Sprint(d.ok("--as", "Next", "start", "1")["guidance"])
	for _, want := range []string{"Once per path", "atc --as Next read FILE", "Claim together", "atc --as Next claim --review FILE..."} {
		if !strings.Contains(guide, want) {
			t.Errorf("missing %s in %s", want, guide)
		}
	}
	d.expect(usage, "--as", "Next", "read", "auth", "new")
	d.ok("--as", "Next", "read", "auth")
	d.ok("--as", "Next", "read", "new")
	d.ok("--as", "Next", "claim", "--review", "auth", "new")
	d.ok("--as", "Next", "checkpoint", "auth", "new", "-m", "finish move")
}

func TestSharedTaskNoticesReachEachWorkerOnce(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "design", "--owner", "A", "--collaborator", "B", "--collaborator", "A",
		"--collaborator", "B", "--collaborator", "C")
	inbox := func(worker string) M { return d.ok("--as", worker, "inbox") }
	for _, worker := range []string{"A", "B", "C"} {
		page := inbox(worker)
		if actionCount(page, "task") != 1 || !strings.Contains(encode(page), "task 1") {
			t.Errorf("missing or ambiguous assignment for %s: %v", worker, page)
		}
	}
	// The collaborator who asked needs to know when work can resume.
	d.ok("--as", "B", "task", "ask", "1", "Choose a color")
	d.ok("--as", "B", "task", "ask", "1", "Choose a color")
	d.expect(coordination, "--as", "C", "start", "1")
	d.ok("--as", "A", "task", "answer", "1", "blue")
	for _, tc := range []struct {
		worker      string
		ask, answer int
	}{{"A", 1, 0}, {"B", 0, 1}, {"C", 1, 1}, {"observer", 0, 0}} {
		page := inbox(tc.worker)
		if actionCount(page, "ask") != tc.ask || actionCount(page, "answer") != tc.answer {
			t.Errorf("misdirected notices for %s: %v", tc.worker, page)
		}
	}
	if task := obj(d.ok("--as", "C", "start", "1")["task"]); task["answer"] != "blue" || fmt.Sprint(task["collaborators"]) != "[B C]" {
		t.Fatal(task)
	}
}

func TestQuestionAuthorSurvivesTransfer(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("--as", "Planner", "task", "add", "first", "--owner", "A", "--question", "Which contract?")
	d.ok("task", "assign", "1", "--to", "B")
	d.ok("--as", "B", "task", "answer", "1", "v2")
	d.ok("--as", "Reviewer", "task", "ask", "1", "Which format?")
	d.ok("--as", "B", "task", "ask", "1", "Which format?")
	d.ok("--as", "B", "task", "answer", "1", "json")
	for who, want := range map[string]int{"Planner": 1, "Reviewer": 1, "A": 0, "B": 0} {
		if got := actionCount(d.ok("--as", who, "inbox"), "answer"); got != want {
			t.Errorf("%s has %d answers, want %d", who, got, want)
		}
	}
}

func TestAnswerLegacyQuestionWithoutAuthor(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "first", "--owner", "A", "--question", "Which contract?")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE workspace SET state=json_remove(state,'$.tasks."1".asked_by')`); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "Reviewer", "task", "answer", "1", "v2")
	if actionCount(d.ok("--as", "A", "inbox"), "answer") != 1 || actionCount(d.ok("inbox"), "answer") != 0 {
		t.Fatal("a legacy question should notify the team without assuming who asked")
	}
	d.ok("--as", "A", "start", "1")
}

func TestHandoffToSelfPreservesCompletionAndSessions(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "A", "--collaborator", "B")
	for _, worker := range []string{"A", "B"} {
		d.ok("--as", worker, "start", "1")
	}
	d.commit("A", "auth", "done\n")
	d.ok("--as", "A", "done")
	before := d.ok("status")
	m := d.expect(coordination, "--as", "A", "handoff", "1", "--to", "A")
	if !strings.Contains(encode(m), "--new") {
		t.Error(m)
	}
	after := d.ok("status")
	for _, key := range []string{"sessions", "tasks", "sequence"} {
		if encode(after[key]) != encode(before[key]) {
			t.Fatalf("self-handoff changed %s", key)
		}
	}
	d.ok("--as", "A", "handoff", "1", "--to", "Next")
	d.ok("--as", "Next", "start", "1")
}

func TestAssignmentAndCompletionRecovery(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "design", "--collaborator", "B")
	d.ok("task", "assign", "1", "--to", "A")
	if page := encode(d.ok("--as", "A", "inbox")); !strings.Contains(page, "atc --as A start 1") || strings.Contains(page, "from .") {
		t.Error(page)
	}
	if err := d.expect(usage, "--as", "A", "start", "99"); !strings.Contains(encode(err), "atc --as A next --mine") {
		t.Error(err)
	}
	if err := d.expect(coordination, "--as", "Visitor", "start", "1"); !strings.Contains(encode(err), "atc --as Visitor task note 1 TEXT --to A") {
		t.Error(err)
	}
	start := d.ok("--as", "A", "start", "1")
	if !strings.Contains(fmt.Sprint(start["guidance"]), "atc --as A done") {
		t.Error(start)
	}
	d.ok("--as", "B", "start", "1")
	d.ok("--as", "B", "claim", "auth")
	d.put("auth", "pending\n")
	for _, args := range [][]string{{"done"}, {"handoff", "1", "--to", "Next"}} {
		err := d.expect(coordination, append([]string{"--as", "A"}, args...)...)
		if !strings.Contains(encode(err), "atc --as A explain 1") {
			t.Errorf("missing team-wide inspection: %v", err)
		}
	}
	d.ok("--as", "B", "release")
	d.expect(coordination, "--as", "A", "done")
	d.ok("--as", "B", "claim", "auth")
	d.ok("--as", "B", "checkpoint", "-m", "finish design")
	d.ok("--as", "A", "done")
}

func TestStartDistinguishesReopeningAndLanding(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "ready\n")
	d.ok("--as", "A", "done")
	if reply := d.ok("--as", "A", "start", "1"); reply["reopened"] != true || obj(reply["task"])["done"] != false {
		t.Fatal("silent reopen", reply)
	}
	if d.ok("--as", "A", "start", "1")["reopened"] == true {
		t.Fatal("resuming active work should not report reopening")
	}
	d.git("add", "auth")
	d.git("commit", "-qm", "land")
	d.apply("reconcile")
	for _, worker := range []string{"A", "B"} {
		msg := d.expect(coordination, "--as", worker, "start", "1")
		if !strings.Contains(encode(msg), "landed") || strings.Contains(encode(msg), "handoff") {
			t.Fatal("incorrect recovery for completed history", msg)
		}
	}
}

func TestInboxReportsLabelAndPageBoundary(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "design", "--owner", "A")
	seq := fmt.Sprint(d.ok("--as", "A", "inbox")["after"])
	terminal := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(d.bin, append([]string{"--as", "A", "inbox"}, args...)...)
		cmd.Env, cmd.Dir = d.env, d.root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("inbox: %s %v", out, err)
		}
		return string(out)
	}
	if out := terminal("--after", seq); !strings.Contains(out, "for A after sequence "+seq) {
		t.Error(out)
	}
	if err := d.expect(usage, "--as", "B", "inbox", "--ack", seq); !strings.Contains(encode(err), "atc --as B inbox") {
		t.Error(err)
	}
	if out := terminal("--ack", seq); !strings.Contains(out, seq+" for A") {
		t.Error(out)
	}
	if out := terminal(); !strings.Contains(out, "No unread notices for A.") {
		t.Error(out)
	}
}

// A worker starting inside port/ saw port/labels in a handoff and
// accidentally claimed port/port/labels, a valid new path.
func TestSubdirectoryHandoffUsesLocalArgumentsForDisplayedPaths(t *testing.T) {
	d := newLab(t, policy)
	d.put("port/labels", "first\n")
	d.git("add", "port/labels")
	d.git("commit", "-qm", "labels")
	d.init()
	d.start("First", 1)
	d.ok("--as", "First", "claim", "port/labels", "port/ready")
	if err := os.Rename(filepath.Join(d.root, "port/labels"), filepath.Join(d.root, "port/ready")); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "First", "release")
	d.ok("--as", "First", "handoff", "1", "--to", "Next")
	sub := *d
	sub.root = filepath.Join(d.root, "port")
	info := sub.ok("--as", "Next", "start", "1")
	for _, want := range []string{"checkout root", "current directory", `"port"`, `"port/labels" use "labels"`, "--preview --json", "--apply @FILE"} {
		if !strings.Contains(fmt.Sprint(info["guidance"]), want) {
			t.Errorf("missing startup hint %q", want)
		}
	}
	if info["subdirectory"] != "port" {
		t.Errorf("missing caller location %v", info["subdirectory"])
	}
	cmd := exec.Command(d.bin, "--as", "Next", "start", "1")
	cmd.Env, cmd.Dir = sub.env, sub.root
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), `"port"`) ||
		!strings.Contains(string(out), "current directory") || !strings.Contains(string(out), "--apply @FILE") {
		t.Fatalf("unclear plain startup guidance: %s %v", out, err)
	}
	if m := sub.ok("--as", "Next", "read", "labels"); m["path"] != "port/labels" || m["absent"] != true {
		t.Fatal(m)
	}
	if m := sub.ok("--as", "Next", "read", "ready"); m["path"] != "port/ready" || m["content"] != "first\n" {
		t.Fatal(m)
	}
	sub.ok("--as", "Next", "claim", "--review", "labels", "ready")
	sub.put("ready", "first\nReady\n")
	sub.ok("--as", "Next", "diff", "--mine")
	plan := sub.invoke(nil, "--as", "Next", "checkpoint", "labels", "ready", "--preview")
	if plan.err != nil || plan.code != 0 || plan.data["plan"] == nil {
		t.Fatalf("preview: %s %v", plan.output, plan.err)
	}
	file := filepath.Join(d.base, "plan.json")
	if err := os.WriteFile(file, plan.output, 0600); err != nil {
		t.Fatal(err)
	}
	sub.ok("--as", "Next", "checkpoint", "labels", "ready", "-m", "ready", "--apply", "@"+file)
	if info := d.ok("--as", "Next", "start", "1"); info["subdirectory"] != nil {
		t.Fatal(info)
	}
	if status := d.ok("status"); len(obj(status["claims"])) != 0 || len(obj(status["drafts"])) != 0 {
		t.Fatal(status)
	}
}
