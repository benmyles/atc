package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ATC records Git executable modes even when a user's ordinary Git display
// ignores them. Import, diff, status, claim and final must agree about this.
func TestModeOnlyChangesWithFileModeDisabled(t *testing.T) {
	d := newLab(t, policy)
	d.git("config", "core.fileMode", "false")
	setExec := func(path string) {
		t.Helper()
		if err := os.Chmod(filepath.Join(d.root, path), 0755); err != nil {
			t.Fatal(err)
		}
	}
	setExec("human")
	index := d.get(".git/index")
	d.init()
	setExec("auth")
	state := d.ok("status")
	changes := map[string]string{}
	for _, raw := range list(state["changes"]) {
		v := obj(raw)
		changes[v["path"].(string)] = v["state"].(string)
	}
	if changes["human"] != "pre-existing" || changes["auth"] != "external" {
		t.Errorf("hidden executable changes: %v", changes)
	}
	if diff := d.ok("diff")["diff"].(string); strings.Count(diff, "new mode 100755") != 2 {
		t.Errorf("missing mode changes in diff: %q", diff)
	}
	d.expect(coordination, "check", "all", "--workspace", "--final")
	d.start("W", 1)
	if e := d.expect(coordination, "--as", "W", "claim", "human"); !strings.Contains(encode(e), "pre-existing") {
		t.Errorf("claim classification: %v", e)
	}
	d.expect(coordination, "--as", "W", "claim", "auth")
	if index != d.get(".git/index") || strings.TrimSpace(d.git("config", "core.fileMode")) != "false" {
		t.Fatal("changed live Git state")
	}
}

func TestStatusSeesSameSizeEditWithRestoredMtime(t *testing.T) {
	d := newLab(t, policy)
	d.git("config", "core.trustctime", "false")
	d.git("config", "core.checkStat", "minimal")
	p := filepath.Join(d.root, "auth")
	stamp := time.Unix(1600000000, 0)
	write := func(body string) {
		t.Helper()
		d.put("auth", body)
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	write("before\n")
	d.git("add", "auth")
	d.git("commit", "-qm", "file with old mtime")
	initial := d.get(".git/index")
	d.init()
	write("edited\n")
	if patch := d.ok("diff")["diff"].(string); !strings.Contains(patch, "+edited") {
		t.Fatalf("silent external edit: %q", patch)
	}
	d.expect(coordination, "check", "all", "--final", "--workspace")
	if d.get(".git/index") != initial {
		t.Fatal("inspection changed the live index")
	}
}

func TestCheckoutSettingsFollowWorktreeAndIncludes(t *testing.T) {
	for _, kind := range []string{"worktree", "include", "override", "after-import"} {
		t.Run(kind, func(t *testing.T) {
			d := newLab(t, policy)
			d.git("config", "extensions.worktreeConfig", "true")
			switch kind {
			case "worktree":
				d.git("config", "--worktree", "core.autocrlf", "input")
			case "include":
				config := filepath.Join(d.base, "extra-config")
				if err := os.WriteFile(config, []byte("[core]\n ignoreCase=true\n"), 0600); err != nil {
					t.Fatal(err)
				}
				d.git("config", "include.path", config)
			case "override":
				d.git("config", "--local", "core.ignorecase", "true")
				d.git("config", "--worktree", "core.ignorecase", "false")
				d.ok("doctor")
				d.init()
				d.start("W", 1)
				d.ok("--as", "W", "claim", "auth")
				return
			case "after-import":
				d.init()
				d.start("W", 1)
				d.commit("W", "auth", "ready\n")
				request := requestID(d.ok("check", "all", "--workspace", "--final"))
				d.git("config", "--worktree", "core.ignorecase", "true")
				d.expect(coordination, "--as", "W", "claim", "other")
				if rec := d.ok("receipt", request); rec["applicable"] != false {
					t.Fatal("unsupported settings kept a final current")
				}
				d.git("config", "--worktree", "core.ignorecase", "false")
				d.ok("--as", "W", "claim", "other")
				return
			}
			msg := d.expect(prerequisite, "doctor")
			if !strings.Contains(encode(msg), "unsupported checkout setting") {
				t.Fatal(msg)
			}
			d.expect(prerequisite, "init")
		})
	}
}
func TestIntentToAddTransitionRequiresReconciliation(t *testing.T) {
	d := newLab(t, policy)
	d.put("placeholder", "")
	d.git("add", "-N", "placeholder")
	d.init()
	d.start("Editor", 1)
	d.ok("--as", "Editor", "claim", "auth")
	d.put("auth", "reviewed\n")
	d.git("add", "placeholder")
	d.expect(coordination, "--as", "Editor", "checkpoint", "-m", "before reinspection")
	d.ok("--as", "Editor", "release")
	d.apply("reconcile")
	d.expect(coordination, "--as", "Editor", "claim", "placeholder")
	d.ok("--as", "Editor", "claim", "auth")
	d.ok("--as", "Editor", "checkpoint", "-m", "after reinspection")
}
