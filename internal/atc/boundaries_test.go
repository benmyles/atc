package atc

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMovedBytesOverExistingDestination(t *testing.T) {
	for _, source := range []string{"auth", "external"} {
		for _, selected := range []string{"other", source} {
			if source == "external" && selected == "external" {
				continue
			}
			t.Run(source+"-select-"+selected, func(t *testing.T) {
				d := newLab(t, policy)
				d.put("external", "human draft\n")
				d.init()
				d.start("W1", 1)
				d.commit("W1", "auth", "only task one\n")
				d.start("W2", 2)
				actor := "W2"
				if selected == source {
					actor = "W1"
				}
				d.ok("--as", actor, "claim", selected)
				moved := d.get(source)
				if err := os.Rename(filepath.Join(d.root, source), filepath.Join(d.root, "other")); err != nil {
					t.Fatal(err)
				}
				for _, mode := range [][]string{{"--preview"}, {"-m", "incomplete selection"}} {
					m := d.expect(coordination, append([]string{"--as", actor, "checkpoint", selected}, mode...)...)
					if !strings.Contains(encode(m), "rename") {
						t.Fatal(m)
					}
				}
				d.assertGen(1)
				if d.get("other") != moved {
					t.Fatal("rejection changed the live file")
				}
			})
		}
	}
}

func TestMoveAfterPreviewAndDuringRecovery(t *testing.T) {
	for _, crash := range []bool{false, true} {
		d := newLab(t, policy)
		d.init()
		d.start("W1", 1)
		d.commit("W1", "auth", "only task one\n")
		d.start("W2", 2)
		d.ok("--as", "W2", "claim", "other")
		d.put("other", d.get("auth"))
		preview := d.invoke(nil, "--as", "W2", "checkpoint", "other", "--preview")
		if preview.code != 0 || preview.err != nil {
			t.Fatal(string(preview.output), preview.err)
		}
		args := []string{"--as", "W2", "checkpoint", "other", "-m", "work", "--apply", savePreview(t, preview.output)}
		if crash {
			d.crash("history-pinned", args...)
		}
		if err := os.Remove(filepath.Join(d.root, "auth")); err != nil {
			t.Fatal(err)
		}
		if crash {
			review := d.ok("recover", "--preview")
			if !strings.Contains(encode(review["review"]), "rename") {
				t.Fatal(review)
			}
			if m := d.ok("recover", "--apply", review["plan"].(string)); m["aborted"] == nil {
				t.Fatal(m)
			}
		} else {
			if m := d.expect(coordination, args...); !strings.Contains(encode(m), "rename") {
				t.Fatal(m)
			}
		}
		d.assertGen(1)
		if d.get("other") != "only task one\n" {
			t.Fatal("unsaved bytes were lost")
		}
	}
}

func TestCompleteReplacementAndUnrelatedEdits(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "auth", "other")
	if err := os.Rename(filepath.Join(d.root, "auth"), filepath.Join(d.root, "other")); err != nil {
		t.Fatal(err)
	}
	d.apply("--as", "W", "checkpoint", "auth", "other", "-m", "both paths")
	d.ok("--as", "W", "claim", "dashboard")
	d.put("dashboard", "new behavior\n")
	if err := os.Remove(filepath.Join(d.root, "human")); err != nil {
		t.Fatal(err)
	}
	d.apply("--as", "W", "checkpoint", "dashboard", "-m", "independent edit")
	d.assertGen(2)
}

func TestMoveFromDraftOverExistingPath(t *testing.T) {
	for _, source := range []string{"auth", "new-source"} {
		t.Run(source, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("W1", 1)
			d.ok("--as", "W1", "claim", source)
			d.put(source, "uncheckpointed W1 work\n")
			d.ok("--as", "W1", "release", source)
			d.start("W2", 2)
			d.ok("--as", "W2", "claim", "other")
			if err := os.Rename(filepath.Join(d.root, source), filepath.Join(d.root, "other")); err != nil {
				t.Fatal(err)
			}
			d.expect(coordination, "--as", "W2", "checkpoint", "other", "--preview")
			d.assertGen(0)
			if d.get("other") != "uncheckpointed W1 work\n" {
				t.Fatal("draft lost")
			}
		})
	}
}

func TestRecoveryApprovalCheckoutAndJobBinding(t *testing.T) {
	a, b := newLab(t, policy), newLab(t, policy)
	a.init()
	b.init()
	preview := a.invoke(nil, "recover", "--preview")
	if preview.code != 0 || preview.err != nil {
		t.Fatal(preview)
	}
	if b.ok("recover", "--preview")["plan"] == preview.data["plan"] {
		t.Fatal("approval reusable in another checkout")
	}
	b.expect(coordination, "recover", "--apply", savePreview(t, preview.output))
	b.expect(coordination, "recover", "--apply", preview.data["plan"].(string))
	db, err := sql.Open("sqlite3", filepath.Join(a.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	input := M{"commit": a.ok("status")["integration"], "selector": "workspace", "recipe": M{"profile": "all"}}
	if _, err := db.Exec("INSERT INTO jobs(key,input,status,submitted,priority) VALUES(?,?,'queued',1,0)", digest(input), encode(input)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO requests(job,worker,submitted) VALUES(1,'test',1)"); err != nil {
		t.Fatal(err)
	}
	first := a.ok("recover", "--preview")
	input["recipe"] = M{"profile": "lint"}
	if _, err := db.Exec("UPDATE jobs SET input=?,key=?", encode(input), digest(input)); err != nil {
		t.Fatal(err)
	}
	changed := a.ok("recover", "--preview")
	if first["plan"] == changed["plan"] {
		t.Fatal("changed input, same number of jobs")
	}
	a.expect(coordination, "recover", "--apply", first["plan"].(string))
	if _, err := db.Exec("BEGIN; PRAGMA defer_foreign_keys=ON; UPDATE jobs SET id=2; UPDATE requests SET job=2; COMMIT"); err != nil {
		t.Fatal(err)
	}
	last := a.ok("recover", "--preview")
	if last["plan"] == changed["plan"] {
		t.Fatal("unreviewed replacement job")
	}
	if _, err := db.Exec("UPDATE jobs SET status='running', attempts=1"); err != nil {
		t.Fatal(err)
	}
	dispatch := a.ok("recover", "--preview")
	if _, err := db.Exec("UPDATE jobs SET result=?", encode(M{"phase": "executing"})); err != nil {
		t.Fatal(err)
	}
	if other := a.ok("recover", "--preview"); other["plan"] == dispatch["plan"] {
		t.Fatal("execution dispatch did not invalidate an undispatched recovery preview")
	}
	a.expect(coordination, "recover", "--apply", dispatch["plan"].(string))
}

func TestReplacedSessionCannotOperateOnNewBinding(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	old := d.ok("--as", "W1", "start", "1")["session"].(string)
	current := d.ok("--as", "W1", "start", "1", "--new")["session"].(string)
	if old == current {
		t.Fatal("session not replaced")
	}
	d.ok("task", "ask", "1", "Can this change go ahead?")
	for _, args := range [][]string{{"task", "answer", "1", "yes"}, {"task", "note", "1", "stale"}, {"status", "--mine"}, {"next", "--mine"}, {"diff", "--mine"}, {"inbox"}, {"task", "assign", "1", "--to", "other"}} {
		m := d.expect(coordination, append([]string{"--as", "W1", "--session", old}, args...)...)
		if strings.Contains(encode(m), current) {
			t.Fatal("leaked replacement token")
		}
	}
	d.expect(coordination, "--as", "W1", "--session", current, "claim", "auth")
	d.ok("--as", "W1", "--session", current, "task", "answer", "1", "yes")
	d.ok("--as", "W1", "--session", current, "claim", "auth")
}

func TestAdviceHonorsWorkerAndProfile(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	d.ok("task", "add", "peer", "--owner", "W2")
	verify := func() {
		t.Helper()
		view := obj(list(d.ok("--as", "W1", "explain", "2")["tasks"])[0])
		msg := view["next"].(string)
		if strings.Contains(msg, "--as W2") || strings.Contains(msg, "reclaim") || !strings.Contains(msg, "--to W2") {
			t.Fatal(msg)
		}
	}
	verify()
	d.ok("--as", "W2", "start", "2")
	verify()
	d.ok("--as", "W2", "claim", "other")
	d.put("other", "owned by W2\n")
	verify()
	d.ok("--as", "W2", "release")
	verify()
	msg := d.expect(coordination, "--as", "W1", "checkpoint", "other", "-m", "mistake")
	if strings.Contains(encode(msg), "reclaim") || !strings.Contains(encode(msg), "--to W2") {
		t.Fatal(msg)
	}
	d.expect(usage, "diff", "--live")
	if got := list(d.ok("--as", "W1", "next", "--mine")["tasks"]); len(got) != 1 {
		t.Fatal(got)
	}
	d.expect(usage, "task", "add", "invalid", "--check", "unit/web")
	d.ok("task", "add", "valid", "--owner", "W3", "--check", "smoke.unit")
	d.ok("--as", "W3", "start", "3")
	d.commit("W3", "auth", "checked\n")
	next := obj(list(d.ok("explain", "3")["tasks"])[0])["next"].(string)
	if !strings.Contains(next, `[checks."smoke.unit"]`) {
		t.Fatal(next)
	}
}
