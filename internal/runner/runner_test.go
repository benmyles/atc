package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if Supervise() {
		return
	}
	os.Exit(m.Run())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(data), 0644))
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	must(t, err)
	return string(data)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.test", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.test"}
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, data)
	}
	return strings.TrimSuffix(string(data), "\n")
}

type fixture struct {
	t                          *testing.T
	root, state, store, format string
	serial                     int
}

func newFixture(t *testing.T, format, policy string) *fixture {
	t.Helper()
	tmp := t.TempDir()
	f := &fixture{t: t, root: filepath.Join(tmp, "live"), state: filepath.Join(tmp, "state"), format: format}
	f.store = filepath.Join(f.state, "objects.git")
	must(t, os.Mkdir(f.state, 0700))
	git(t, tmp, "init", "-q", "-b", "main", "--object-format="+format, f.root)
	git(t, tmp, "init", "--bare", "-q", "--object-format="+format, f.store)
	f.write("atc.toml", policy)
	f.write("src/main.txt", "original\n")
	f.write("src/a b\nc", "space and newline\n")
	f.write(".gitignore", "out/\nnode_modules/\n")
	return f
}

func (f *fixture) write(path, data string) {
	f.t.Helper()
	write(f.t, filepath.Join(f.root, path), data)
}

func (f *fixture) pin() Request {
	t := f.t
	t.Helper()
	git(t, f.root, "add", "-A")
	git(t, f.root, "commit", "-qm", "test")
	commit := git(t, f.root, "rev-parse", "HEAD")
	git(t, f.store, "fetch", "-q", f.root, commit+":refs/atc/pins/"+commit)
	return Request{Root: f.root, State: f.state, Store: f.store, Format: f.format, Commit: commit, Tree: git(t, f.root, "rev-parse", "HEAD^{tree}")}
}

func (f *fixture) request(q Request, name string) Request {
	f.t.Helper()
	cfg, err := Load(f.root)
	must(f.t, err)
	r, err := cfg.Recipe(name)
	must(f.t, err)
	// Round trip the request as a persistent queue would.
	data, err := json.Marshal(r)
	must(f.t, err)
	must(f.t, json.Unmarshal(data, &q.Recipe))
	f.serial++
	q.Log = filepath.Join(f.state, "logs", fmt.Sprintf("job-%d.log", f.serial))
	return q
}

func (f *fixture) run(q Request, name string) Result {
	f.t.Helper()
	return Run(context.Background(), f.request(q, name))
}

func (f *fixture) pass(q Request, name string) Result {
	f.t.Helper()
	result := f.run(q, name)
	if result.Outcome != "passed" || !result.Valid || result.ExitCode != 0 {
		data, _ := os.ReadFile(result.Log)
		f.t.Fatalf("unexpected receipt: %+v\nlog: %s", result, data)
	}
	return result
}

func (f *fixture) slot(n int, path string) string {
	return filepath.Join(f.state, "verification", fmt.Sprint(n), path)
}

func TestDetachedInputsAndReplay(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format, `[checks.all]
command=["sh","-ec", """
    test ! -e live-only
    test -z "$GIT_DIR$GIT_INDEX_FILE$GIT_ALTERNATE_OBJECT_DIRECTORIES$ATC_STATE_DIR$PRIVATE_TOKEN"
    test -z "$(git branch --show-current)"
    test -z "$(git remote)"
    test ! -f .git/objects/info/alternates
    test ! -f out/stale
    test ! -f stray
    test ! -f "$HOME/stale"
    cat src/main.txt
    git rev-parse HEAD
    mkdir -p out; touch out/stale stray "$HOME/stale"
"""]
`)
			first := f.pin()
			f.write("src/main.txt", "newer\n")
			second := f.pin()
			f.write("live-only", "draft")
			f.write("src/main.txt", "pending\n")
			index := read(t, filepath.Join(f.root, ".git", "index"))
			for _, name := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "ATC_STATE_DIR", "PRIVATE_TOKEN"} {
				t.Setenv(name, "bad")
			}
			f.write("bin/sh", "#!/bin/sh\nexit 33\n")
			must(t, os.Chmod(filepath.Join(f.root, "bin/sh"), 0755))
			t.Setenv("PATH", filepath.Join(f.root, "bin")+":.:"+os.Getenv("PATH"))
			for i, req := range []Request{first, second, first} {
				r := f.pass(req, "all")
				if r.Slot != 1 {
					t.Fatalf("runner not reused: %+v", r)
				}
				want := []string{"original\n", "newer\n", "original\n"}[i] + req.Commit + "\n"
				if got := read(t, r.Log); got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
				info, err := os.Stat(r.Log)
				must(t, err)
				if info.Mode().Perm() != 0600 {
					t.Fatal("log not private")
				}
			}
			if read(t, filepath.Join(f.root, ".git", "index")) != index || read(t, filepath.Join(f.root, "src/main.txt")) != "pending\n" {
				t.Fatal("live state changed")
			}
			missing := first
			git(t, f.store, "update-ref", "-d", "refs/atc/pins/"+first.Commit)
			if r := f.run(missing, "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "pin") {
				t.Fatalf("accepted missing pin: %+v", r)
			}
			wrong := second
			wrong.Tree = first.Tree
			if r := f.run(wrong, "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "tree") {
				t.Fatalf("accepted mismatched tree: %+v", r)
			}
		})
	}
}

func TestOutcomeAndValidationIndependent(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.mutate]
command=["sh","-c","echo ok >src/main.txt"]
[checks.rewrite]
command=["sh","-c","cp src/main.txt new; mv new src/main.txt"]
[checks.delete]
command=["sh","-c","rm src/main.txt"]
[checks.mode]
command=["sh","-c","chmod +x src/main.txt"]
[checks.add]
command=["sh","-c","touch src/new"]
inputs=["src"]
[checks.metadata]
command=["sh","-c","echo broken >.git/HEAD"]
[checks.failed]
command=["sh","-c","echo start; echo error: specific failure >&2; exit 7"]
[checks.both]
command=["sh","-c","echo broken >src/main.txt; echo failure detail >&2; exit 8"]
[checks.ok]
command=["sh","-c","grep -qx original src/main.txt"]
`)
	pin := f.pin()
	for _, profile := range []string{"mutate", "rewrite", "delete", "mode", "add", "metadata"} {
		r := f.run(pin, profile)
		if r.Valid || r.Outcome != "passed" || r.ExitCode != 0 || r.Validation == "not completed" {
			t.Fatalf("%s: %+v", profile, r)
		}
		if good := f.pass(pin, "ok"); r.Slot == good.Slot {
			t.Fatal("reused invalid slot")
		}
	}
	if r := f.run(pin, "failed"); r.Outcome != "failed" || !r.Valid || r.ExitCode != 7 || r.FailureLine != 2 || strings.Contains(r.Diagnostic, "specific failure") {
		t.Fatalf("lost command failure: %+v", r)
	}
	if r := f.run(pin, "both"); r.Outcome != "failed" || r.Valid || r.ExitCode != 8 || r.FailureLine != 1 || !strings.Contains(r.Diagnostic, "exited 8") || !strings.Contains(read(t, r.Log), "failure detail") {
		t.Fatalf("lost failed assertion when source also changed: %+v", r)
	}
}

func TestPreparationSwitchAndCorruption(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.web]
command=["sh","-ec","test ! -e node_modules; mkdir node_modules; cp lock node_modules/version; echo installed"]
inputs=["lock","optional"]
outputs=["node_modules"]
[checks.all]
command=["sh","-ec","cmp lock node_modules/version; echo tested"]
prepare=["web"]
`)
	f.write("lock", "A")
	a := f.pin()
	f.write("lock", "B")
	b := f.pin()
	f.write("src/main.txt", "new input")
	other := f.pin()
	f.write("optional", "now present")
	optional := f.pin()
	f.write("node_modules/version", "live")
	prepared := func(q Request, want bool) Result {
		t.Helper()
		r := f.pass(q, "all")
		if want != reflect.DeepEqual(r.Prepared, []string{"web"}) || want == reflect.DeepEqual(r.Reused, []string{"web"}) || strings.Contains(read(t, r.Log), "installed") != want || r.Installation == "" {
			t.Fatalf("want prepared=%v: %+v", want, r)
		}
		return r
	}
	first := prepared(a, true)
	if warm := prepared(a, false); first.Installation != warm.Installation {
		t.Fatal("installation identity changed on reuse")
	}
	prepared(b, true)
	prepared(other, false)
	prepared(optional, true)
	prepared(a, true)
	prepared(a, false)
	file := f.slot(1, "node_modules/version")
	write(t, file, "corruption")
	prepared(a, true)
	must(t, os.Remove(file))
	prepared(a, true)
	must(t, os.RemoveAll(filepath.Dir(file)))
	prepared(a, true)
	a.Final = true
	prepared(a, true)
	if read(t, filepath.Join(f.root, "node_modules/version")) != "live" {
		t.Fatal("private dependencies touched live installation")
	}
}

func TestPrepareFaults(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.web]
command=["sh","-ec","mkdir -p deps; cp src/main.txt deps/value; exit 15"]
inputs=["src/main.txt"]
outputs=["deps"]
[prepare.missing]
command=["true"]
outputs=["absent"]
[prepare.mutating]
command=["sh","-ec","mkdir deps; touch deps/ok; echo changed >src/main.txt"]
outputs=["deps"]
[prepare.ready]
command=["sh","-ec","mkdir deps; touch deps/ok"]
inputs=["src/main.txt"]
outputs=["deps"]
[checks.bad]
command=["echo","never"]
prepare=["web"]
[checks.missing]
command=["echo","never"]
prepare=["missing"]
[checks.mutation]
command=["echo","never"]
prepare=["mutating"]
[checks.posterior]
command=["sh","-ec","echo changed >deps/ok"]
prepare=["ready"]
`)
	q := f.pin()
	for _, name := range []string{"bad", "missing", "mutation"} {
		r := f.run(q, name)
		if r.Valid || r.Outcome != "setup" || strings.Contains(read(t, r.Log), "never") {
			t.Fatalf("installer failure %q: %+v", name, r)
		}
	}
	if r := f.run(q, "posterior"); r.Valid || r.Outcome != "passed" || !strings.Contains(r.Validation, "managed outputs") {
		t.Fatalf("missed mutated dependency: %+v", r)
	}
}

func TestConfigAndEnvironment(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	must(t, err)
	if cfg.Lease < 1 || len(cfg.Checks) != 0 || cfg.Digest != "" {
		t.Fatalf("unexpected empty policy: %+v", cfg)
	}
	for _, policy := range []string{
		"lease_seconds = 0", "lease_seconds = 90000", "mystery = true",
		"[checks.a]\ncommand=[]",
		"[checks.a]\ncommand=[\"true\"]\nprep=[\"web\"]",
		"[checks.a]\ncommand=[\"true\"]\nprepare=[\"missing\"]",
		"[checks.a]\ncommand=[\"true\"]\ncwd=\"../outside\"",
		"[checks.a]\ncommand=[\"true\"]\ncaches=[\".git/refs\"]",
		"[checks.a]\ncommand=[\"true\"]\ninputs=[\"lib\"]\ncaches=[\"lib/cache\"]",
		"[checks.a]\ncommand=[\"true\"]\nenv=[\"GIT_DIR\"]",
		"[prepare.bad]\ncommand=[\"true\"]",
		"[quick]\ncommand=[\"true\"]\ntimeout_seconds=-1",
		"[runner]\nlog_bytes=-4",
		"[checks.a]\ncommand=[\"true\"]\ncaches=[\"x\",\"x/y\"]",
	} {
		write(t, filepath.Join(dir, "atc.toml"), policy)
		if _, err := Load(dir); err == nil {
			t.Errorf("invalid policy accepted: %q", policy)
		}
	}
	f := newFixture(t, "sha1", `[checks.all]
command=["sh","-ec",'test -n "$DECLARED_SETTING"']
env=["DECLARED_SETTING"]
`)
	pin := f.pin()
	t.Setenv("DECLARED_SETTING", "not-in-recipe")
	q := f.request(pin, "all")
	bytes, err := json.Marshal(q.Recipe)
	must(t, err)
	if strings.Contains(string(bytes), "not-in-recipe") {
		t.Fatal("environment value disclosed")
	}
	f.pass(pin, "all")
	t.Setenv("DECLARED_SETTING", "new")
	if r := Run(context.Background(), q); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "environment") {
		t.Fatalf("runtime change undetected: %+v", r)
	}
	q = f.request(pin, "all")
	q.Recipe.Command[0] = "false"
	if err := q.Recipe.Validate(); err == nil {
		t.Fatal("mutated recipe accepted")
	}
}

func TestQuick(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "atc.toml"), `[quick]
command=["sh","-c","cat live; echo compiler >&2; exit 4"]
cwd="src"
`)
	write(t, filepath.Join(root, "src", "live"), "editing")
	cfg, err := Load(root)
	must(t, err)
	var out, stderr bytes.Buffer
	err = Quick(context.Background(), root, cfg, &out, &stderr)
	var ce *CommandError
	if !errors.As(err, &ce) || ce.ExitCode != 4 || out.String() != "editing" || stderr.String() != "compiler\n" {
		t.Fatalf("quick %v: %q, %q", err, out.String(), stderr.String())
	}
}

func TestToolIdentityFollowsBytesNotHardLinks(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["test-runtime"]
`)
	bin := t.TempDir()
	tool := filepath.Join(bin, "test-runtime")
	write(t, tool, "#!/bin/sh\nln \"$0\" \"$HOME/tool-image\"\n")
	must(t, os.Chmod(tool, 0755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	pin := f.pin()
	q := f.request(pin, "all")
	f.pass(pin, "all")
	f.pass(pin, "all")
	// A real replacement with identical mode, size and mtime must still
	// change the tool identity and invalidate the reviewed recipe.
	info, err := os.Stat(tool)
	must(t, err)
	write(t, tool, strings.Replace(read(t, tool), "ln ", "cp ", 1))
	must(t, os.Chtimes(tool, info.ModTime(), info.ModTime()))
	if err := q.Recipe.Validate(); err == nil {
		t.Fatal("changed tool content accepted")
	}
}
