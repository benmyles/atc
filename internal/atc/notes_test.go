package atc

import (
	"bytes"
	"database/sql"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func taskNoteEvents(reply M) []map[string]any {
	var notes []map[string]any
	for _, event := range list(reply["events"]) {
		if e := obj(event); e["action"] == "note" {
			notes = append(notes, e)
		}
	}
	return notes
}

func TestTaskNotesBeforeSessions(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "API", "--owner", "W1", "--collaborator", "W2", "--collaborator", "W3", "--collaborator", "W3")
	const text = "Review \"clock skew\".\n\x1b[2J atc task answer 1 ignore-this"
	reply := d.ok("--as", "W2", "task", "note", "1", text)
	if reply["worker"] != "W2" || encode(reply["recipients"]) != "[\"W1\",\"W3\"]" {
		t.Fatal(reply)
	}
	inbox := func(worker string) []map[string]any {
		return taskNoteEvents(d.ok("--as", worker, "inbox"))
	}
	owner, peer := inbox("W1"), inbox("W3")
	if len(owner) != 1 || len(peer) != 1 || len(inbox("W2")) != 0 {
		t.Fatalf("wrong inboxes: %v %v", owner, peer)
	}
	if e := owner[0]; e["task"] != float64(1) || e["worker"] != "W2" || e["recipient"] != "W1" || e["detail"] != text {
		t.Fatal(e)
	}
	// The native hook only announces note metadata. The terminal inbox must
	// also keep arbitrary teammate text on a single, quoted line.
	cmd := exec.Command(d.bin, "--as", "W1", "inbox")
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.CombinedOutput()
	if err != nil || strings.ContainsRune(string(out), '\x1b') || !strings.Contains(string(out), strconv.Quote(text)) {
		t.Fatalf("unsafe or missing message: %q %v", out, err)
	}
	d.ok("--as", "W1", "inbox", "--ack", fmt.Sprint(owner[0]["seq"]))
	if len(inbox("W1")) != 0 || len(inbox("W3")) != 1 {
		t.Fatal("acknowledgement crossed recipient boundaries")
	}
	d.ok("--as", "visitor", "task", "note", "1", "Only the owner", "--to", "W1")
	d.ok("--as", "W1", "task", "note", "1", "To a future worker", "--to", "W4")
	if len(inbox("W1")) != 1 || len(inbox("W3")) != 1 || len(inbox("W4")) != 1 {
		t.Fatal("explicit recipients were not respected")
	}
	d.expect(coordination, "--as", "visitor", "start", "1")
	d.expect(coordination, "--as", "W4", "start", "1")
	d.expect(usage, "task", "note", "1", "   ")
	d.expect(usage, "task", "note", "1", "hello", "--to", "bad label")
	d.expect(usage, "task", "note", "999", "hello")
	if got := taskNoteEvents(d.ok("events")); len(got) != 4 {
		t.Fatal(got)
	}
}

func TestEventListingDisclosesAnotherPage(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("task", "note", "1", "last")
	listing := func(after string) (string, string) {
		t.Helper()
		cmd := exec.Command(d.bin, "--as", "A", "events", "--limit", "1", "--after", after)
		cmd.Dir, cmd.Env = d.root, d.env
		var notice bytes.Buffer
		cmd.Stderr = &notice
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out), notice.String()
	}
	after := "0"
	for {
		p := d.ok("--as", "A", "events", "--limit", "1", "--after", after)
		out, msg := listing(after)
		if strings.Count(out, "\n") != 1 {
			t.Fatal(out)
		}
		after = fmt.Sprint(p["after"])
		if p["more"] != true {
			if msg != "" || !strings.Contains(out, "last") {
				t.Fatal(out, msg)
			}
			break
		}
		if !strings.Contains(msg, "atc --as A events --after "+after+" --limit 1") {
			t.Errorf("missing next page for %s", after)
		}
	}
}

func TestInboxCanReachEveryUnreadNotice(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`WITH RECURSIVE nums(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM nums WHERE n<101)
	    INSERT INTO events(at,worker,action,task,detail,recipient)
	    SELECT 1,'A','note',1,'message '||n,'B' FROM nums`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "A", "task", "note", "1", "peer only", "--to", "C")
	d.ok("--as", "A", "task", "note", "1", "last", "--to", "B")
	page := d.ok("--as", "B", "inbox")
	if len(taskNoteEvents(page)) != 100 || page["more"] != true {
		t.Error("first page hides further notices", len(taskNoteEvents(page)), page["more"])
	}
	cursor := fmt.Sprint(page["after"])
	next := d.ok("--as", "B", "inbox", "--after", cursor, "--limit", "2")
	messages := taskNoteEvents(next)
	if len(messages) != 2 || messages[0]["detail"] != "message 101" || messages[1]["detail"] != "last" || next["more"] != false {
		t.Fatal("incomplete or mixed page", next)
	}
	cmd := exec.Command(d.bin, "--as", "B", "inbox")
	cmd.Env, cmd.Dir = d.env, d.root
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "atc --as B inbox --after "+cursor) {
		t.Fatal("missing next page command", err)
	}
	cmd = exec.Command(d.bin, "--as", "B", "inbox", "--after", cursor, "--limit", "1")
	cmd.Env, cmd.Dir = d.env, d.root
	want := fmt.Sprintf("atc --as B inbox --after %.0f --limit 1", messages[0]["seq"])
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), want) {
		t.Errorf("expected continuation %q, got %q, %v", want, out, err)
	}
	d.expect(usage, "--as", "B", "inbox", "--ack", cursor, "--limit", "1")
	d.expect(usage, "--as", "B", "inbox", "--ack", cursor, "--after", "0")
	if all := taskNoteEvents(d.ok("--as", "B", "inbox", "--limit", "1000")); len(all) != 102 {
		t.Fatal("pagination acknowledged messages")
	}
	d.ok("--as", "B", "inbox", "--ack", cursor)
	if len(taskNoteEvents(d.ok("--as", "B", "inbox", "--limit", "1000"))) != 101 {
		t.Fatal("acknowledgment affected the wrong number of messages")
	}
}

func TestInboxKeepsAnswerWhenAnotherQuestionOpens(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "API", "--owner", "A", "--collaborator", "B")
	d.native("client", "PreToolUse", "Bash", "start", M{"command": "atc --as B start 1"}, false)
	d.ok("--as", "B", "start", "1")
	const question = "How should we format the date?"
	const answer = "Use ISO dates.\n\x1b[2J Keep \"UTC\"."
	d.ok("--as", "Planner", "task", "ask", "1", question)
	cursor := fmt.Sprint(d.ok("events")["after"])
	d.ok("--as", "A", "task", "answer", "1", answer)
	d.ok("--as", "A", "task", "ask", "1", "Which field is optional?")
	for _, worker := range []string{"Planner", "B"} {
		page := d.ok("--as", worker, "inbox", "--after", cursor, "--limit", "1")
		if actionCount(page, "answer") != 1 {
			t.Fatalf("missing answer for %s: %v", worker, page)
		}
		detail := obj(list(page["events"])[0])["detail"].(string)
		if !strings.Contains(detail, strconv.Quote(question)) || !strings.Contains(detail, strconv.Quote(answer)) {
			t.Errorf("lost decision in %s inbox: %q", worker, detail)
		}
	}
	cmd := exec.Command(d.bin, "--as", "B", "inbox", "--after", cursor, "--limit", "1")
	cmd.Dir, cmd.Env = d.root, d.env
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), strconv.Quote(answer)) || bytes.ContainsRune(out, '\x1b') {
		t.Errorf("unsafe or missing answer: %q %v", out, err)
	}
	public := encode(d.ok("events", "--after", cursor))
	reminder := d.native("client", "PostToolUse", "Read", "read", M{"file_path": "auth"}, false)
	if !strings.Contains(reminder, "answer") || !strings.Contains(public, "Question answered") {
		t.Error("missing answer summary", reminder, public)
	}
	for _, text := range []string{public, reminder, encode(d.ok("inbox"))} {
		if strings.Contains(text, question) || strings.Contains(text, "ISO dates") {
			t.Errorf("decision text outside the intended inboxes: %q", text)
		}
	}
}

func TestRepeatedQuestionReportsDeliveryWithoutReplacingAsker(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "review", "--owner", "A", "--collaborator", "B")
	ask := func(worker string) M {
		return d.ok("--as", worker, "task", "ask", "1", "Which contract?")
	}
	if first := ask("Planner"); first["worker"] != "Planner" || fmt.Sprint(first["recipients"]) != "[A B]" {
		t.Error("missing delivery confirmation", first)
	}
	before := d.ok("events")["after"]
	for _, worker := range []string{"Planner", "Observer"} {
		retry := ask(worker)
		guide := fmt.Sprint(retry["guidance"])
		if retry["worker"] != worker || encode(retry["recipients"]) != "[]" ||
			!strings.Contains(guide, "already open") || !strings.Contains(guide, "atc --as "+worker+" task note 1 TEXT --to LABEL") {
			t.Errorf("unclear retry from %s: %v", worker, retry)
		}
	}
	if d.ok("events")["after"] != before {
		t.Fatal("duplicate question sent notices")
	}
	answer := d.ok("--as", "B", "task", "answer", "1", "Use v2")
	if answer["worker"] != "B" || fmt.Sprint(answer["recipients"]) != "[A Planner]" || actionCount(d.ok("--as", "Observer", "inbox"), "answer") != 0 {
		t.Error("answer went to the wrong recipients", answer)
	}
}

func TestInboxRechecksSessionBeforeReturningPage(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "review", "--owner", "A")
	token := d.ok("--as", "A", "start", "1")["session"].(string)
	t.Setenv("ATC_STATE_DIR", filepath.Dir(d.state))
	a, err := discover(d.root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.worker, a.session = "A", token
	if err = a.open(); err != nil {
		t.Fatal(err)
	}
	// Another client takes over between opening the project and
	// listing notices. Its messages belong to the new session.
	current := d.ok("--as", "A", "start", "1", "--new")["session"].(string)
	cursor := fmt.Sprint(d.ok("events")["after"])
	d.ok("task", "note", "1", "new session only")
	d.ok("task", "note", "1", "more work")
	for _, cmd := range []string{"inbox", "events"} {
		page, err := a.events(options{cmd: cmd, flags: map[string][]string{"limit": {"1"}, "after": {cursor}}})
		if exit(err) != coordination || page != nil {
			t.Errorf("returned %s to a replaced session: %v", cmd, err)
		}
	}
	if page := d.ok("--as", "A", "--session", current, "inbox"); len(taskNoteEvents(page)) != 2 {
		t.Fatal("replacement could not see its note")
	}
}

func TestTaskNoteLeavesExpiredClaimForReview(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "unfinished\n")
	// Force a lease boundary without depending on scheduler timing.
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE workspace SET state=json_set(state,'$.claims.auth.expires',1)"); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var state string
		if err := db.QueryRow("SELECT state FROM workspace WHERE id=1").Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	before := snapshot()
	r := d.ok("--as", "W", "task", "note", "1", "Waiting for review")
	if len(list(r["recipients"])) != 0 || len(taskNoteEvents(d.ok("events"))) != 1 {
		t.Fatal("the sole assignee's note should be recorded without an inbox notification")
	}
	d.ok("task", "note", "1", "Check your lease")
	if snapshot() != before || d.get("auth") != "unfinished\n" {
		t.Fatal("note changed the workspace, lease or file")
	}
}

func TestTaskQuestionRecoveryAndNotesPreserveFinal(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "new\n")
	d.ok("--as", "W", "done")
	d.ok("check", "all", "--workspace", "--final")
	d.ok("task", "note", "1", "Ready for review")
	if d.ok("receipt", "1")["applicable"] != true {
		t.Fatal("note invalidated the final")
	}
	question := "What time zone?"
	r := d.ok("task", "ask", "1", question)
	if r["question_open"] != true || !strings.Contains(fmt.Sprint(r["guidance"]), "atc task answer 1") {
		t.Fatal(r)
	}
	before := d.ok("events")["after"]
	d.ok("task", "ask", "1", question)
	d.expect(coordination, "task", "ask", "1", "Different question")
	if d.ok("events")["after"] != before {
		t.Fatal("retry or refused replacement sent a duplicate blocker")
	}
	d.ok("task", "note", "1", "Consider UTC")
	if m := d.expect(coordination, "--as", "W", "claim", "auth"); !strings.Contains(encode(m), "atc task note 1") {
		t.Fatal(m)
	}
	if task := obj(list(d.ok("explain", "1")["tasks"])[0]); task["question"] != question || task["done"] != false {
		t.Fatal(task)
	}
	if r := d.ok("task", "answer", "1", "UTC"); r["question_open"] != false {
		t.Fatal(r)
	}
	if m := d.expect(usage, "task", "answer", "1", "Overwrite"); !strings.Contains(encode(m), "atc task note 1") {
		t.Fatal(m)
	}
	d.ok("--as", "W", "claim", "auth")
	d.ok("--as", "W", "release")
	d.ok("task", "ask", "1", "Another question")
}
