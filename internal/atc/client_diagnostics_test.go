package atc

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientCommandErrorKinds(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for _, cmd := range []string{"add", "remove", "install", "uninstall", "hooks"} {
		r := d.invoke(nil, cmd, "unknown")
		if r.err != nil || r.code != usage || !strings.Contains(string(r.output), "codex") {
			t.Errorf("unknown %s target returned %d: %s", cmd, r.code, r.output)
		}
	}
	for _, args := range [][]string{
		{"--as", "W1", "uninstall"}, {"--session", "s1", "install"},
		{"install", "--keep-binary"}, {"uninstall", "--keep-binary", "all"},
		{"remove", "--keep-binary"}, {"remove", "codex", "claude"},
	} {
		d.expect(usage, args...)
	}
	for _, action := range []string{"install", "uninstall"} {
		help := d.ok(action, "--help")["help"].(string)
		if strings.Contains(help, "--as") || strings.Contains(help, "--session") {
			t.Fatal("personal command advertises worker options", help)
		}
	}
	d.put(".claude/settings.json", `{"custom":true}`)
	r := d.invoke(nil, "install", "claude")
	if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "atc hooks claude") {
		t.Errorf("pre-existing settings mismatch returned %d: %s", r.code, r.output)
	}
	if d.get(".claude/settings.json") != `{"custom":true}` {
		t.Fatal("changed user settings")
	}
	// Launch is a terminal command. Exercise its diagnostics in a
	// disposable PATH containing just Git, with no actual client.
	dir := t.TempDir()
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(bin, filepath.Join(dir, "git")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host string
		code int
	}{{"typo", usage}, {"claude", prerequisite}} {
		cmd := exec.Command(d.bin, "launch", tc.host)
		cmd.Dir, cmd.Env = d.root, append(d.env, "PATH="+dir)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != tc.code {
			t.Errorf("launch %s returned %v, want %d: %s", tc.host, err, tc.code, out)
		}
	}
}

func TestClientSetupNeedsOnlyCheckout(t *testing.T) {
	d := newLab(t, "")
	d.put("atc.toml", "invalid config\n")
	// Private state inside a checkout is disallowed for coordination.
	d.env = append(d.env, "ATC_STATE_DIR="+d.root)
	d.expect(usage, "init")
	for _, action := range []string{"add", "remove"} {
		result := d.ok(action)
		if result["scope"] != "project" || result["client"] != "all" || len(obj(result["changes"])["changed"].([]any)) != 8 {
			t.Fatalf("unexpected result from %s: %v", action, result)
		}
		if action == "add" {
			for host, path := range map[string]string{
				"codex": ".codex/hooks.json", "claude": ".claude/settings.json",
				"droid": ".factory/hooks.json", "agy": ".agents/hooks.json",
			} {
				cmd := exec.Command(d.bin, "hooks", host)
				cmd.Dir, cmd.Env = d.root, d.env
				if preview, err := cmd.Output(); err != nil || string(preview) != d.get(path) {
					t.Fatalf("%s preview differs from installed file: %v", host, err)
				}
			}
		}
	}
	if d.get("atc.toml") != "invalid config\n" {
		t.Fatal("modified project policy")
	}
}
