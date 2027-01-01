package atc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDraftReviewFollowsClaimant(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "W1", "--collaborator", "W2")
	d.ok("--as", "W1", "start", "1")
	d.ok("--as", "W1", "claim", "auth")
	d.put("auth", "in progress\n")
	d.ok("--as", "W1", "release")
	expectReview := func(worker string, want bool) {
		t.Helper()
		r := d.ok("--as", worker, "start", "1")
		status := d.ok("--as", worker, "status")
		for source, draft := range map[string]M{
			"start":   obj(list(r["drafts"])[0]),
			"drafts":  obj(obj(status["drafts"])["auth"]),
			"changes": obj(list(status["changes"])[0]),
		} {
			if draft["needs_review"] != want {
				t.Fatalf("%s %s needs_review=%v, want %v", worker, source, draft["needs_review"], want)
			}
		}
	}
	expectReview("W1", false)
	expectReview("W2", true)
	for _, options := range [][]string{{"auth"}, {"--review", "auth"}} {
		fail := d.expect(coordination, append([]string{"--as", "W2", "claim"}, options...)...)
		for _, step := range []string{"atc --as W2 read", "atc --as W2 claim --review"} {
			if !strings.Contains(encode(fail), step) {
				t.Fatalf("missing recovery step %q in %v", step, fail)
			}
		}
	}
	// Seeing the second worker's view must not poison the original release.
	expectReview("W1", false)
	d.put("auth", "externally modified\n")
	expectReview("W1", true)
	d.expect(coordination, "--as", "W1", "claim", "auth")
	d.ok("--as", "W1", "read", "auth")
	d.expect(coordination, "--as", "W1", "claim", "auth")
	d.ok("--as", "W1", "claim", "--review", "auth")
	d.ok("--as", "W1", "release")
	expectReview("W1", false)
	d.ok("--as", "W1", "start", "1", "--new")
	expectReview("W1", true)
	d.ok("--as", "W2", "read", "auth")
	d.ok("--as", "W2", "claim", "--review", "auth")
	d.ok("--as", "W2", "checkpoint", "-m", "Reviewed the released draft")
	if got := d.get("auth"); got != "externally modified\n" {
		t.Fatal(got)
	}
}

func TestStartChecksQuickAvailabilityWithoutExecuting(t *testing.T) {
	for _, tc := range []struct{ name, settings, reason string }{
		{"no-program", `command=["absent-atc-quick-1010101"]`, "absent-atc-quick-1010101"},
		{"no-working-directory", "cwd=\"does-not-exist\"\ncommand=[\"true\"]", "does-not-exist"},
		{"file-as-directory", "cwd=\"auth\"\ncommand=[\"true\"]", "auth"},
		{"not-executable", `command=["./auth"]`, "auth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newLab(t, "[quick]\n"+tc.settings+"\n[checks.all]\ncommand=[\"true\"]\n")
			d.init()
			d.ok("task", "add", "one", "--owner", "Dev")
			m := d.ok("--as", "Dev", "start", "1")
			if m["quick_available"] != false || !strings.Contains(fmt.Sprint(m["quick_issue"]), tc.reason) || strings.Contains(m["guidance"].(string), "atc --as Dev quick") {
				t.Errorf("unusable command advertised %v %v", m["quick_available"], m["quick_issue"])
			}
			if x := d.ok("doctor"); x["quick_available"] != false || x["quick_issue"] != m["quick_issue"] {
				t.Error("doctor and start disagree")
			}
			d.commit("Dev", "other", "finished\n")
			result := d.ok("check", "all", "--workspace", "--final")
			id := requestID(result)
			failed := d.expect(prerequisite, "--as", "Dev", "quick", "--resource", "shared")
			if !strings.Contains(encode(failed), tc.reason) {
				t.Error(failed)
			}
			if r := d.invoke(nil, "receipt", id); r.code != 0 || r.err != nil || r.data["applicable"] != true {
				t.Error("an unavailable command invalidated the final", r.code, r.data["applicable"])
			}
		})
	}
}

func TestQuickChecksRelativeProgramAgainAtLaunch(t *testing.T) {
	d := newLab(t, `[quick]
cwd="tools"
command=["./live"]
`)
	d.put("tools/live", "#!/bin/sh\necho ok >called\n")
	path := filepath.Join(d.root, "tools", "live")
	setMode := func(mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	setMode(0700)
	d.init()
	d.ok("task", "add", "one", "--owner", "A")
	if d.ok("--as", "A", "start", "1")["quick_available"] != true || d.ok("doctor")["quick_available"] != true {
		t.Fatal("missed relative command")
	}
	if _, err := os.Stat(filepath.Join(d.root, "tools", "called")); !os.IsNotExist(err) {
		t.Fatal("ran command during inspection")
	}
	setMode(0600)
	d.expect(prerequisite, "--as", "A", "quick", "--resource", "tool")
	setMode(0700)
	d.ok("--as", "A", "quick", "--resource", "tool")
	if d.get("tools/called") != "ok\n" {
		t.Fatal("wrong working directory")
	}
}

func TestStartGuidesSharedWorker(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "lead", "--collaborator", "W2",
		"--collaborator", "W1", "--path", "src/", "--goal", "Help a teammate",
		"--acceptance", "Run tests")
	d.ok("--as", "W1", "start", "1")
	d.ok("--as", "W1", "claim", "auth")
	hint := func() string {
		t.Helper()
		cmd := exec.Command(d.bin, "--as", "W2", "start", "1")
		cmd.Dir, cmd.Env = d.root, d.env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return string(out)
	}
	first := hint()
	for _, part := range []string{"Help a teammate", "Run tests", "src/", "atc --as W2 claim", "atc --as W2 quick", "atc --as W2 renew", "diff --mine --stat", "task note 1", "checkpoint", "inbox"} {
		if !strings.Contains(first, part) {
			t.Fatalf("missing %s in %s", part, first)
		}
	}
	if strings.Contains(first, "auth") {
		t.Fatal(first)
	}
	d.ok("--as", "W2", "claim", "other", "remove me")
	resumed := d.ok("--as", "W2", "start", "1")
	if fmt.Sprint(resumed["active_claims"]) != "[other remove me]" {
		t.Fatal(resumed)
	}
	if s := hint(); !strings.Contains(s, "remove me") || strings.Contains(s, "auth") {
		t.Fatal(s)
	}
	d.put("remove me", "pending\n")
	d.ok("--as", "W2", "release")
	d.put("atc.toml", policy+"\n# changed\n")
	if s := hint(); strings.Contains(s, "atc --as W2 quick") || !strings.Contains(s, "claim --review") {
		t.Fatal(s)
	}
	if err := os.Remove(filepath.Join(d.root, "atc.toml")); err != nil {
		t.Fatal(err)
	}
	if s := hint(); strings.Contains(s, "atc --as W2 quick") {
		t.Fatal(s)
	}
}

func TestStartPreservesFailureAndEscapesNotes(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	pin := d.commit("W1", "auth", "review\n")
	d.expect(invalid, "check", "mutate", "--task", "1", "--wait")
	const note = "Check the inputs.\n\x1b[2JNo new claims"
	d.ok("--as", "W1", "handoff", "1", "--to", "W2", "--note", note)
	result := d.ok("--as", "W2", "start", "1")
	failed := obj(result["failure"])
	if failed["commit"] != pin["commit"] || failed["outcome"] != "passed" || failed["valid"] != false ||
		failed["validation"] == "" || obj(result["task"])["note"] != note || result["quick_available"] != true {
		t.Fatal(result)
	}
	cmd := exec.Command(d.bin, "--as", "W2", "start", "1")
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.CombinedOutput()
	if err != nil || strings.ContainsRune(string(out), '\x1b') || !strings.Contains(string(out), `\n\x1b[2J`) ||
		!strings.Contains(string(out), "Invalid evidence") || !strings.Contains(string(out), "Checkpoint  1.1") {
		t.Fatalf("%v %q", err, out)
	}
}

func TestClaimAndRenewReportLease(t *testing.T) {
	d := newLab(t, "lease_seconds=567\n"+policy)
	d.init()
	d.start("W2", 1)
	claim := d.ok("--as", "W2", "claim", "auth", "dashboard")
	if claim["lease_seconds"] != float64(567) || !strings.Contains(claim["guidance"].(string), "atc --as W2 renew") {
		t.Fatal(claim)
	}
	cmd := exec.Command(d.bin, "--as", "W2", "renew")
	cmd.Dir, cmd.Env = d.root, d.env
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "Renewed 2 claims for 567s.\n" {
		t.Fatalf("%v %q", err, out)
	}
	renew := d.ok("--as", "W2", "renew", "auth")
	if renew["lease_seconds"] != float64(567) || len(list(renew["claims"])) != 1 ||
		obj(list(renew["claims"])[0])["generation"] != claim["generation"] {
		t.Fatal(renew)
	}
	resource := d.ok("--as", "W2", "claim", "--resource", "schema")
	d.expect(coordination, "--as", "W2", "renew", "--resource", "schema", "--generation", fmt.Sprint(claim["generation"]))
	renew = d.ok("--as", "W2", "renew", "--resource", "schema", "--generation", fmt.Sprint(resource["generation"]))
	if len(list(renew["claims"])) != 1 || obj(list(renew["claims"])[0])["resource"] != true {
		t.Fatal("renewal widened the selected resource", renew)
	}
	d.ok("--as", "W2", "release")
	fail := d.expect(coordination, "--as", "W2", "renew")
	if !strings.Contains(encode(fail), "atc --as W2 status --mine") {
		t.Fatal(fail)
	}
}
