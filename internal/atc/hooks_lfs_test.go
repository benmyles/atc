package atc

import (
	"strings"
	"testing"
)

func TestNativeWriteRetainsOriginThroughLFSCleaning(t *testing.T) {
	d := newLab(t, policy)
	const source, data = "art/sample", "ordinary draft bytes\n"
	pointer := examplePointer(data)
	d.put(source, pointer)
	d.git("add", "art")
	d.git("commit", "-qm", "ordinary pointer example")
	d.init()
	d.start("Author", 1)
	d.start("Other", 2)
	d.put(".git/info/exclude", "art/.gitattributes\n")
	d.put("art/.gitattributes", "sample filter=lfs -text\n")
	d.native("editor", "PreToolUse", "Bash", "bind", M{"command": "atc --as Author status"}, false)
	file := M{"file_path": source}
	d.native("editor", "PreToolUse", "Edit", "change", file, false)
	d.put(source, data)
	d.native("editor", "PostToolUse", "Edit", "change", file, false)

	// The live filter projects the observed edit to the same blob as the
	// ordinary baseline. Restoring the source must not erase its origin.
	d.ok("--as", "Other", "claim", "other")
	d.put("other", d.get(source))
	d.put(source, pointer)
	for _, args := range [][]string{{"--preview"}, {"-m", "unreviewed move"}} {
		got := d.expect(coordination, append([]string{"--as", "Other", "checkpoint", "other"}, args...)...)
		if !strings.Contains(encode(got), "task 1") || !strings.Contains(encode(got), source) {
			t.Fatal("lost native tool observation of the original draft", got)
		}
	}
	d.assertGen(0)
	d.put("other", "independent change\n")
	d.ok("--as", "Other", "checkpoint", "other", "-m", "independent edit")
	d.assertGen(1)
}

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
	var observed string
	if err := d.receiptDB().QueryRow("SELECT json_extract(stamp,'$.lfs') FROM observations WHERE path=?", path).Scan(&observed); err != nil || observed != "expanded" {
		t.Errorf("post-write lost live LFS representation: %q, %v", observed, err)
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
