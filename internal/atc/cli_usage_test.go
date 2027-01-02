package atc

import (
	"strings"
	"testing"
)

// Exercise rejected calls and their corrected forms through the CLI. An
// ambiguous task or file selection must never fall back to a default.
func TestWorkerSyntaxRecovery(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Dev", 1)
	reject := func(args []string, hints ...string) {
		t.Helper()
		r := d.expect(usage, append([]string{"--as", "Dev"}, args...)...)
		msg := obj(r["error"])["message"].(string)
		for _, hint := range hints {
			if !strings.Contains(msg, hint) {
				t.Errorf("%q missing %q in %q", args, hint, msg)
			}
		}
	}
	reject([]string{"start", "design"}, "atc --as Dev next --mine", "atc --as Dev start TASK")
	reject([]string{"read", "auth", "dashboard"}, "one file", "atc --as Dev read FILE", "claim FILE...", "--review")
	for _, path := range []string{"auth", "dashboard"} {
		if got := d.ok("--as", "Dev", "read", path); got["content"] != d.get(path) {
			t.Fatal(got)
		}
	}
	reject([]string{"claim", "--path", "auth"}, "claim", "FILE...", "atc help claim")
	d.ok("--as", "Dev", "claim", "auth", "dashboard")
	d.put("auth", "reviewed change\n")
	d.put("dashboard", "exit 0\n# change\n")
	d.ok("--as", "Dev", "diff", "--mine")
	reject([]string{"checkpoint", "--prevew", "-m", "change"}, "--preview", "atc help checkpoint")
	reject([]string{"checkpoint", "-m"}, "-m MESSAGE")
	d.assertGen(0)
	d.ok("--as", "Dev", "checkpoint", "-m", "change")

	reject([]string{"history", "1"}, "history [--task ID]", "atc help history")
	d.ok("history", "--task", "1")
	reject([]string{"status", "--task", "1"}, "explain ID")
	reject([]string{"task", "show", "1"}, "atc --as Dev explain ID")
	reject([]string{"task", "add", "two", "words"}, "Quote", "atc help task add")
	reject([]string{"help", "task", "show"}, "atc help explain")
	reject([]string{"task", "list", "--mine"}, "atc --as Dev status --mine")
	reject([]string{"help", "task", "done"}, "atc help done")
	d.ok("help", "explain")
	d.ok("--as", "Dev", "explain", "1")
	d.ok("help", "done")
	for _, args := range [][]string{
		{"check", "all", "--task"}, {"check", "all", "--task", "--wait"},
		{"check", "all", "--task="}, {"check", "all", "--task", "1.1"},
	} {
		reject(args, "--task ID", "atc task list")
	}
	if jobs := list(d.ok("jobs")["jobs"]); len(jobs) != 0 {
		t.Fatal("invalid check queued work", jobs)
	}
	d.ok("check", "all", "--task", "1", "--wait")
	for _, args := range [][]string{{"done", "1"}, {"done", "--task", "1"}, {"task", "done", "1"}} {
		reject(args, "active task", "atc --as Dev status --mine", "atc --as Dev done")
	}
	if task := obj(obj(d.ok("task", "list")["tasks"])["1"]); task["done"] == true {
		t.Fatal("invalid done marked the active task complete", task)
	}
	d.ok("--as", "Dev", "status", "--mine")
	if got := d.ok("--as", "Dev", "done"); got["id"] != float64(1) {
		t.Fatal(got)
	}
}

func TestHostSyntaxKeepsProjectScope(t *testing.T) {
	// Inspect the diagnostic without invoking any installer. Dropping the
	// host from the legacy spelling would change the user's installation.
	for cmd, action := range map[string]string{"install": "add", "uninstall": "remove"} {
		o, err := parse([]string{cmd, "codex", "claude"})
		if err == nil {
			err = o.count(0, 1)
		}
		if exit(err) != usage || !strings.Contains(err.Error(), "atc "+action+" HOST") || strings.Contains(err.Error(), "atc "+cmd) {
			t.Fatalf("%s misdirected project recovery: %v", cmd, err)
		}
	}
}

func TestOptionsBeforeCommandAndTaskAction(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for _, args := range [][]string{
		{"--to", "Dev", "task", "add", "mistake"},
		{"task", "--to", "Dev", "add", "mistake"},
		{"--owner", "Dev", "task", "list"},
		{"task", "--owner", "Dev", "list"},
	} {
		d.expect(usage, args...)
	}
	if m := d.ok("task", "--owner", "Dev", "add", "work", "--help"); m["topic"] != "task add" {
		t.Fatal(m)
	}
	if got := d.ok("--owner", "Dev", "task", "add", "two words"); got["id"] != float64(1) {
		t.Fatal(got)
	}
	d.ok("--as", "Dev", "start", "1")
	d.ok("--as", "Dev", "claim", "auth")
	d.put("auth", "reviewed\n")
	d.ok("--as", "Dev", "diff", "--mine")
	if got := d.ok("--preview", "-m", "work", "--as", "Dev", "checkpoint"); got["plan"] == nil {
		t.Fatal(got)
	}
	d.expect(usage, "--preview", "--apply", "@/missing", "--as", "Dev", "checkpoint", "-m", "work")
	d.expect(usage, "--as", "Dev", "-m", "-preview", "checkpoint")
	err := d.expect(usage, "--as", "Dev", "checkpoint", "--message", "-preview")
	if !strings.Contains(encode(err), "--preview") || !strings.Contains(encode(err), "--message=VALUE") {
		t.Fatal(err)
	}
	d.assertGen(0)
	d.ok("--as", "Dev", "checkpoint", "--message=-preview")
	d.assertGen(1)
}

func TestReadHelpHandoffExample(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Original", 1)
	const a, b = "src/main.go", "src/main_test.go"
	d.ok("--as", "Original", "claim", a, b)
	d.put(a, "first draft\n")
	d.put(b, "second draft\n")
	d.ok("--as", "Original", "release")
	d.ok("--as", "Original", "handoff", "1", "--to", "W1")
	d.ok("--as", "W1", "start", "1")
	d.expect(usage, "--as", "W1", "read", a, b)
	d.expect(coordination, "--as", "W1", "claim", "--review", a, b)

	// Execute the three simple command lines printed by help without a shell.
	text := d.ok("help", "read")["help"].(string)
	steps := 0
	for line := range strings.SplitSeq(text, "\n") {
		args, ok := strings.CutPrefix(line, "  atc ")
		if !ok {
			continue
		}
		d.ok(strings.Fields(args)...)
		steps++
		if steps == 1 {
			d.expect(coordination, "--as", "W1", "claim", "--review", a, b)
			if got := d.ok("--as", "W1", "status", "--mine"); len(obj(got["claims"])) != 0 {
				t.Fatal("partial review reserved files", got)
			}
		}
	}
	if got := d.ok("--as", "W1", "status", "--mine"); steps != 3 || len(obj(got["claims"])) != 2 {
		t.Fatal("help did not reclaim both drafts", text, got)
	}
}
