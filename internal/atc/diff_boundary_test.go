package atc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSavedDiffUsesOnlyRetainedPaths(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "dir/a", "dir/b")
	d.put("dir/a", "first contribution\n")
	d.put("dir/b", "unselected contribution\n")
	d.ok("--as", "A", "checkpoint", "-m", "saved")
	before := d.ok("diff", "--task", "1", "dir/a")
	stat := d.ok("diff", "--task", "1", "dir/a", "--stat")
	if strings.Contains(encode(before), "unselected contribution") || !strings.Contains(encode(before), "first contribution") {
		t.Fatal(before)
	}
	if err := os.Rename(filepath.Join(d.root, "dir"), filepath.Join(d.root, "aside")); err != nil {
		t.Fatal(err)
	}
	// A missing live directory used to let a literal path expand to all
	// its saved descendants, even when that scope was never requested.
	for _, arg := range [][]string{{"dir"}, {"dir", "--stat"}} {
		got := d.invoke(nil, append([]string{"diff", "--task", "1"}, arg...)...)
		if got.err != nil || got.code != usage || got.data["diff"] != nil || got.data["stat"] != nil {
			t.Errorf("expanded a directory filter, exit %d", got.code)
		}
	}
	d.put("dir", "unrelated live bytes\n")
	for _, cmd := range [][]string{{"diff", "--task", "1", "dir/a"}, {"diff", "--task", "1", "dir/a", "--stat"}} {
		got := d.invoke(nil, cmd...)
		want := before
		if len(cmd) == 5 {
			want = stat
		}
		if got.code != 0 || got.err != nil || encode(got.data) != encode(want) {
			t.Errorf("live replacement blocked immutable review: %v %d %v", cmd, got.code, got.err)
		}
	}
	d.expect(usage, "diff", "dir/a")
	d.expect(usage, "diff", "--task", "1", "../outside")
	d.expect(usage, "diff", "--task", "1", "dir/../aside/a")
	d.expect(usage, "diff", "--task", "1", ".git/HEAD")
	d.expect(usage, "diff", "--task", "1", "dir/a", "./dir/a")
	if err := os.Remove(filepath.Join(d.root, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("aside", filepath.Join(d.root, "dir")); err != nil {
		t.Fatal(err)
	}
	d.put("aside/a", "later edit\n")
	got := d.invoke(nil, "diff", "--task", "1", "dir/a")
	if got.code != 0 || got.err != nil || encode(got.data) != encode(before) {
		t.Errorf("consulted live path for saved diff: exit %d", got.code)
	}
	d.expect(usage, "diff", "dir/a")
}

// Pause only the inspecting process after it has selected paths but before
// it captures any live bytes. Releasing a clean claim leaves no draft.
func TestScopedDiffRejectsOwnershipRace(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		args   []string
		action string
	}{
		{"worker", []string{"--mine"}, "transfer"},
		{"worker-stat", []string{"--mine", "--stat"}, "transfer"},
		{"task", []string{"--task", "1", "--live"}, "transfer"},
		{"task-stat", []string{"--task", "1", "--live", "--stat"}, "transfer"},
		{"same-worker", []string{"--mine"}, "reclaim"},
		{"handoff", []string{"--task", "1", "--live"}, "handoff"},
		{"integration", []string{"--mine"}, "advance"},
		{"renew", []string{"--mine", "--stat"}, "renew"},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("W1", 1)
			d.start("W2", 2)
			d.ok("--as", "W1", "claim", "auth")
			if test.action == "handoff" {
				d.put("auth", "handoff draft\n")
				d.ok("--as", "W1", "release")
			}
			dir := filepath.Join(d.base, "test-tools")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			ready, done := filepath.Join(dir, "ready"), filepath.Join(dir, "done")
			wrapper := fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
  if test "$arg" = ls-tree; then
    touch %q
    while ! test -e %q; do sleep 0.01; done
    break
  fi
done
exec %q "$@"
`, ready, done, git)
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte(wrapper), 0700); err != nil {
				t.Fatal(err)
			}
			ch := make(chan response, 1)
			release := func() {
				if err := os.WriteFile(done, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			released := false
			defer func() {
				if !released {
					release()
					<-ch
				}
			}()
			go func() {
				ch <- d.invoke([]string{"PATH=" + dir + ":" + os.Getenv("PATH")}, append([]string{"--as", "W1", "diff"}, test.args...)...)
			}()
			waitFile(t, ready)
			switch test.action {
			case "transfer", "reclaim":
				d.ok("--as", "W1", "release")
				owner := "W2"
				if test.action == "reclaim" {
					owner = "W1"
				}
				d.ok("--as", owner, "claim", "auth")
				d.put("auth", "replacement-session-only\n")
			case "handoff":
				d.ok("--as", "W1", "handoff", "1", "--to", "W3", "--note", "inspect draft")
			case "advance":
				d.commit("W2", "other", "different generation\n")
			case "renew":
				d.ok("--as", "W1", "renew")
			}
			release()
			released = true
			r := <-ch
			if test.action == "renew" {
				if r.code != 0 || r.err != nil || r.data["stat"] == nil {
					t.Fatalf("renewal invalidated unchanged scope: %s", r.output)
				}
			} else if r.code != coordination || r.err != nil || r.data["stat"] != nil || r.data["diff"] != nil || strings.Contains(string(r.output), "replacement-session-only") {
				t.Fatalf("returned a diff after a scope change: %d %s", r.code, r.output)
			}
		})
	}
}

func TestAttributeDrivenBinaryDiff(t *testing.T) {
	d := newLab(t, policy)
	d.put(".gitattributes", "auth -diff\n")
	d.git("add", ".gitattributes")
	d.git("commit", "-qm", "mark binary")
	d.init()
	d.start("W1", 1)
	d.ok("--as", "W1", "claim", "auth")
	d.put("auth", "concealed text\n")
	if got := d.git("diff", "--no-textconv", "--no-ext-diff", "--numstat"); got != "-\t-\tauth" {
		t.Fatal(got)
	}
	check := func(args ...string) {
		t.Helper()
		patch := d.ok(args...)["diff"].(string)
		if strings.Contains(patch, "concealed text") || !strings.Contains(patch, "Binary files") {
			t.Fatalf("ignored -diff: %q", patch)
		}
		stat := obj(d.ok(append(args, "--stat")...)["stat"])
		if stat["binary_files"] != float64(1) || obj(list(stat["files"])[0])["additions"] != nil {
			t.Fatal(stat)
		}
	}
	check("--as", "W1", "diff", "--mine")
	d.ok("--as", "W1", "checkpoint", "-m", "binary")
	d.ok("--as", "W1", "claim", ".gitattributes")
	d.put(".gitattributes", "auth diff\n")
	d.ok("--as", "W1", "checkpoint", "-m", "treat as text later")
	check("show", "1.1")
	if got := d.ok("diff", "--task", "1", "auth")["diff"].(string); !strings.Contains(got, "concealed text") {
		t.Fatal("did not select the new attributes")
	}
}

func TestResourceOnlyGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "--resource", "schema")
	for _, cmd := range []string{"next", "status"} {
		view := obj(list(d.ok("--as", "W", cmd, "--mine")["tasks"])[0])
		hint := view["next"].(string)
		if !strings.Contains(hint, "atc --as W release --resource schema") || strings.Contains(hint, "checkpoint") {
			t.Fatal(hint)
		}
	}
	d.ok("--as", "W", "release", "--resource", "schema")
}
