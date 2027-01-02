package atc

import (
	"strings"
	"testing"
)

// A shell expansion such as -- "${paths[@]}" leaves a bare separator
// when the array is empty. It must not widen a scoped operation.
func TestEmptyExplicitSelectionKeepsClaims(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Editor", 1)
	d.ok("--as", "Editor", "claim", "--resource", "renderer", "--", "auth", "dashboard")
	d.put("auth", "reviewed\n")
	d.put("dashboard", "unfinished\n")
	before := d.ok("status")
	for _, args := range [][]string{
		{"release", "--"}, {"renew", "--"}, {"checkpoint", "--preview", "--"},
		{"checkpoint", "-m", "intended subset", "--"},
	} {
		rejected := d.expect(usage, append([]string{"--as", "Editor"}, args...)...)
		if !strings.Contains(obj(rejected["error"])["message"].(string), "empty file selection") {
			t.Error(rejected)
		}
		after := d.ok("status")
		if encode(before["claims"]) != encode(after["claims"]) || after["generation"] != before["generation"] || len(obj(after["drafts"])) > 0 {
			t.Fatal("an empty selection changed ownership or history")
		}
	}
	d.ok("--as", "Editor", "diff", "--mine", "--", "auth")
	d.ok("--as", "Editor", "checkpoint", "-m", "reviewed", "--", "auth")
	d.ok("--as", "Editor", "release", "--resource", "renderer")
	claims := obj(d.ok("status")["claims"])
	if len(claims) != 1 || claims["dashboard"] == nil {
		t.Fatal(claims)
	}
	d.ok("--as", "Editor", "renew")
	d.ok("--as", "Editor", "release")
	if drafts := obj(d.ok("status")["drafts"]); len(drafts) != 1 || drafts["dashboard"] == nil {
		t.Fatal(drafts)
	}
}

func TestEmptyExplicitClientListKeepsScope(t *testing.T) {
	for _, cmd := range []string{"add", "remove", "install", "uninstall"} {
		// Check at the parser so no user-level file could be touched.
		if _, err := parse([]string{cmd, "--"}); exit(err) != usage || !strings.Contains(err.Error(), "empty client selection") {
			t.Errorf("%s -- would fall back to a wider scope: %v", cmd, err)
		}
		for _, args := range [][]string{{cmd}, {cmd, "--", "codex"}, {cmd, "codex", "--"}} {
			if _, err := parse(args); err != nil {
				t.Error(args, err)
			}
		}
	}
}

func TestHelpExamplesKeepChosenWorker(t *testing.T) {
	d := newLab(t, "")
	const team = "Ops-17"
	for _, topic := range []string{"read", "claim", "start", "release", "checkpoint", "task note", "task answer", "renew", "handoff", "done"} {
		parts := strings.Fields(topic)
		for _, args := range [][]string{
			append([]string{"--as", team, "--session", "private-session", "help"}, parts...),
			append(append([]string{}, parts...), "--as="+team, "--help"),
		} {
			m := d.ok(args...)
			text := m["help"].(string)
			if m["topic"] != topic || !strings.Contains(text, "atc --as "+team+" ") || strings.Contains(text, "private-session") || strings.Contains(text, "--as W1") {
				t.Errorf("wrong label or leaked session in %s", topic)
			}
		}
	}
	// Guides are also the source used to verify an installation. Keep
	// their bytes unchanged, even when help was invoked with a label.
	for _, role := range []string{"setup", "lead", "worker"} {
		if d.ok("--as", team, "help", role)["help"] != d.ok("help", role)["help"] {
			t.Fatal("changed bundled skill", role)
		}
	}
	if got := d.ok("--as", "Finisher", "help", "handoff")["help"].(string); strings.Contains(got, "--to Finisher") {
		t.Fatal("example handed a task to its own owner")
	}
	if got := d.ok("--as", "lead", "help", "task", "note")["help"].(string); strings.Contains(got, "--to lead") {
		t.Fatal("example addressed a progress note to the sender")
	}
}
