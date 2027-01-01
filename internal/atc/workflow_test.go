package atc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benmyles/atc/internal/runner"
)

// Exercise the real CLI and queue process (including race instrumentation)
// without exposing crash controls in the installed application.
func TestMain(m *testing.M) {
	if runner.Supervise() {
		return
	}
	if os.Getenv("ATC_TEST_ENTRY") == "1" {
		fault = func(where string) {
			if os.Getenv("ATC_TEST_PAUSE") == where {
				home := os.Getenv("HOME")
				if err := os.WriteFile(filepath.Join(home, "paused-"+where), nil, 0600); err != nil {
					panic(err)
				}
				until := time.Now().Add(20 * time.Second)
				for {
					if _, err := os.Stat(filepath.Join(home, "resume-"+where)); err == nil {
						break
					}
					if time.Now().After(until) {
						panic("test did not release paused operation")
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			if where == os.Getenv("ATC_TEST_CRASH") {
				if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "crashed-"+where), []byte("fault"), 0600); err != nil {
					panic(err)
				}
				os.Exit(91)
			}
		}
		os.Exit(Main(os.Args[1:]))
	}
	os.Exit(m.Run())
}

type lab struct {
	t                      *testing.T
	base, root, bin, state string
	env                    []string
}
type response struct {
	code   int
	data   M
	output []byte
	err    error
}

func newLab(t *testing.T, policy string) *lab {
	t.Helper()
	base := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d := &lab{t: t, base: base, root: filepath.Join(base, "work tree"), bin: exe}
	d.env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + base, "ATC_STATE_DIR=" + filepath.Join(base, "local state"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "LC_ALL=C", "GIT_AUTHOR_NAME=ATC Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=ATC Test", "GIT_COMMITTER_EMAIL=test@example.invalid", "ATC_TEST_ENTRY=1", "GORACE=atexit_sleep_ms=0"}
	if err = os.Mkdir(d.root, 0700); err != nil {
		t.Fatal(err)
	}
	d.git("init", "-q", "-b", "main")
	for path, body := range map[string]string{
		"auth": "old\n", "dashboard": "exit 0\n", "human": "base\n", "other": "initial\n", "remove me": "initial\n",
		"shared.txt": "header\n" + strings.Repeat("middle\n", 25) + "footer\n", ".gitignore": "ignored/\n*.scratch\n",
	} {
		d.put(path, body)
	}
	if policy != "" {
		d.put("atc.toml", policy)
	}
	d.git("add", "--", ".")
	d.git("commit", "-qm", "base")
	return d
}

const policy = `[quick]
command = ["sh","-c","test -f auth && echo quick"]
[checks.all]
command = ["sh","dashboard"]
[checks.lint]
command = ["true"]
[checks.mutate]
command = ["sh","-c","echo changed >auth; echo 'error: test diagnostic' >&2; exit 0"]
[checks.both]
command = ["sh","-c","echo changed >auth; echo 'error: original' >&2; exit 24"]
`

func (d *lab) git(args ...string) string {
	d.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = d.root
	cmd.Env = d.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		d.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}
func (d *lab) put(path, body string) {
	d.t.Helper()
	dest := filepath.Join(d.root, path)
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(body), 0644); err != nil {
		d.t.Fatal(err)
	}
}
func (d *lab) get(path string) string {
	d.t.Helper()
	b, e := os.ReadFile(filepath.Join(d.root, path))
	if e != nil {
		d.t.Fatal(e)
	}
	return string(b)
}
func (d *lab) invoke(env []string, args ...string) response {
	cmd := exec.Command(d.bin, append([]string{"--json"}, args...)...)
	cmd.Env = append(append([]string{}, d.env...), env...)
	cmd.Dir = d.root
	var r response
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	r.output, r.err = cmd.Output()
	var e *exec.ExitError
	if errors.As(r.err, &e) {
		r.code = e.ExitCode()
		r.err = nil
	}
	if r.code != 91 && r.err == nil {
		r.err = json.Unmarshal(r.output, &r.data)
		if r.err == nil && (r.data["version"] != float64(1) || r.data["ok"] != (r.code == 0)) {
			r.err = fmt.Errorf("inconsistent result envelope")
		}
	}
	if stderr.Len() > 0 {
		r.output = append(r.output, stderr.Bytes()...)
	}
	return r
}
func (d *lab) expect(code int, args ...string) M {
	d.t.Helper()
	r := d.invoke(nil, args...)
	if r.err != nil || r.code != code {
		d.t.Fatalf("atc %q: want %d, got %d, %v\n%s", args, code, r.code, r.err, r.output)
	}
	return r.data
}
func (d *lab) ok(args ...string) M { d.t.Helper(); return d.expect(0, args...) }
func (d *lab) crash(point string, args ...string) {
	d.t.Helper()
	r := d.invoke([]string{"ATC_TEST_CRASH=" + point}, args...)
	if r.code != 91 || r.err != nil {
		d.t.Fatalf("didn't reach fault %s in %q: %s %v", point, args, r.output, r.err)
	}
}
func (d *lab) init() {
	d.t.Helper()
	d.state = d.ok("init", "--trust")["state"].(string)
}
func (d *lab) start(w string, n int) {
	d.t.Helper()
	id := strconv.Itoa(n)
	d.ok("task", "add", "work-"+id, "--owner", w)
	d.ok("--as", w, "start", id)
}
func (d *lab) apply(args ...string) M {
	d.t.Helper()
	preview := d.ok(append(args, "--preview")...)
	return d.ok(append(args, "--apply", preview["plan"].(string))...)
}
func (d *lab) commit(w, path, text string) M {
	d.t.Helper()
	d.ok("--as", w, "claim", path)
	d.put(path, text)
	return d.ok("--as", w, "checkpoint", "-m", "change "+path)
}
func obj(v any) map[string]any     { return v.(map[string]any) }
func list(v any) []any             { return v.([]any) }
func receiptOf(m M) map[string]any { return obj(obj(list(m["requests"])[0])["receipt"]) }
func (d *lab) assertGen(n int) {
	d.t.Helper()
	if status := d.ok("status"); status["generation"] != float64(n) {
		d.t.Fatalf("expected generation %d, got %s", n, encode(status))
	}
}
func waitFile(t *testing.T, path string) {
	t.Helper()
	until := time.Now().Add(20 * time.Second)
	for time.Now().Before(until) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", path)
}

func TestEndToEndIndependentStackAndHumanIndex(t *testing.T) {
	d := newLab(t, policy)
	d.put("human", "staged\n")
	d.git("add", "human")
	d.put("human", "also unstaged\n")
	d.put("untracked", "human work\n")
	before := d.get(".git/index")
	head := d.git("rev-parse", "HEAD")
	refs := d.git("show-ref")
	d.init()
	if p := obj(d.ok("init")["project"]); obj(p["preexisting"])["human"] != "MM" || obj(p["preexisting"])["untracked"] != "??" {
		t.Fatal(p)
	}
	d.start("W1", 1)
	d.start("W2", 2)
	d.start("W3", 3)
	d.expect(coordination, "--as", "W1", "claim", "human", "auth")
	d.expect(coordination, "--as", "W2", "claim", "untracked")
	d.ok("--as", "W3", "claim", "other")
	d.put("other", "unrelated draft\n")
	auth := d.commit("W1", "auth", "new\n")
	d.ok("--as", "W1", "done")
	dash := d.commit("W2", "dashboard", "grep -qx new auth && grep -qx initial other && grep -qx base human && test ! -e untracked\n")
	ws := receiptOf(d.ok("check", "all", "--workspace", "--wait"))
	if obj(ws["result"])["valid"] != true || obj(ws["input"])["commit"] != dash["integration"] {
		t.Fatal(ws)
	}
	d.ok("check", "all", "--task", "1", "--wait")
	d.expect(assertion, "check", "all", "--task", "2", "--wait")
	status := d.ok("status")
	if obj(list(status["tasks"])[0])["ready_for_review"] != true || obj(list(status["tasks"])[1])["ready_for_review"] != false {
		t.Fatal(status)
	}
	if obj(list(status["workspace"])[0])["passed"] != true {
		t.Fatal(status)
	}
	d.expect(coordination, "check", "all", "--workspace", "--final")
	stack := d.apply("depends", "2", "1")
	if stack["tree"] != obj(ws["input"])["tree"] {
		t.Fatal("changed projection")
	}
	if patch := d.ok("diff", "--task", "2")["diff"].(string); strings.Contains(patch, "diff --git a/auth") || !strings.Contains(patch, "a/dashboard") {
		t.Fatal(patch)
	}
	d.expect(coordination, "depends", "1", "2", "--preview")
	stackRuns := list(d.ok("check", "all", "--stack", "2", "--wait")["requests"])
	if len(stackRuns) != 2 || obj(stackRuns[0])["commit"] != auth["commit"] || obj(stackRuns[1])["commit"] != stack["commit"] {
		t.Fatal(stackRuns)
	}
	old := receiptOf(d.expect(assertion, "check", "all", "--checkpoint", "2.1", "--wait"))
	if obj(old["input"])["commit"] != dash["commit"] {
		t.Fatal("historical replay moved")
	}
	if d.get("other") != "unrelated draft\n" || d.get("human") != "also unstaged\n" || d.get("untracked") != "human work\n" || d.get(".git/index") != before || d.git("show", ":human") != "staged" || d.git("rev-parse", "HEAD") != head || d.git("show-ref") != refs {
		t.Fatal("live index, refs or user files changed")
	}
}

func TestWholeFileAttributionAndStalePreviews(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	a := strings.Replace(d.get("shared.txt"), "header", "A only", 1)
	d.commit("A", "shared.txt", a)
	d.ok("--as", "B", "claim", "shared.txt")
	b := strings.Replace(a, "footer", "B only", 1)
	d.put("shared.txt", b)
	d.expect(coordination, "--as", "B", "checkpoint", "-m", "would leak A")
	d.assertGen(1)
	d.apply("depends", "2", "1")
	plan := d.ok("--as", "B", "checkpoint", "--preview")["plan"].(string)
	d.put("shared.txt", b+"concurrent\n")
	d.expect(coordination, "--as", "B", "checkpoint", "--apply", plan, "-m", "stale")
	d.put("shared.txt", b)
	d.expect(coordination, "--as", "B", "checkpoint", "--apply", plan, "-m", "same bytes, changed identity")
	d.assertGen(2)
	d.ok("--as", "B", "checkpoint", "-m", "B only")
	patch := d.ok("diff", "--task", "2")["diff"].(string)
	if strings.Contains(patch, "+A only") || !strings.Contains(patch, "+B only") {
		t.Fatal(patch)
	}
}

func TestAtomicClaimRaceReadAndHandoff(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	var wg sync.WaitGroup
	results := make([]response, 2)
	workers := []string{"A", "B"}
	for i, w := range workers {
		d.ok("--as", w, "read", "other")
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = d.invoke(nil, "--as", w, "claim", w+"-new", "other") }()
	}
	wg.Wait()
	i := 0
	if results[1].code == 0 {
		i = 1
	}
	if results[i].code != 0 || results[1-i].code != coordination || results[0].err != nil || results[1].err != nil {
		t.Fatalf("claim race %v %v", string(results[0].output), string(results[1].output))
	}
	winner, loser := workers[i], workers[1-i]
	gen := fmt.Sprint(results[i].data["generation"])
	status := d.ok("status")
	claims := obj(status["claims"])
	if len(claims) != 2 || claims[loser+"-new"] != nil {
		t.Fatalf("partial reservation: %s", encode(status))
	}
	d.expect(coordination, "--as", loser, "release", "--generation", gen)
	d.expect(coordination, "--as", winner, "--session", "wrong", "renew")
	d.put("other", "draft")
	d.ok("--as", winner, "release")
	d.expect(coordination, "--as", winner, "done")
	d.expect(coordination, "--as", loser, "claim", "other")
	inbox := d.ok("--as", loser, "inbox")
	d.ok("board", "--once")
	d.ok("status")
	if len(list(inbox["events"])) < 2 || encode(inbox) != encode(d.ok("--as", loser, "inbox")) {
		t.Fatal("observer consumed notices")
	}
	seq := fmt.Sprint(obj(list(inbox["events"])[0])["seq"])
	d.expect(usage, "--as", winner, "inbox", "--ack", seq)
	d.ok("--as", loser, "inbox", "--ack", seq)
	d.ok("--as", winner, "handoff", strconv.Itoa(i+1), "--to", "C", "--note", "continue")
	r := d.ok("--as", "C", "start", strconv.Itoa(i+1))
	if len(list(r["drafts"])) != 1 || obj(r["task"])["note"] != "continue" {
		t.Fatal(r)
	}
	d.expect(coordination, "--as", "C", "claim", "other", "--review")
	d.ok("--as", "C", "read", "other")
	d.ok("--as", "C", "claim", "other", "--review")
	d.ok("--as", "C", "checkpoint", "-m", "include handed draft")
	d.expect(coordination, "--as", loser, "claim", "other")
	d.ok("--as", loser, "read", "other")
	d.ok("--as", loser, "claim", "other")
	d.expect(coordination, "--as", loser, "release", "--generation", gen)
	d.ok("--as", loser, "release")
	if d.get("other") != "draft" {
		t.Fatal("lost edits")
	}
}

func TestPathBoundariesAndExactSelection(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	if err := os.Symlink(d.base, filepath.Join(d.root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../x", ".git/config", "link/x", "./.git", "auth/../other", "ignored/a"} {
		r := d.invoke(nil, "--as", "W", "claim", path)
		if r.err != nil || r.code == 0 {
			t.Errorf("unsafe claim %q accepted or malformed reply", path)
		}
	}
	p := "new name\twith\nnewline"
	d.ok("--as", "W", "claim", "remove me", p, "auth")
	if err := os.Remove(filepath.Join(d.root, "remove me")); err != nil {
		t.Fatal(err)
	}
	d.put(p, "new")
	if err := os.Chmod(filepath.Join(d.root, "auth"), 0755); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "--as", "W", "checkpoint", p, "-m", "partial rename")
	d.expect(coordination, "--as", "W", "checkpoint", "other", "-m", "foreign")
	d.ok("--as", "W", "checkpoint", "-m", "group")
	cp := obj(d.ok("show", "1.1")["checkpoint"])
	if len(list(cp["paths"])) != 3 {
		t.Fatal(cp)
	}
	d.ok("--as", "W", "claim", "auth")
	d.expect(coordination, "--as", "W", "checkpoint", "-m", "empty")
	d.put("auth", "edit")
	d.git("add", "other")
	d.put("other", "outside")
	d.git("add", "other")
	d.expect(coordination, "--as", "W", "checkpoint", "-m", "index moved")
	d.ok("--as", "W", "release")
	if d.get("auth") != "edit" || d.git("show", ":other") != "outside" {
		t.Fatal("lost drift")
	}
}
