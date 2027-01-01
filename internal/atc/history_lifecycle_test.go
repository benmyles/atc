package atc

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Park a real CLI process at a named fault boundary, perform an independent
// action, then let it continue. Each lab uses the boundary only once.
func (d *lab) pausedCommand(phase string, change func(), args ...string) response {
	d.t.Helper()
	ch := make(chan response, 1)
	go func() { ch <- d.invoke([]string{"ATC_TEST_PAUSE=" + phase}, args...) }()
	waitFile(d.t, filepath.Join(d.base, "paused-"+phase))
	func() {
		defer func() {
			if err := os.WriteFile(filepath.Join(d.base, "resume-"+phase), nil, 0600); err != nil {
				d.t.Fatal(err)
			}
		}()
		change()
	}()
	return <-ch
}

func TestLandedTasksRemainHistorical(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	d.commit("W1", "auth", "land this\n")
	d.ok("task", "add", "follow", "--needs", "1", "--owner", "W2")
	d.git("add", "auth")
	d.git("commit", "-qm", "land integration")
	d.apply("reconcile")
	before := d.ok("status")
	archived := obj(list(before["tasks"])[0])
	if archived["landed"] != true || archived["done"] != true {
		t.Fatal(archived)
	}
	d.ok("--as", "W2", "start", "2")
	d.commit("W2", "other", "next\n")
	for _, cmd := range [][]string{
		{"task", "ask", "1", "reopen?"},
		{"task", "assign", "1", "--to", "W3"},
		{"depends", "1", "2", "--preview"},
	} {
		r := d.invoke(nil, cmd...)
		if r.code != coordination || r.err != nil || !strings.Contains(string(r.output), "landed") {
			t.Errorf("wanted actionable landed-task refusal for %v, got %d %v %s", cmd, r.code, r.err, r.output)
		}
	}
	d.ok("task", "note", "1", "Useful historical context")
	state := d.ok("status")
	task := obj(list(state["tasks"])[0])
	if task["done"] != true || task["owner"] != "W1" || task["question"] != nil || task["landed"] != true {
		t.Fatal("lost landed state", task)
	}
	d.ok("show", "1.1", "--stat")
	for _, flag := range []string{"--task", "--stack"} {
		failure := d.expect(prerequisite, "--as", "W2", "check", "all", flag, "1", "--wait")
		if !strings.Contains(encode(failure), "landed") || !strings.Contains(encode(failure), "atc --as W2 check all --checkpoint 1.1 --wait") {
			t.Errorf("no route to a landed revision from %s: %v", flag, failure)
		}
	}
	old := d.ok("--as", "W2", "check", "all", "--checkpoint", "1.1", "--wait")
	if obj(list(old["requests"])[0])["applicable"] != false {
		t.Fatal("landed checkpoint treated as current")
	}
	// A previously accepted assignment could clear a landed task's Done
	// bit. Opening such a checkout must not strand subsequent tasks.
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE workspace SET state=json_set(state,'$.tasks."1".done',json('false'))`); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "W2", "done")
	d.ok("check", "all", "--workspace", "--final")
}

func TestBoardReadsCommittedSnapshotDuringCheckpoint(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "first\n")
	request := requestID(d.ok("check", "all", "--task", "1", "--wait"))
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "second\n")
	previous := d.ok("status")
	save := d.pausedCommand("history-in-transaction", func() {
		if d.ok("receipt", request)["applicable"] != true {
			t.Error("lost committed evidence during write")
		}
		for _, args := range [][]string{{"board", "--once"}, {"status"}, {"next"}, {"review"}, {"explain", "1"}} {
			view := d.invoke(nil, args...)
			if view.code != 0 || view.err != nil {
				t.Errorf("%v blocked by pending write: %v %s", args, view.err, view.output)
				return
			}
			if view.data["generation"] != previous["generation"] || view.data["integration"] != previous["integration"] || view.data["pending"] != "paused-writer" || view.data["sequence"] != previous["sequence"] {
				t.Error("inspection saw partial publish", args, view.data["generation"], view.data["sequence"])
			}
			task := obj(list(view.data["tasks"])[0])
			ev := obj(list(task["evidence"])[0])
			if ev["current"] != true || ev["passed"] != true || ev["newer_draft"] != true || task["ready_for_review"] != false {
				t.Error("board and receipt disagree during write", args, ev["outdated"])
			}
			if view.data["drift"] != "" || !strings.Contains(encode(view.data["pending_guidance"]), "in progress") || strings.Contains(encode(task["next"]), "recover") {
				t.Error("active operation treated as a crash", args, task["next"])
			}
		}
	}, "--as", "W", "checkpoint", "-m", "second", "--request-id", "paused-writer")
	if save.err != nil || save.code != 0 {
		t.Fatal(save.err, string(save.output))
	}
	d.assertGen(2)
	if d.ok("receipt", request)["applicable"] != false {
		t.Fatal("superseded evidence still counts")
	}
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "third\n")
	d.crash("history-pinned", "--as", "W", "checkpoint", "-m", "third", "--request-id", "interrupted")
	if m := d.ok("board", "--once"); m["pending"] != "interrupted" || !strings.Contains(encode(m["pending_guidance"]), "atc recover --preview") {
		t.Error("missing guidance for stopped writer")
	}
	d.apply("recover")
	d.assertGen(3)
}

func TestHistoryCommitFailureIdentifiesPendingWrite(t *testing.T) {
	for _, action := range []string{"checkpoint", "restore"} {
		t.Run(action, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("Owner", 1)
			d.commit("Owner", "auth", "earlier\n")
			d.commit("Owner", "auth", "latest\n")
			index := d.get(".git/index")
			id := "pending-" + action
			cmd := []string{action, "1.1"}
			want := "earlier\n"
			if action == "checkpoint" {
				d.ok("--as", "Owner", "claim", "auth")
				want = "new\n"
				d.put("auth", want)
				cmd = []string{"--as", "Owner", "checkpoint", "auth", "-m", "save"}
			}
			plan := d.ok(append(cmd, "--preview")...)["plan"].(string)
			args := append(cmd, "--apply", plan, "--request-id", id)
			db := d.receiptDB()
			if _, err := db.Exec(`CREATE TRIGGER fail_generation BEFORE INSERT ON generations
				BEGIN SELECT RAISE(ABORT,'generation write failed'); END`); err != nil {
				t.Fatal(err)
			}
			out := d.expect(internal, args...)
			msg := encode(out["error"])
			if out["checkpoint"] != nil || !strings.Contains(msg, "generation write failed") || !strings.Contains(msg, id) || !strings.Contains(msg, "atc recover --preview") || action == "restore" && !strings.Contains(msg, "live files") {
				t.Error("no accurate pending operation warning", out)
			}
			d.assertGen(2)
			if d.ok("status")["pending"] != id || d.get("auth") != want {
				t.Fatal("wrong recovery state")
			}
			d.expect(coordination, args...)
			if _, err := db.Exec("DROP TRIGGER fail_generation"); err != nil {
				t.Fatal(err)
			}
			finished := d.apply("recover")
			if finished["checkpoint"] != "1.3" || encode(finished) != encode(d.ok(args...)) || d.get("auth") != want || d.get(".git/index") != index {
				t.Fatal("lost or duplicated revision")
			}
			d.assertGen(3)
			d.ok("doctor")
		})
	}
}

func TestHistoryRechecksNewBlockerBeforePublication(t *testing.T) {
	for _, action := range []string{"restore", "depends"} {
		for _, recovery := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/recovery-%t", action, recovery), func(t *testing.T) {
				d := newLab(t, policy)
				d.init()
				d.start("W1", 1)
				d.commit("W1", "auth", "first\n")
				args := []string{"restore", "1.1"}
				if action == "restore" {
					d.commit("W1", "auth", "second\n")
				} else {
					d.start("W2", 2)
					d.commit("W2", "other", "independent\n")
					args = []string{"depends", "2", "1"}
				}
				before := d.get("auth")
				plan := d.ok(append(args, "--preview")...)["plan"].(string)
				apply := append(args, "--apply", plan)
				block := func() { d.ok("task", "ask", "1", "Wait before changing this history") }
				if recovery {
					d.crash("history-pinned", apply...)
					block()
					p := d.ok("recover", "--preview")
					if obj(p["review"])["decision"] != "abandon stale candidate" {
						t.Fatalf("recovery would ignore an open question: %v", obj(p["review"])["decision"])
					}
					d.ok("recover", "--apply", p["plan"].(string))
				} else {
					r := d.pausedCommand("history-pinned", block, apply...)
					if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "question") {
						t.Fatalf("history ignored a new blocker: %d %v %s", r.code, r.err, r.output)
					}
				}
				if d.get("auth") != before || d.ok("status")["pending"] != "" {
					t.Fatal("lost work or left a pending operation")
				}
				d.assertGen(2)
				d.ok("task", "answer", "1", "Proceed after review")
				d.apply(args...)
				d.assertGen(3)
			})
		}
	}
}

func TestCheckpointLastMomentRejectionReleasesReservation(t *testing.T) {
	for _, action := range []string{"release", "question", "replacement"} {
		t.Run(action, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("W", 1)
			session := d.ok("--as", "W", "start", "1")["session"].(string)
			d.ok("--as", "W", "claim", "auth")
			d.put("auth", "preserve me\n")
			r := d.pausedCommand("history-before-transaction", func() {
				switch action {
				case "release":
					d.ok("--as", "W", "release")
				case "question":
					d.ok("task", "ask", "1", "Ready for review?")
				case "replacement":
					d.ok("--as", "W", "stop")
					d.ok("--as", "W", "start", "1", "--new")
				}
			}, "--as", "W", "--session", session, "checkpoint", "--request-id", "old-request", "auth", "-m", "interrupted")
			if r.code != coordination || r.err != nil {
				t.Fatalf("unexpected publication %d %v %s", r.code, r.err, r.output)
			}
			status := d.ok("status")
			if status["pending"] != "" || status["generation"] != float64(0) || d.get("auth") != "preserve me\n" {
				t.Fatalf("rejected checkpoint interferes with other work: pending=%v generation=%v", status["pending"], status["generation"])
			}
			d.start("Y", 2)
			d.commit("Y", "other", "independent\n")
			if action == "question" {
				d.ok("task", "answer", "1", "yes")
			} else {
				d.ok("--as", "W", "read", "auth")
				d.ok("--as", "W", "claim", "--review", "auth")
			}
			next := d.ok("--as", "W", "checkpoint", "-m", "reviewed", "--request-id", "fresh")
			if fmt.Sprint(next["checkpoint"]) != "1.1" {
				t.Fatal(next)
			}
			d.assertGen(2)
		})
	}
}

func TestRestoreBlockerAtLiveWriteBoundary(t *testing.T) {
	for _, phase := range []string{"restore-before-write", "restore-after-write"} {
		t.Run(phase, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("W", 1)
			d.commit("W", "auth", "first\n")
			d.commit("W", "auth", "second\n")
			plan := d.ok("restore", "1.1", "--preview")
			r := d.pausedCommand(phase, func() {
				d.ok("task", "ask", "1", "Hold the next edit")
			}, "restore", "1.1", "--apply", plan["plan"].(string))
			if phase == "restore-before-write" {
				if r.err != nil || r.code != coordination || d.get("auth") != "second\n" {
					t.Fatalf("blocked before first write: %v %s", r.err, r.output)
				}
				d.assertGen(2)
			} else {
				if r.err != nil || r.code != 0 || d.get("auth") != "first\n" {
					t.Fatalf("incomplete live write: %v %s", r.err, r.output)
				}
				d.assertGen(3)
			}
			if d.ok("status")["pending"] != "" {
				t.Fatal("restore left unresolved")
			}
			d.expect(coordination, "--as", "W", "claim", "auth")
			d.ok("task", "answer", "1", "Continue")
			if phase == "restore-after-write" {
				msg := d.expect(coordination, "--as", "W", "claim", "auth")
				if !strings.Contains(encode(msg), "stale read") {
					t.Fatal(msg)
				}
				d.ok("--as", "W", "read", "auth")
			}
			d.ok("--as", "W", "claim", "auth")
		})
	}
}

func TestRestoreNotifiesOnlyAffectedReadersOnce(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Author", 1)
	d.start("Reader", 2)
	d.start("Other", 3)
	d.commit("Author", "auth", "first\n")
	d.commit("Author", "auth", "second\n")
	d.ok("--as", "Reader", "read", "auth")
	d.ok("--as", "Other", "read", "other")
	seq := fmt.Sprint(d.ok("status")["sequence"])
	token := d.ok("restore", "1.1", "--preview")["plan"].(string)
	cmd := []string{"restore", "1.1", "--apply", token, "--request-id", "restore-once"}
	d.crash("history-committed", cmd...)
	d.ok(cmd...)
	d.ok(cmd...)
	got := make(map[string]int)
	for _, event := range list(d.ok("events", "--after", seq)["events"]) {
		v := obj(event)
		if v["action"] == "stale-read" {
			if !strings.Contains(v["detail"].(string), "auth") {
				t.Fatal(v)
			}
			got[v["recipient"].(string)]++
		}
	}
	if len(got) != 2 || got["Author"] != 1 || got["Reader"] != 1 {
		t.Fatal("stale reader notices", got)
	}
	for _, worker := range []string{"Author", "Reader"} {
		d.expect(coordination, "--as", worker, "claim", "auth")
		if d.ok("--as", worker, "read", "auth")["content"] != "first\n" {
			t.Fatal("did not read restored bytes")
		}
	}
	d.ok("--as", "Author", "claim", "auth")
}

func TestCheckpointReplayBindsRelativeSelection(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Worker", 1)
	d.ok("--as", "Worker", "claim", "one/file", "two/file")
	d.put("one/file", "first path\n")
	d.put("two/file", "still a draft\n")
	first, second := *d, *d
	first.root = filepath.Join(d.root, "one")
	second.root = filepath.Join(d.root, "two")
	args := []string{"--as", "Worker", "checkpoint", "file", "-m", "capture this file", "--request-id", "capture"}
	result := first.ok(args...)
	if r := second.invoke(nil, args...); r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "path") {
		t.Fatalf("replayed a different file as a successful request: exit %d %v %s", r.code, r.err, r.output)
	}
	if state := d.ok("status"); state["generation"] != float64(1) || obj(state["claims"])["two/file"] == nil {
		t.Fatal(state)
	}
	// A real retry returns the receipt even after the live object changes type.
	if err := os.Rename(filepath.Join(first.root, "file"), filepath.Join(first.root, "saved.scratch")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(first.root, "file"), 0700); err != nil {
		t.Fatal(err)
	}
	if again := first.ok(args...); encode(result) != encode(again) {
		t.Fatal("identical request lost its receipt")
	}
	if err := os.Remove(filepath.Join(first.root, "file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(first.root, "saved.scratch"), filepath.Join(first.root, "file")); err != nil {
		t.Fatal(err)
	}
	args[len(args)-1] = "separate"
	second.ok(args...)
	d.assertGen(2)
}
