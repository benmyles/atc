package restoreio

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

type fixture struct {
	t     *testing.T
	r     *gitstore.Repo
	state string
	next  gitstore.Entry
}

const op = "restore001"
const reviewed = "reviewed bytes that must stay out of metadata\n"
const original = "someone else's original file\n"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(root, "live")
	state := filepath.Join(root, "private")
	must(t, os.Mkdir(source, 0700))
	must(t, os.Mkdir(state, 0700))
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v %s", args[0], err, out)
		}
	}
	git("init", "-q", "--template=", "-b", "main")
	must(t, os.WriteFile(filepath.Join(source, "payload"), []byte(reviewed), 0600))
	git("add", "payload")
	git("commit", "-qm", "base")
	r, err := gitstore.Discover(source)
	must(t, err)
	head, err := r.Head()
	must(t, err)
	r.Store = filepath.Join(state, "objects.git")
	must(t, r.Init(head))
	target, err := r.Capture("payload")
	must(t, err)
	return &fixture{t, r, state, target.Entry}
}

func (f *fixture) path(name string) string { return filepath.Join(f.r.Root, name) }
func (f *fixture) write(name, text string) {
	f.t.Helper()
	full := f.path(name)
	must(f.t, os.MkdirAll(filepath.Dir(full), 0700))
	must(f.t, os.WriteFile(full, []byte(text), 0600))
}
func (f *fixture) change(name string) Change {
	f.t.Helper()
	orig, err := f.r.Capture(name)
	must(f.t, err)
	return Change{Path: name, Before: orig, After: f.next}
}
func (f *fixture) group(prefix string) []Change {
	f.write(prefix+"/a-update", original)
	f.write(prefix+"/b-delete", "remove\n")
	f.write(prefix+"/d-mode", reviewed)
	f.write(prefix+"/unrelated", "unreviewed draft\n")
	g := []Change{f.change(prefix + "/a-update"), f.change(prefix + "/b-delete"), f.change(prefix + "/c/sub/file \n\t"), f.change(prefix + "/d-mode")}
	g[1].After = gitstore.Entry{}
	g[3].After.Mode = "100755"
	return g
}
func (f *fixture) check(g []Change) {
	f.t.Helper()
	for _, c := range g {
		got, err := f.r.Capture(c.Path)
		must(f.t, err)
		if got.Entry != c.After {
			f.t.Fatalf("%s: got %#v want %#v", c.Path, got.Entry, c.After)
		}
	}
}
func (f *fixture) journal(name string) string { return filepath.Join(f.state, "restore", op, name) }
func (f *fixture) backup(i int) string {
	f.t.Helper()
	var s staged
	data, err := os.ReadFile(f.journal(record(i, "before")))
	must(f.t, err)
	must(f.t, json.Unmarshal(data, &s))
	return f.journal(s.Payload)
}
func expectFile(t *testing.T, path, text string) {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	if string(b) != text {
		t.Fatalf("unexpected content in %s", path)
	}
}
func (f *fixture) pending(want bool) {
	f.t.Helper()
	got, err := Pending(f.r, op)
	must(f.t, err)
	if got != want {
		f.t.Fatalf("pending=%v, want %v", got, want)
	}
}

func TestRestoreAndRetry(t *testing.T) {
	f := newFixture(t)
	g := f.group("files")
	f.pending(false)
	index, err := os.ReadFile(filepath.Join(f.r.GitDir, "index"))
	must(t, err)
	must(t, Apply(f.r, op, g))
	f.pending(true)
	f.check(g)
	stamps := make(map[string]gitstore.Captured)
	for _, c := range g {
		stamps[c.Path], err = f.r.Capture(c.Path)
		must(t, err)
	}
	slices.Reverse(g)
	for i := range g {
		g[i].Before.Data = nil
	}
	must(t, Apply(f.r, op, g))
	for path, prev := range stamps {
		current, err := f.r.Capture(path)
		must(t, err)
		if !exact(prev, current) {
			t.Fatal("retry repeated a file replacement")
		}
	}
	f.check(g)
	must(t, Finish(f.r, op))
	f.pending(false)
	must(t, Finish(f.r, op))
	must(t, Apply(f.r, op, g))
	expectFile(t, f.path("files/unrelated"), "unreviewed draft\n")
	expectFile(t, f.backup(0), original)
	expectFile(t, f.backup(1), "remove\n")
	st, err := os.Stat(f.path("files/d-mode"))
	must(t, err)
	if st.Mode().Perm() != 0700 {
		t.Fatalf("broadened permissions: %v", st.Mode())
	}
	expectFile(t, filepath.Join(f.r.GitDir, "index"), string(index))
	if err = Apply(f.r, op, g[:1]); err == nil {
		t.Fatal("reused operation for different plan")
	}
	f.write("files/a-update", "after\n")
	must(t, Finish(f.r, op))
	if err = Apply(f.r, op, g); err == nil {
		t.Fatal("silently replaced a later edit")
	}
	expectFile(t, f.path("files/a-update"), "after\n")
	list, err := filepath.Glob(f.journal("*.json"))
	must(t, err)
	if len(list) == 0 {
		t.Fatal("no journal")
	}
	for _, path := range list {
		data, err := os.ReadFile(path)
		must(t, err)
		if bytes.Contains(data, []byte("reviewed bytes")) || bytes.Contains(data, []byte("original file")) {
			t.Fatal("file content leaked into journal")
		}
	}
}

func TestFaultBoundaries(t *testing.T) {
	f := newFixture(t)
	for _, failure := range []string{"before-check", "before-swap", "after-swap", "after-sync", "after-record"} {
		for index := range 4 {
			name := fmt.Sprintf("%s-%d", failure, index)
			t.Run(name, func(t *testing.T) {
				op := strings.ReplaceAll(name, "-", "")
				g := f.group(name)
				err := apply(f.r, op, g, func(when string, i int) error {
					if failure == when && i == index {
						return unix.ENOSPC
					}
					return nil
				})
				if !errors.Is(err, unix.ENOSPC) {
					t.Fatalf("missed fault %v", err)
				}
				if Finish(f.r, op) == nil {
					t.Fatal("finished an unverified restore")
				}
				pending, err := Pending(f.r, op)
				must(t, err)
				if !pending {
					t.Fatal("interrupted operation lost its journal")
				}
				// Replay deserializes data-free change records from SQLite.
				data, err := json.Marshal(g)
				must(t, err)
				var retry []Change
				must(t, json.Unmarshal(data, &retry))
				completed, e := Inspect(f.r, op, retry)
				must(t, e)
				if completed {
					t.Fatal("inspection completed an interrupted group")
				}
				must(t, Apply(f.r, op, retry))
				completed, e = Inspect(f.r, op, retry)
				must(t, e)
				if !completed {
					t.Fatal("missing applied group after recovery")
				}
				must(t, Finish(f.r, op))
				f.check(g)
				expectFile(t, f.path(name+"/unrelated"), "unreviewed draft\n")
			})
		}
	}
}

func TestActualProcessLoss(t *testing.T) {
	if os.Getenv("ATC_RESTORE_TEST_CHILD") == "1" {
		root := os.Getenv("ATC_RESTORE_TEST_ROOT")
		r, err := gitstore.Discover(root)
		must(t, err)
		r.Store = filepath.Join(filepath.Dir(root), "private", "objects.git")
		var g []Change
		must(t, json.Unmarshal([]byte(os.Getenv("ATC_RESTORE_TEST_PLAN")), &g))
		must(t, apply(r, op, g, func(when string, i int) error {
			if i == 1 && when == os.Getenv("ATC_RESTORE_TEST_PHASE") {
				os.Exit(99)
			}
			return nil
		}))
		t.Fatal("fault not reached")
	}
	for _, when := range []string{"before-swap", "after-swap"} {
		t.Run(when, func(t *testing.T) {
			f := newFixture(t)
			g := f.group("files")
			data, err := json.Marshal(g)
			must(t, err)
			cmd := exec.Command(os.Args[0], "-test.run=^TestActualProcessLoss$")
			cmd.Env = append(os.Environ(), "ATC_RESTORE_TEST_CHILD=1", "ATC_RESTORE_TEST_ROOT="+f.r.Root, "ATC_RESTORE_TEST_PLAN="+string(data), "ATC_RESTORE_TEST_PHASE="+when)
			out, err := cmd.CombinedOutput()
			if err == nil || cmd.ProcessState.ExitCode() != 99 {
				t.Fatalf("helper failure %v %s", err, out)
			}
			f.pending(true)
			must(t, Apply(f.r, op, g))
			f.check(g)
			must(t, Finish(f.r, op))
		})
	}
}
