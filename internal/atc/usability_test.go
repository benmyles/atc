package atc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/benmyles/atc/skills"
)

func TestSkillHelpAndLocalConflict(t *testing.T) {
	d := newLab(t, policy)
	empty := t.TempDir()
	for _, role := range []string{"setup", "lead", "worker"} {
		name := "atc-" + role + "/SKILL.md"
		want, err := skills.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(d.bin, "help", role)
		cmd.Dir, cmd.Env = empty, d.env
		out, err := cmd.Output()
		if err != nil || string(out) != string(want) {
			t.Fatalf("cannot inspect bundled %s without installing: %v", role, err)
		}
		if m := d.ok("help", role); m["help"] != string(want) || m["topic"] != role {
			t.Fatal("wrong bundled guide", role)
		}
		if role == "setup" {
			continue // The personal setup guide isn't a project role.
		}
		file := filepath.Join(".agents/skills", name)
		const edited = "personal directions\n"
		d.put(file, edited)
		fail := d.expect(coordination, "install", "codex")
		if !strings.Contains(encode(fail), "atc help "+role) || d.get(file) != edited || strings.Contains(encode(fail), edited) {
			t.Fatal(fail)
		}
		if err := os.Remove(filepath.Join(d.root, file)); err != nil {
			t.Fatal(err)
		}
	}
	if files, err := os.ReadDir(empty); err != nil || len(files) != 0 {
		t.Fatal("help changed the working directory")
	}
	if _, err := os.Stat(filepath.Join(d.root, ".codex", "hooks.json")); !os.IsNotExist(err) {
		t.Fatal("installed hooks despite a skill conflict")
	}
}

func TestCommandAndArgumentBoundaries(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for _, args := range [][]string{
		{"version", "checkpoint"}, {"--version", "init"}, {"task", "add", "x", "--version"}, {"claim", "--version"},
		{"--version", "--version"}, {"", "task", "add", "accidental"},
		{"task", "add", "--", "bad\xff"}, {"claim", "--", "bad\xff"},
	} {
		r := d.invoke(nil, args...)
		if r.err != nil || r.code != usage {
			t.Errorf("want usage for %q, got %d %s", args, r.code, r.output)
		}
	}
	if got := d.ok("task", "list"); len(obj(got["tasks"])) != 0 {
		t.Errorf("unexpected tasks: %v", got)
	}
	for _, args := range [][]string{{"version"}, {"--version"}, {"--as", "worker", "--version"}} {
		if d.ok(args...)["binary_version"] != Version {
			t.Fatal(args)
		}
	}
	if o, err := parse([]string{"launch", "codex", "--", "--version", "\xff"}); err != nil || !slices.Equal(o.tail, []string{"--version", "\xff"}) {
		t.Fatal(o, err)
	}
	if name := obj(d.ok("task", "add", "--", "--version")["task"])["name"]; name != "--version" {
		t.Fatal(name)
	}
	// A path named --json after the separator never changes the output format.
	cmd := exec.Command(d.bin, "claim", "--missing", "--", "--json")
	cmd.Dir, cmd.Env = d.root, d.env
	if text, err := cmd.CombinedOutput(); err == nil || !strings.HasPrefix(string(text), "atc: ") {
		t.Errorf("literal argument affected error output: %s", text)
	}
}

// These are command interactions from isolated agent runs, with synthetic
// filenames and no transcript, project contents or account identifiers.
func TestUsageOptionsMatchParser(t *testing.T) {
	pattern := regexp.MustCompile(`--([a-z][a-z-]*)\b`)
	for topic, entry := range commandHelp {
		cmd, sub, _ := strings.Cut(topic, " ")
		allowed := strings.Fields(strings.ReplaceAll(flags[cmd], "=", ""))
		if cmd == "task" && sub != "" {
			allowed = strings.Fields(taskFlags[sub])
		}
		for _, match := range pattern.FindAllStringSubmatch(entry.usage, -1) {
			if !slices.Contains(allowed, match[1]) {
				t.Errorf("%s advertises unsupported %s", topic, match[0])
			}
		}
	}
}

func TestHelpTopicsBeforeDiscovery(t *testing.T) {
	for name := range flags {
		if name == "help" {
			continue
		}
		for _, args := range [][]string{{"help", name}, {name, "--help"}, {"--as", "W", name, "-h", "--json"}} {
			o, err := parse(args)
			if err != nil || o.cmd != "help" {
				t.Fatal(args, err)
			}
			m, err := command("/missing", o)
			if err != nil || m["topic"] != name || !strings.HasPrefix(m["usage"].(string), name) {
				t.Fatal(args, m, err)
			}
		}
	}
	for name := range taskFlags {
		for _, args := range [][]string{{"help", "task", name}, {"task", name, "--help"}} {
			o, err := parse(args)
			if err != nil {
				t.Fatal(err)
			}
			m, err := command("/missing", o)
			if err != nil || m["topic"] != "task "+name {
				t.Fatal(args, m, err)
			}
		}
	}
	for _, args := range [][]string{{"claim", "--", "-h"}, {"launch", "codex", "--", "--help"}, {"checkpoint", "--message=-h"}, {"task", "add", "help"}, {"claim", "--as", "help", "f"}} {
		o, err := parse(args)
		if err != nil || o.cmd == "help" {
			t.Fatal(args, o, err)
		}
	}
}

func TestHelpAndFlagErrorsNeverWrite(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "reviewed change\n")
	for _, args := range [][]string{{"checkpoint", "-m", "-h"}, {"checkpoint", "--preview", "--help"}, {"checkpoint", "--apply", "@/missing", "-h"}, {"checkpoint", "-m", "message", "--help"}, {"task", "assign", "1", "--to", "X", "--help"}} {
		got := d.ok(append([]string{"--as", "W"}, args...)...)
		if !strings.Contains(got["help"].(string), args[0]) {
			t.Fatal(args, got)
		}
	}
	for _, args := range [][]string{{"checkpoint", "-m", "-m"}, {"task", "assign", "1", "--owner", "A", "--to", "B"}, {"task", "assign", "1", "--to", "X", "--path", "auth"}, {"task", "add", "other", "--to", "W2"}, {"task", "list", "--owner", "W"}, {"task", "ask", "1", "question", "--to", "W2"}, {"board", "--watch", "--once"}} {
		o, err := parse(args)
		if exit(err) != usage {
			t.Fatalf("unsafe arguments %q accepted as %v with %v", args, o, err)
		}
	}
	d.assertGen(0)
	if m := d.ok("task", "list"); len(obj(m["tasks"])) != 1 || obj(obj(m["tasks"])["1"])["owner"] != "W" {
		t.Fatal(m)
	}
	d.ok("--as", "W", "checkpoint", "--message=-h")
	d.assertGen(1)
}

func TestDirectoryPlansWarnButNeverGrantClaims(t *testing.T) {
	d := newLab(t, policy)
	if err := os.Mkdir(filepath.Join(d.root, "port"), 0700); err != nil {
		t.Fatal(err)
	}
	d.init()
	m := d.ok("task", "add", "port", "--owner", "W1", "--path", "port", "--path", "future/")
	if fmt.Sprint(obj(m["task"])["expected_paths"]) != "[port/ future/]" {
		t.Fatal(m)
	}
	d.ok("--as", "W1", "start", "1")
	d.expect(usage, "--as", "W1", "claim", "port")
	d.start("W2", 2)
	d.ok("--as", "W2", "claim", "portal/main.go")
	warnings := func() string {
		t.Helper()
		v := obj(list(d.ok("explain", "1")["tasks"])[0])
		if v["blocker"] != nil || strings.Contains(v["next"].(string), "held by") {
			t.Fatal("a planning hint blocked independent work", v)
		}
		if v["path_warnings"] == nil {
			return ""
		}
		return encode(v["path_warnings"])
	}
	if b := warnings(); b != "" {
		t.Fatal(b)
	}
	d.ok("--as", "W2", "claim", "port/cmd/main.go")
	if b := warnings(); !strings.Contains(b, "port/cmd/main.go held by W2") {
		t.Fatal(b)
	}
	d.expect(coordination, "--as", "W1", "claim", "port/cmd/main.go")
	d.ok("--as", "W1", "claim", "port/other.go")
	d.ok("--as", "W2", "release", "port/cmd/main.go")
	if b := warnings(); b != "" {
		t.Fatal(b)
	}
	d.ok("--as", "W2", "claim", "future/thing")
	if b := warnings(); !strings.Contains(b, "future/thing") {
		t.Fatal(b)
	}
}

func TestScopedLiveDiffAndCheckpointGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.put("human", "untouched-human-edit\n")
	d.init()
	d.ok("task", "add", "shared", "--owner", "W1", "--collaborator", "W2")
	d.ok("--as", "W1", "start", "1")
	d.ok("--as", "W2", "start", "1")
	d.start("W3", 2)
	d.ok("--as", "W3", "claim", "other")
	d.put("other", "separate-task-only\n")
	d.ok("--as", "W2", "claim", "dashboard")
	d.put("dashboard", "worker-two-only\n")
	mine := func() string { return d.ok("--as", "W1", "diff", "--mine")["diff"].(string) }
	if diff := mine(); diff != "" {
		t.Fatal("empty worker selection included foreign bytes", diff)
	}
	msg := d.expect(prerequisite, "diff", "--task", "1")
	if !strings.Contains(encode(msg), "--task 1 --live") {
		t.Fatal(msg)
	}
	d.ok("--as", "W1", "claim", "auth", "remove me", "--resource", "build")
	d.put("auth", "worker-one-only\n")
	diff := mine()
	if !strings.Contains(diff, "worker-one-only") || strings.Contains(diff, "worker-two-only") || strings.Contains(diff, "human-edit") || strings.Contains(diff, "separate-task") {
		t.Fatal(diff)
	}
	d.expect(coordination, "--as", "W1", "diff", "--mine", "auth", "dashboard")
	d.expect(usage, "--as", "W1", "diff", "--mine", "--task", "1")
	d.expect(coordination, "--as", "W1", "--session", "old", "diff", "--mine")
	d.ok("--as", "W2", "release", "dashboard")
	if diff := d.ok("--as", "W2", "diff", "--mine")["diff"].(string); !strings.Contains(diff, "worker-two-only") {
		t.Fatal(diff)
	}
	task := d.ok("diff", "--task", "1", "--live")["diff"].(string)
	if !strings.Contains(task, "worker-one-only") || !strings.Contains(task, "worker-two-only") || strings.Contains(task, "human-edit") || strings.Contains(task, "separate-task") {
		t.Fatal(task)
	}
	status := d.ok("--as", "W1", "status", "--mine")
	view := obj(list(status["tasks"])[0])
	if slices.Contains(list(view["drafts"]), any("dashboard")) || len(obj(status["claims"])) != 3 || len(list(status["changes"])) != 1 {
		t.Fatal(status)
	}
	result := d.ok("--as", "W1", "checkpoint", "auth", "-m", "first")
	if fmt.Sprint(result["released"]) != "[auth]" || len(list(result["remaining_claims"])) != 2 || !strings.Contains(fmt.Sprint(result["guidance"]), "status --mine") {
		t.Fatal(result)
	}
	fail := d.expect(coordination, "--as", "W1", "release", "auth")
	if !strings.Contains(encode(fail), "already") && !strings.Contains(encode(fail), "automatically") {
		t.Fatal(fail)
	}
	if diff := mine(); diff != "" {
		t.Fatal(diff)
	}
	cp := d.ok("diff", "--task", "1")["diff"].(string)
	if !strings.Contains(cp, "worker-one-only") || strings.Contains(cp, "worker-two-only") {
		t.Fatal(cp)
	}
	d.ok("--as", "W1", "release")
	view = obj(list(d.ok("--as", "W1", "status", "--mine")["tasks"])[0])
	if view["ready_for_review"] != false || !strings.Contains(view["next"].(string), "No claims or drafts for W1") || strings.Contains(view["next"].(string), "release") {
		t.Fatal(view)
	}
	peer := obj(list(d.ok("--as", "W2", "status", "--mine")["tasks"])[0])
	if !strings.Contains(peer["next"].(string), "claim --review") {
		t.Fatal(peer)
	}
	d.ok("--as", "W1", "claim", "auth")
	d.put("auth", "second revision\n")
	m := d.ok("--as", "W1", "checkpoint", "-m", "second")
	if len(list(m["remaining_claims"])) != 0 || !strings.Contains(m["guidance"].(string), "already released") {
		t.Fatal(m)
	}
}

func TestMineAfterPartialTeamCheckpointAndHandoff(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "W1", "--collaborator", "W2")
	d.ok("--as", "W1", "start", "1")
	d.ok("--as", "W2", "start", "1")
	d.ok("--as", "W2", "claim", "other")
	d.put("other", "W2 work\n")
	d.commit("W1", "auth", "finished\n")
	for _, label := range []string{"W1", "W2"} {
		v := obj(list(d.ok("--as", label, "status", "--mine")["tasks"])[0])
		if v["ready_for_review"] != false {
			t.Fatal("peer claim lost", v)
		}
		next := v["next"].(string)
		if label == "W1" && (strings.Contains(next, "release") || !strings.Contains(next, "task note 1")) {
			t.Fatal(v)
		}
		if label == "W2" && (!strings.Contains(next, "diff --mine") || !strings.Contains(next, "checkpoint")) {
			t.Fatal(v)
		}
	}
	d.ok("--as", "W2", "release")
	d.ok("--as", "W1", "handoff", "1", "--to", "W3", "--note", "Review other")
	session := d.ok("--as", "W3", "start", "1")["session"].(string)
	if diff := d.ok("--as", "W3", "--session", session, "diff", "--mine")["diff"].(string); !strings.Contains(diff, "W2 work") {
		t.Fatal(diff)
	}
	d.expect(coordination, "--as", "W3", "claim", "other")
	d.ok("--as", "W3", "read", "other")
	d.ok("--as", "W3", "claim", "--review", "other")
}

func TestNextActionUsesSessionAndActualPolicy(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "one", "--owner", "W1", "--check", "unavailable")
	next := func() string { return obj(list(d.ok("--as", "W1", "next")["tasks"])[0])["next"].(string) }
	if msg := next(); msg != "atc --as W1 start 1" {
		t.Fatal(msg)
	}
	d.ok("--as", "W1", "start", "1")
	if msg := next(); !strings.Contains(msg, "claim FILE") {
		t.Fatal(msg)
	}
	d.commit("W1", "auth", "one\n")
	if msg := next(); !strings.Contains(msg, "[checks.unavailable]") {
		t.Fatal(msg)
	}
	d.put("atc.toml", policy+"\n[checks.unavailable]\ncommand=[\"true\"]\n")
	if msg := next(); !strings.Contains(msg, "review atc.toml") {
		t.Fatal(msg)
	}
	d.put("atc.toml", "[not a valid section")
	if msg := next(); !strings.Contains(msg, "atc doctor") {
		t.Fatal(msg)
	}
}

func TestQuickExplainsSharedInputsWithoutLosingDiagnostics(t *testing.T) {
	d := newLab(t, `[quick]
cwd = "port"
command = ["sh","-c","echo 'build.go:7: incomplete' >&2; exit 8"]
`)
	if err := os.Mkdir(filepath.Join(d.root, "port"), 0700); err != nil {
		t.Fatal(err)
	}
	d.init()
	d.start("W1", 1)
	d.start("W2", 2)
	d.ok("--as", "W2", "claim", "port/build.go")
	d.put("port/build.go", "pending\n")
	m := d.expect(assertion, "--as", "W1", "quick")
	if m["exit_code"] != float64(8) || m["verified"] != false || m["stderr"] != "build.go:7: incomplete\n" ||
		obj(m["owners"])["port/build.go"] != "W2" || !strings.Contains(m["guidance"].(string), "W2") {
		t.Fatal(m)
	}
}
