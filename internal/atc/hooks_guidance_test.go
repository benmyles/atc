package atc

import (
	"fmt"
	"strings"
	"testing"
)

func TestNativeStoppedAndReplacedClientGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "work", "--owner", "Dev")
	start := M{"command": "atc --as Dev start 1"}
	replace := M{"command": "atc --as Dev start 1 --new"}
	edit := M{"file_path": "auth"}
	d.native("old", "PreToolUse", "Bash", "start", start, false)
	d.ok("--as", "Dev", "start", "1")
	d.native("old", "SessionEnd", "", "", nil, false)

	for _, msg := range []string{
		d.native("old", "PreToolUse", "Bash", "resume", start, true),
		d.native("old", "PreToolUse", "Bash", "replace", replace, true),
		d.native("old", "PreToolUse", "Edit", "edit", edit, true),
	} {
		if !strings.Contains(msg, "fresh") || !strings.Contains(msg, "atc --as Dev start TASK") ||
			strings.Contains(msg, "start TASK --new") || !strings.Contains(msg, "subagent") {
			t.Errorf("stopped client needs a fresh session: %s", msg)
		}
	}
	d.native("next", "PreToolUse", "Bash", "start", start, false)
	d.ok("--as", "Dev", "start", "1")
	d.native("next", "PreToolUse", "Edit", "edit", edit, false)
	before := d.ok("status")["claims"]
	for _, msg := range []string{
		d.native("old", "PreToolUse", "Bash", "try-again", replace, true),
		d.native("old", "PreToolUse", "Edit", "edit-again", edit, true),
	} {
		if !strings.Contains(msg, "current") || !strings.Contains(msg, "release") ||
			!strings.Contains(msg, "fresh") || !strings.Contains(msg, "atc --as Dev start TASK --new") {
			t.Errorf("replacement needs coordination: %s", msg)
		}
	}
	d.native("old", "SessionEnd", "", "", nil, false)
	if after := d.ok("status")["claims"]; encode(before) != encode(after) {
		t.Fatal("old client changed the replacement's claim")
	}
	d.ok("--as", "Dev", "release")
	d.native("replacement", "PreToolUse", "Bash", "replace", replace, false)
	session := d.ok("--as", "Dev", "start", "1", "--new")["session"]
	d.native("replacement", "PreToolUse", "Edit", "edit", edit, false)
	if obj(obj(d.ok("status")["claims"])["auth"])["session"] != session {
		t.Fatal("replacement failed to claim the file")
	}
}

func TestPendingReplacementAfterStopGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Dev", 1)
	d.ok("--as", "Dev", "claim", "auth")
	replace := M{"command": "atc --as Dev start 1 --new"}
	d.native("next", "PreToolUse", "Bash", "request", replace, false)
	d.expect(coordination, "--as", "Dev", "start", "1", "--new")
	d.ok("--as", "Dev", "stop")
	msg := d.native("next", "PreToolUse", "Bash", "status", M{"command": "atc --as Dev status"}, true)
	if !strings.Contains(msg, "pending") || !strings.Contains(msg, "atc --as Dev start TASK --new") {
		t.Error("pending replacement can still retry after stop", msg)
	}
	d.native("next", "PreToolUse", "Bash", "retry", replace, false)
	d.ok("--as", "Dev", "start", "1", "--new")
	d.native("next", "PreToolUse", "Edit", "edit", M{"file_path": "auth"}, false)
}

func TestNativeReminderExplainsAcknowledgement(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Dev", 1)
	status := M{"command": "atc --as Dev status"}
	d.native("client", "PreToolUse", "Bash", "status", status, false)
	before := d.ok("--as", "Dev", "inbox")
	seq := fmt.Sprint(obj(list(before["events"])[0])["seq"])
	notice := d.native("client", "PostToolUse", "Bash", "status", status, false)
	if !strings.Contains(notice, "atc --as Dev inbox --ack "+seq) || encode(before) != encode(d.ok("--as", "Dev", "inbox")) {
		t.Error("missing acknowledgment guidance or inbox changed", notice)
	}
	d.ok("--as", "Dev", "inbox", "--ack", seq)
	if got := d.native("client", "PostToolUse", "Bash", "again", status, false); strings.TrimSpace(got) != "{}" {
		t.Fatal("acknowledged reminder repeated", got)
	}
}

func TestNativeGuidanceBeforeStart(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "one", "--owner", "Dev")
	file := M{"file_path": "auth"}
	start := M{"command": "atc --as Dev start 1"}
	for _, msg := range []string{
		d.native("", "PreToolUse", "Bash", "bind", start, true),
		d.native("", "PreToolUse", "Edit", "edit", file, true),
	} {
		if !strings.Contains(msg, "claude") || !strings.Contains(msg, "session ID") {
			t.Error("missing native ID went undiagnosed", msg)
		}
	}
	if msg := d.native("client", "PreToolUse", "Edit", "early", file, true); !strings.Contains(msg, "atc --as WORKER start TASK") {
		t.Error("unbound native tool should request a worker label", msg)
	}
	d.native("client", "PreToolUse", "Bash", "bind", start, false)
	if msg := d.native("client", "PreToolUse", "Edit", "waiting", file, true); !strings.Contains(msg, "atc --as Dev start TASK") {
		t.Error("missing the pending worker's label", msg)
	}
	other := M{"command": "atc --as Other start 1"}
	if msg := d.native("client", "PreToolUse", "Bash", "wrong", other, true); !strings.Contains(msg, "Dev") || !strings.Contains(msg, "fresh") {
		t.Error("missing guidance for conflicting labels", msg)
	}
	d.ok("--as", "Dev", "start", "1")
	d.native("client", "PreToolUse", "Edit", "ready", file, false)
}

func TestNativeGitDenialCoversDisposableRepositories(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	msg := d.native("client", "PreToolUse", "Bash", "fixture", M{"command": "cd /tmp && git init private-example"}, true)
	if !strings.Contains(msg, "read-only") || !strings.Contains(msg, "test fixtures") ||
		!strings.Contains(msg, "atc") || strings.Contains(msg, "private-example") {
		t.Error("missing or unsafe guidance", msg)
	}
	d.native("client", "PreToolUse", "Bash", "inspect", M{"command": "git status"}, false)
}

func TestNativeCompoundCommandKeepsReplacementBinding(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Dev", 1)
	start := M{"command": "atc --as Dev start 1"}
	d.native("current", "PreToolUse", "Bash", "bind", start, false)
	// Multi-worker inspection cannot attach this observer to either label.
	inspect := M{"command": "atc --as Other status; atc --as Dev status"}
	d.native("next", "PreToolUse", "Bash", "look", inspect, false)
	mixed := M{"command": "atc --as Dev claim auth; atc --as Other release"}
	d.native("next", "PreToolUse", "Bash", "mixed", mixed, true)
	replace := M{"command": "atc --as Dev status && atc --as Dev start 1 --new"}
	d.native("next", "PreToolUse", "Bash", "replace", replace, false)
	d.ok("--as", "Dev", "status")
	id := d.ok("--as", "Dev", "start", "1", "--new")["session"]
	d.native("next", "PreToolUse", "Edit", "edit", M{"file_path": "auth"}, false)
	d.native("current", "SessionEnd", "", "", nil, false)
	if obj(obj(d.ok("status")["claims"])["auth"])["session"] != id {
		t.Fatal("an earlier inspection hid the replacement")
	}
}
