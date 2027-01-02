package atc

import (
	"strings"
	"testing"
)

func TestNextExplainsWhySessionCannotSwitchTasks(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("task", "add", "new", "--owner", "W")
	d.ok("task", "add", "resume", "--owner", "W")
	d.ok("--as", "W", "start", "3")
	d.ok("--as", "W", "claim", "new-file")
	d.put("new-file", "remember this\n")
	d.ok("--as", "W", "release")
	d.ok("--as", "W", "start", "1")
	d.ok("--as", "W", "claim", "auth", "--resource", "schema")
	d.put("auth", "in progress\n")
	assertBlocked := func() {
		t.Helper()
		for _, cmd := range []string{"status", "next"} {
			for _, row := range list(d.ok("--as", "W", cmd, "--mine")["tasks"]) {
				view := obj(row)
				hint := view["next"].(string)
				if view["id"] != float64(1) && (strings.Contains(hint, "atc --as W start") || !strings.Contains(hint, "task 1") || !strings.Contains(hint, "atc --as W status --mine")) {
					t.Errorf("%s suggests an impossible switch: %s", cmd, hint)
				}
			}
		}
		if failure := d.expect(coordination, "--as", "W", "start", "2"); !strings.Contains(encode(failure), "atc --as W status --mine") {
			t.Error(failure)
		}
	}
	assertBlocked()
	d.ok("--as", "W", "checkpoint", "auth", "-m", "finished")
	assertBlocked()
	d.ok("--as", "W", "release", "--resource", "schema")
	for _, id := range []string{"2", "3"} {
		hint := obj(list(d.ok("--as", "W", "explain", id)["tasks"])[0])["next"].(string)
		if !strings.Contains(hint, "atc --as W start "+id) {
			t.Error(hint)
		}
		d.ok("--as", "W", "start", id)
	}
}

func TestNextWaitsOnRelevantRequestAndKeepsWorker(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.ok("task", "add", "verified", "--owner", "Builder", "--check", "pause")
	d.ok("--as", "Builder", "start", "1")
	d.commit("Builder", "auth", "first\n")
	const run = "atc --as Builder check pause --task 1 --wait"
	next := func(want string) {
		t.Helper()
		got := obj(list(d.ok("--as", "Builder", "next", "--mine")["tasks"])[0])["next"]
		if got != want {
			t.Errorf("next %q, want %q", got, want)
		}
	}
	next(run)
	peer := requestID(d.ok("--as", "Reviewer", "check", "pause", "--task", "1"))
	d.paused()
	defer d.unblock()
	next("atc --as Builder wait " + peer)
	mine := requestID(d.ok("--as", "Builder", "check", "pause", "--task", "1"))
	next("atc --as Builder wait " + mine)
	d.ok("cancel", peer)
	next("atc --as Builder wait " + mine)
	d.commit("Builder", "auth", "second\n")
	next(run)
	fresh := requestID(d.ok("--as", "Builder", "check", "pause", "--task", "1"))
	next("atc --as Builder wait " + fresh)
	d.unblock()
	d.ok("wait", mine)
	d.expect(assertion, "--as", "Builder", "wait", fresh)
	next("atc --as Builder logs " + fresh)
	d.commit("Builder", "auth", "first again\n")
	next(run)
	d.ok("--as", "Builder", "check", "pause", "--task", "1", "--wait")
	next("review the task contribution")
}

func TestNextWaitFiltersPendingInputs(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.ok("task", "add", "verify", "--owner", "Builder", "--check", "color")
	d.ok("--as", "Builder", "start", "1")
	d.commit("Builder", "auth", "first\n")
	block := requestID(d.ok("check", "pause", "--workspace"))
	d.paused()
	defer d.unblock()
	other := d.invoke([]string{"COLOR=blue"}, "check", "color", "--checkpoint", "1.1")
	active := d.invoke([]string{"COLOR=red"}, "check", "color", "--task", "1")
	if other.err != nil || active.err != nil || active.code != 0 || other.code != 0 {
		t.Fatal(other, active)
	}
	id := requestID(active.data)
	for _, color := range []string{"blue", "red"} {
		got := d.invoke([]string{"COLOR=" + color}, "--as", "Builder", "explain", "1")
		if got.err != nil || got.code != 0 {
			t.Fatal(got)
		}
		advice := obj(list(got.data["tasks"])[0])["next"].(string)
		if color == "blue" && !strings.Contains(advice, "check color --task 1") || color == "red" && advice != "atc --as Builder wait "+id {
			t.Errorf("%s: %s", color, advice)
		}
	}
	d.unblock()
	d.ok("wait", block)
	d.ok("wait", requestID(other.data))
	d.expect(assertion, "wait", id)
}

func TestNextDiagnosesUnavailableTool(t *testing.T) {
	d := newLab(t, `[checks.all]
command=["atc-test-absent-executable-412bbd"]
`)
	d.init()
	d.start("Builder", 1)
	d.commit("Builder", "auth", "one\n")
	d.expect(prerequisite, "check", "all", "--task", "1")
	v := obj(list(d.ok("--as", "Builder", "next", "--mine")["tasks"])[0])
	if !strings.Contains(v["next"].(string), "atc-test-absent-executable-412bbd") || !strings.Contains(v["next"].(string), "PATH") {
		t.Fatal(v["next"])
	}
}

func TestDoctorAndNextDetectMissingTaskPin(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	tip := d.commit("A", "auth", "one\n")["commit"].(string)
	d.commit("B", "other", "two\n")
	d.ok("check", "all", "--task", "2", "--wait")
	d.losePin(tip)
	doctor := d.invoke(nil, "doctor")
	if doctor.err != nil || doctor.code != prerequisite || !strings.Contains(encode(doctor.data["problems"]), "recover") {
		t.Errorf("missing task pin was healthy in doctor: %v", doctor.data["problems"])
	}
	s := d.ok("next")
	if !strings.Contains(encode(s["broken_pins"]), tip) {
		t.Errorf("pin invisible in status: %v", s["broken_pins"])
	}
	for _, raw := range list(s["tasks"]) {
		v := obj(raw)
		if v["id"] == float64(1) && !strings.Contains(v["next"].(string), "recover") {
			t.Errorf("next recommends an impossible check: %v", v["next"])
		}
		if v["id"] == float64(2) && v["ready_for_review"] != true {
			t.Fatal("unrelated evidence lost", v)
		}
	}
	repair := d.expect(prerequisite, "recover", "--preview")
	d.ok("recover", "--apply", repair["plan"].(string))
	d.ok("doctor")
	if v := obj(list(d.ok("--as", "A", "next", "--mine")["tasks"])[0]); v["next"] != "atc --as A check all --task 1 --wait" {
		t.Fatal(v)
	}
}

func TestNextQuestionBeforeStart(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "Chip", "--owner", "Artist", "--collaborator", "Copy")
	d.ok("--as", "Planner", "task", "ask", "1", "Which color?")
	d.ok("--as", "Planner", "task", "note", "1", "Approval. Use Lagoon.", "--to", "Artist")
	for _, label := range []string{"Artist", "Copy"} {
		for _, cmd := range [][]string{{"next", "--mine"}, {"status", "--mine"}, {"explain", "1"}} {
			v := obj(list(d.ok(append([]string{"--as", label}, cmd...)...)["tasks"])[0])
			next := v["next"].(string)
			if v["blocker"] == nil || v["ready_for_review"] == true || strings.Contains(next, "start 1") {
				t.Fatalf("question should prevent starting: %s", next)
			}
			for _, hint := range []string{"Which color?", "atc --as " + label + " inbox", "authorized", "atc --as " + label + " task answer 1"} {
				if !strings.Contains(next, hint) {
					t.Errorf("missing %q in %s", hint, next)
				}
			}
		}
	}
	d.expect(coordination, "--as", "Artist", "start", "1")
	d.ok("--as", "Artist", "task", "answer", "1", "Lagoon")
	v := obj(list(d.ok("--as", "Artist", "next", "--mine")["tasks"])[0])
	if v["blocker"] != nil || v["next"] != "atc --as Artist start 1" {
		t.Fatal(v)
	}
	d.ok("--as", "Artist", "start", "1")
}
