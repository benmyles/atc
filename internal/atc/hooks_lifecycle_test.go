package atc

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// Feed native envelopes through the same CLI the installed hooks use.
func (d *lab) native(session, event, tool, call string, args M, deny bool) string {
	d.t.Helper()
	body := M{"session_id": session, "hook_event_name": event, "tool_name": tool, "tool_input": args, "tool_use_id": call, "cwd": d.root}
	cmd := exec.Command(d.bin, "hook", "claude")
	cmd.Env, cmd.Dir, cmd.Stdin = d.env, d.root, strings.NewReader(encode(body))
	data, err := cmd.CombinedOutput()
	if err != nil || !json.Valid(data) || bytes.Contains(data, []byte(`"permissionDecision":"deny"`)) != deny {
		d.t.Fatalf("%s %s %s want deny=%t: %v %s", session, event, tool, deny, err, data)
	}
	return string(data)
}

func TestNativeStartHonorsTrailingWorker(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "trailing", "--owner", "Worker")
	d.native("client", "PreToolUse", "Bash", "start", M{"command": "atc start 1 --as Worker"}, false)
	session := d.ok("start", "1", "--as", "Worker")["session"]
	d.native("client", "PreToolUse", "Edit", "edit", M{"file_path": "auth"}, false)
	if c := obj(obj(d.ok("status")["claims"])["auth"]); c["session"] != session || c["worker"] != "Worker" {
		t.Fatal("claim not attached to the requested worker", c)
	}
}

func TestHookInboxAndDraftGuidanceUseBoundLabel(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "one", "--owner", "Dev")
	d.native("client", "PreToolUse", "Bash", "start", M{"command": "atc --as Dev start 1"}, false)
	d.ok("--as", "Dev", "start", "1")
	d.ok("task", "note", "1", "team note for Dev", "--to", "Dev")
	file := M{"file_path": "auth"}
	d.native("client", "PreToolUse", "Edit", "change", file, false)
	d.put("auth", "unfinished\n")
	notice := d.native("client", "PostToolUse", "Edit", "change", file, false)
	if !strings.Contains(notice, "atc --as Dev inbox") || strings.Contains(notice, "team note for Dev") {
		t.Error("reminder did not point to the bound worker", notice)
	}
	if len(taskNoteEvents(d.ok("inbox"))) != 0 || len(taskNoteEvents(d.ok("--as", "Dev", "inbox"))) != 1 {
		t.Fatal("wrong notice recipient")
	}
	d.ok("--as", "Dev", "release")
	fail := d.expect(coordination, "--as", "Dev", "checkpoint", "auth", "-m", "save")
	for _, cmd := range []string{"atc --as Dev read FILE", "atc --as Dev claim --review FILE"} {
		if !strings.Contains(encode(fail), cmd) {
			t.Error("missing worker label", cmd, fail)
		}
	}
	d.ok("--as", "Dev", "read", "auth")
	d.ok("--as", "Dev", "claim", "--review", "auth")
	d.ok("--as", "Dev", "checkpoint", "auth", "-m", "save")
}

func TestFreshNativeClientCanStartNewSession(t *testing.T) {
	for _, old := range []bool{false, true} {
		name := "from-shell"
		if old {
			name = "from-bound-editor"
		}
		t.Run(name, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("Staff", 1)
			if old {
				d.native("original", "PreToolUse", "Bash", "a", M{"command": "atc --as Staff status"}, false)
			}
			d.native("next", "PreToolUse", "Bash", "new", M{"command": "atc --as Staff start 1 --new"}, false)
			// An unrelated start by the incumbent must not activate a
			// replacement hook that is waiting for a different session.
			original := d.ok("--as", "Staff", "start", "1")["session"]
			file := M{"file_path": "auth"}
			d.native("next", "PreToolUse", "Edit", "too-soon", file, true)
			replacement := d.ok("--as", "Staff", "start", "1", "--new")["session"]
			if original == replacement {
				t.Fatal("session did not change")
			}
			d.native("next", "PreToolUse", "Edit", "edit", file, false)
			if old {
				d.native("original", "SessionEnd", "", "", nil, false)
				d.native("original", "PreToolUse", "Bash", "late", M{"command": "atc --as Staff release"}, true)
			}
			if obj(obj(d.ok("status")["claims"])["auth"])["session"] != replacement {
				t.Fatal("wrong session")
			}
			d.native("next", "SessionEnd", "", "", nil, false)
			if len(obj(d.ok("status")["claims"])) != 0 {
				t.Fatal("new editor did not release the claim")
			}
		})
	}
}

func TestStoppedUnstartedEditorCannotReattach(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "one", "--owner", "Staff")
	bind := M{"command": "atc --as Staff start 1"}
	d.native("abandoned", "PreToolUse", "Bash", "before", bind, false)
	d.native("abandoned", "SessionEnd", "", "", nil, false)
	d.ok("--as", "Staff", "start", "1")
	d.native("abandoned", "PreToolUse", "Bash", "late", bind, true)
	d.native("active", "PreToolUse", "Bash", "current", bind, false)
	d.native("abandoned", "SessionEnd", "", "", nil, false)
	d.native("active", "PreToolUse", "Edit", "edit", M{"file_path": "auth"}, false)
}

func TestNativeReplacementCanWaitForFormerWorkerToStop(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Staff", 1)
	bind := M{"command": "atc --as Staff start 1"}
	replace := M{"command": "atc --as Staff start 1 --new"}
	d.native("incumbent", "PreToolUse", "Bash", "bind", bind, false)
	d.native("incumbent", "PreToolUse", "Bash", "wrong-client", replace, true)
	d.ok("--as", "Staff", "claim", "auth")
	d.native("replacement", "PreToolUse", "Bash", "request", replace, false)
	d.expect(coordination, "--as", "Staff", "start", "1", "--new")
	d.native("incumbent", "SessionEnd", "", "", nil, false)
	d.native("replacement", "PreToolUse", "Bash", "retry", replace, false)
	d.ok("--as", "Staff", "start", "1", "--new")
	d.native("replacement", "PreToolUse", "Edit", "fresh", M{"file_path": "auth"}, false)
	d.native("incumbent", "PreToolUse", "Bash", "old", bind, true)
}
