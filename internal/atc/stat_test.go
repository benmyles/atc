package atc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentDiffStat(t *testing.T) {
	d := newLab(t, policy)
	d.put("human", "human-only\n")
	d.git("add", "human")
	d.init()
	d.ok("task", "add", "shared", "--owner", "W1", "--collaborator", "W2")
	session := d.ok("--as", "W1", "start", "1")["session"].(string)
	d.ok("--as", "W2", "start", "1")
	d.ok("--as", "W2", "claim", "other")
	d.put("other", "peer-only\n")
	stat := func(args ...string) M {
		t.Helper()
		m := d.ok(args...)
		if m["diff"] != nil || strings.Contains(encode(m), "only") {
			t.Fatal("summary exposed source text", m)
		}
		return obj(m["stat"])
	}
	if len(list(stat("--as", "W1", "diff", "--mine", "--stat")["files"])) != 0 {
		t.Fatal("empty selection widened")
	}
	const odd = "-new\tline\nwith spaces"
	d.ok("--as", "W1", "claim", "--resource", "generator", "--", "auth", "remove me", odd, "logo", "dashboard")
	d.put("auth", "local-only\nanother line\n")
	d.put(odd, "new-only\n")
	d.put("logo", "\x00private")
	if err := os.Remove(filepath.Join(d.root, "remove me")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(d.root, "dashboard"), 0755); err != nil {
		t.Fatal(err)
	}
	own := stat("--as", "W1", "diff", "--mine", "--stat")
	if len(list(own["files"])) != 5 || own["additions"] != float64(3) || own["deletions"] != float64(2) || own["binary_files"] != float64(1) {
		t.Fatal(own)
	}
	for i, path := range []string{odd, "auth", "dashboard", "logo", "remove me"} {
		f := obj(list(own["files"])[i])
		if f["path"] != path || f["binary"] != (path == "logo") || (f["additions"] == nil) != (path == "logo") {
			t.Fatal(f)
		}
	}
	if len(list(stat("diff", "--task", "1", "--live", "--stat")["files"])) != 6 {
		t.Fatal("shared scope")
	}
	if len(list(stat("diff", "--stat")["files"])) != 7 {
		t.Fatal("full scope")
	}
	d.expect(coordination, "--as", "W1", "diff", "--mine", "--stat", "auth", "other")
	d.expect(coordination, "--as", "W1", "--session", "stale", "diff", "--mine", "--stat")
	d.expect(prerequisite, "diff", "--task", "1", "--stat")
	d.expect(usage, "diff", "--mine", "--task", "1", "--stat")
	cmd := exec.Command(d.bin, "--as", "W1", "--session", session, "diff", "--mine", "--stat")
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, part := range []string{"5 files changed", "3 insertions", "2 deletions", "binary", "auth", `-new\tline\nwith spaces`} {
		if !strings.Contains(string(out), part) {
			t.Fatalf("missing %q in %s", part, out)
		}
	}
	for _, part := range []string{"only", "other", "human", "private", "generator", "@@", "diff --git"} {
		if strings.Contains(string(out), part) {
			t.Fatalf("unexpected %q in %s", part, out)
		}
	}
	d.assertGen(0)
	d.ok("--as", "W1", "checkpoint", "auth", "-m", "First")
	d.ok("--as", "W1", "release")
	post := stat("--as", "W1", "diff", "--mine", "--stat", "--", odd)
	if len(list(post["files"])) != 1 || post["additions"] != float64(1) {
		t.Fatal(post)
	}
	saved := stat("diff", "--task", "1", "--stat")
	if saved["additions"] != float64(2) || saved["deletions"] != float64(1) || len(list(saved["files"])) != 1 ||
		encode(saved) != encode(stat("show", "1.1", "--stat")) {
		t.Fatal(saved)
	}
	if len(list(stat("diff", "--task", "1", "--stat", "other")["files"])) != 0 {
		t.Fatal("path selection widened")
	}
	if d.git("show", ":human") != "human-only" {
		t.Fatal("staged file changed")
	}
	d.assertGen(1)
}
