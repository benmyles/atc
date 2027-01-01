package atc

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPartialCleanupIdentifiesRetainedWriter(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	first := requestID(d.ok("check", "lint", "--workspace", "--wait"))
	d.ok("run")
	path := filepath.Join(d.state, "verification.json")
	var registry M
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &registry); err != nil {
		t.Fatal(err)
	}
	slot := obj(list(registry["slots"])[0])
	slot["writer"] = strings.Repeat("a", 32)
	if err := os.WriteFile(path, []byte(encode(registry)), 0600); err != nil {
		t.Fatal(err)
	}
	if fail := d.expect(prerequisite, "clean"); !strings.Contains(encode(fail), "writer") {
		t.Fatal(fail)
	}
	slot["phase"] = "busy"
	if err := os.WriteFile(path, []byte(encode(registry)), 0600); err != nil {
		t.Fatal(err)
	}
	second := requestID(d.ok("check", "lint", "--workspace", "--wait"))
	d.ok("run")
	for _, removed := range []float64{1, 0} {
		r := d.invoke(nil, "clean")
		if r.err != nil || r.code != coordination || encode(r.data["quarantined_slots"]) != "[1]" || r.data["cleaned_slots"] != removed || !strings.Contains(string(r.output), "writer") {
			t.Fatalf("expected explicit partial cleanup, got exit %d %s", r.code, r.output)
		}
	}
	if _, err := os.Stat(filepath.Join(d.state, "verification", "1", "auth")); err != nil {
		t.Fatal("uncertain writer lost", err)
	}
	if _, err := os.Stat(filepath.Join(d.state, "verification", "2")); !os.IsNotExist(err) {
		t.Fatal("known idle slot retained", err)
	}
	for _, id := range []string{first, second} {
		if d.ok("receipt", id)["applicable"] != true {
			t.Fatal("lost receipt", id)
		}
		d.ok("logs", id)
	}
}

func TestCleanRespectsVerificationWriter(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "reviewed\n")
	req := requestID(d.ok("check", "all", "--task", "1", "--wait"))
	d.ok("run")
	guard, err := acquire(filepath.Join(d.state, "verification.lock"), false)
	if err != nil {
		t.Fatal(err)
	}
	blocked := d.invoke(nil, "clean")
	guard.close()
	if blocked.err != nil || blocked.code != coordination {
		t.Errorf("active writer should be a conflict: %s", blocked.output)
	}
	if _, err = os.Stat(filepath.Join(d.state, "verification", "1", "auth")); err != nil {
		t.Fatal(err)
	}
	d.ok("clean")
	d.ok("clean")
	if _, err = os.Lstat(filepath.Join(d.state, "verification", "1")); !os.IsNotExist(err) {
		t.Fatalf("slot still present: %v", err)
	}
	if d.ok("receipt", req)["applicable"] != true || d.get("auth") != "reviewed\n" {
		t.Fatal("clean discarded durable state")
	}
	d.ok("logs", req)
	d.ok("check", "all", "--task", "1", "--wait")
}

func TestTransactionalUpgrade(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "first")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE observations DROP COLUMN review; DROP INDEX task_evidence; DROP INDEX export_evidence; PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	d.expect(prerequisite, "status")
	d.crash("migrate", "upgrade")
	d.expect(prerequisite, "status")
	if m := d.ok("upgrade"); m["previous"] != float64(1) || m["schema"] != float64(schemaVersion) {
		t.Fatal(m)
	}
	if m := d.ok("upgrade"); m["previous"] != float64(schemaVersion) {
		t.Fatal(m)
	}
	d.assertGen(1)
	d.ok("show", "1.1")
}

func TestSchemaTwoDraftUpgrade(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "worker", "--owner", "A", "--collaborator", "B")
	d.ok("--as", "A", "start", "1")
	d.ok("--as", "B", "start", "1")
	d.ok("--as", "A", "claim", "auth", "new")
	d.put("auth", "legacy draft\n")
	d.put("new", "reclaimed draft\n")
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "claim", "new")
	d.ok("--as", "B", "read", "auth")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`ALTER TABLE observations DROP COLUMN review;
		UPDATE workspace SET state=json_remove(state, '$.draft_origins', '$.drafts.auth.generation');
		PRAGMA user_version=2`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	d.expect(prerequisite, "status")
	d.crash("migrate", "upgrade")
	d.expect(prerequisite, "status")
	if got := d.ok("upgrade"); got["previous"] != float64(2) || got["schema"] != float64(schemaVersion) {
		t.Fatal(got)
	}
	d.expect(coordination, "--as", "B", "claim", "--review", "auth")
	d.ok("--as", "B", "read", "auth")
	d.ok("--as", "B", "claim", "--review", "auth")
	d.start("W3", 2)
	d.ok("--as", "W3", "claim", "other")
	if err := os.Rename(filepath.Join(d.root, "new"), filepath.Join(d.root, "other")); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "--as", "W3", "checkpoint", "other", "--preview")
	d.assertGen(0)
}

func TestLinkedWorkersRejectCrossedSessionsAndPlans(t *testing.T) {
	main := newLab(t, "[checks.all]\ncommand = [\"cat\", \"auth\"]\n")
	linked := *main
	linked.root = filepath.Join(main.base, "second checkout")
	main.git("worktree", "add", "-q", "--detach", linked.root, "HEAD")
	workers := []*lab{main, &linked}
	text := []string{"primary\n", "secondary\n"}
	var sessions, plans, indexes [2]string
	index := func(d *lab) string {
		t.Helper()
		path := d.git("rev-parse", "--path-format=absolute", "--git-path", "index")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	refs := main.git("show-ref")
	for i, d := range workers {
		d.put("human", "staged "+text[i])
		d.git("add", "human")
		d.put("human", "unstaged "+text[i])
		indexes[i] = index(d)
		d.init()
		d.start("W", 1)
		sessions[i] = d.ok("--as", "W", "start", "1")["session"].(string)
		d.ok("--as", "W", "claim", "auth")
		d.put("auth", text[i])
		plans[i] = d.ok("--as", "W", "checkpoint", "auth", "--preview")["plan"].(string)
	}
	if main.state == linked.state || sessions[0] == sessions[1] || plans[0] == plans[1] {
		t.Fatal("linked worktrees shared state, session or plan")
	}
	save := func(plan string) []string {
		return []string{"--as", "W", "checkpoint", "auth", "-m", "save", "--request-id", "same-id", "--apply", plan}
	}
	for i, d := range workers {
		d.expect(coordination, "--as", "W", "--session", sessions[1-i], "status", "--mine")
		d.expect(coordination, save(plans[1-i])...)
		d.assertGen(0)
	}
	// Reuse worker, task, path and request ID in both checkouts.
	var group sync.WaitGroup
	var saved [2]response
	for i, d := range workers {
		group.Go(func() { saved[i] = d.invoke(nil, save(plans[i])...) })
	}
	group.Wait()
	for i, d := range workers {
		r := saved[i]
		if r.err != nil || r.code != 0 || encode(r.data) != encode(d.ok(save(plans[i])...)) {
			t.Fatalf("checkout %d, save or replay failed: %v %s", i, r.err, r.output)
		}
		d.assertGen(1)
		checked := d.ok("check", "all", "--task", "1", "--wait")
		if obj(receiptOf(checked)["input"])["commit"] != r.data["commit"] || d.ok("logs", requestID(checked))["log"] != text[i] {
			t.Fatalf("checkout %d received another worker's result", i)
		}
		if index(d) != indexes[i] || d.git("show-ref") != refs || d.get("human") != "unstaged "+text[i] || d.get("auth") != text[i] {
			t.Fatalf("checkout %d changed live Git state or file contents", i)
		}
	}
}

func TestGitRedirectsLinkedCheckoutAndReusedPath(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	primary := d.root
	linked := filepath.Join(d.base, "linked")
	d.git("worktree", "add", "--quiet", "--detach", linked, "HEAD")
	d.root = linked
	before := d.get(".git")
	extra := []string{"GIT_DIR=/not/git", "GIT_INDEX_FILE=/not/index", "GIT_WORK_TREE=/not/work", "GIT_ALTERNATE_OBJECT_DIRECTORIES=/not/objects"}
	resp := d.invoke(extra, "init")
	if resp.code != 0 || resp.err != nil {
		t.Fatal(string(resp.output))
	}
	if resp.data["state"] == d.state || d.get(".git") != before {
		t.Fatal("worktree isolation lost")
	}
	d.start("W", 1)
	d.commit("W", "auth", "in linked\n")
	d.root = primary
	if d.get("auth") != "old\n" {
		t.Fatal("linked edit leaked")
	}
	d.assertGen(0)
	if err := os.Rename(primary, primary+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(primary, 0700); err != nil {
		t.Fatal(err)
	}
	d.git("init", "-q", "-b", "main")
	d.put("README", "replacement")
	d.git("add", "--", ".")
	d.git("commit", "-qm", "replacement")
	d.expect(coordination, "init")
	d.expect(coordination, "status")
	d.expect(prerequisite, "doctor")
}
func TestTrustConfigurationAndUnsupportedSetup(t *testing.T) {
	d := newLab(t, policy)
	d.ok("init")
	d.expect(prerequisite, "quick")
	d.expect(prerequisite, "check", "all", "--wait")
	hash := d.ok("doctor")["config_digest"].(string)
	d.ok("trust", "--digest", hash)
	d.ok("quick")
	if r := d.invoke([]string{"PATH=/empty"}, "doctor"); r.code != prerequisite || r.err != nil {
		t.Fatal(r)
	}
	if r := d.invoke([]string{"ATC_STATE_DIR=" + filepath.Join(d.root, "unsafe")}, "init"); r.code != usage || r.err != nil {
		t.Fatal(r)
	}
	if r := d.invoke([]string{"ATC_STATE_DIR=relative"}, "init"); r.code != usage || r.err != nil {
		t.Fatal(r)
	}
}
func FuzzCLIArgs(f *testing.F) {
	f.Add("checkpoint", "--preview", "file")
	f.Add("check", "--task", "4")
	f.Add("claim", "--", "-")
	f.Fuzz(func(t *testing.T, cmd, k, v string) {
		o, err := parse([]string{cmd, k, v})
		if err != nil {
			return
		}
		if _, ok := flags[o.cmd]; !ok {
			t.Fatalf("unknown command accepted %q", o.cmd)
		}
		if o.has("request-id") && o.get("request-id") == "init" {
			t.Fatal("reserved key accepted")
		}
		if o.has("apply") && o.get("apply") == "" {
			t.Fatal("empty plan")
		}
	})
}
