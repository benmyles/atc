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
