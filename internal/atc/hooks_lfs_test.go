package atc

import (
	"strings"
	"testing"
)

func TestLFSLateHookIgnoresReplacementBytes(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	d.start("Artist", 1)
	d.native("editor", "PreToolUse", "Bash", "bind", M{"command": "atc --as Artist start 1"}, false)
	const path = "art/data.bin"
	const malformed = "version https://git-lfs.github.com/spec/v1\ninvalid\n"
	file := M{"file_path": path}
	after := func(call string) string {
		return d.native("editor", "PostToolUse", "Edit", call, file, false)
	}
	notice := func() string {
		return d.native("editor", "PostToolUse", "Bash", "inspect", M{"command": "pwd"}, false)
	}
	d.native("editor", "PreToolUse", "Edit", "old", file, false)
	d.ok("--as", "Artist", "release")
	d.native("editor", "PreToolUse", "Edit", "current", file, false)
	d.put(path, malformed)
	// The old call and a missing pre-tool event must not inspect the new
	// generation. A real callback must still diagnose a malformed pointer.
	for _, id := range []string{"old", "unknown"} {
		if got := after(id); got != notice() {
			t.Errorf("stale %s callback inspected replacement bytes: %s", id, got)
		}
	}
	if got := after("current"); !strings.Contains(got, "Git LFS") {
		t.Fatal("missed malformed LFS input in the current edit", got)
	}
	d.put(path, "repaired\n")
	d.native("editor", "PreToolUse", "Edit", "repair", file, false)
	if got := after("repair"); got != notice() {
		t.Fatal("valid replacement edit failed", got)
	}
	d.put(path, malformed)
	if got := after("repair"); got != notice() {
		t.Error("replay inspected later bytes", got)
	}
	d.put(path, "repaired\n")
	writes := 0
	for _, event := range list(d.ok("events")["events"]) {
		if obj(event)["action"] == "write" {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("got %d write observations, want only the repaired asset", writes)
	}
	d.ok("--as", "Artist", "checkpoint", path, "-m", "repair asset")
}
