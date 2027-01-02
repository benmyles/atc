package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuickAndPinnedProfileWithSameName(t *testing.T) {
	d := newLab(t, `[quick]
cwd = "web"
command = ["cat", "value"]
[checks.quick]
cwd = "web"
command = ["cat", "value"]
inputs = ["web"]
`)
	d.put("web/value", "base\n")
	d.git("add", "web/value")
	d.git("commit", "-qm", "web fixture")
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "web/value")
	d.put("web/value", "draft\n")
	if live := d.ok("--as", "A", "quick"); live["verified"] != false || live["stdout"] != "draft\n" {
		t.Fatal("quick missed the live draft")
	}
	id := requestID(d.ok("check", "quick", "--workspace", "--wait"))
	if d.ok("logs", id)["log"] != "base\n" {
		t.Fatal("pinned quick check saw live changes")
	}
	final := []string{"check", "quick", "--workspace", "--final"}
	if msg := encode(d.expect(coordination, final...)["error"]); !strings.Contains(msg, "claim") {
		t.Errorf("final failed to identify outstanding claim: %s", msg)
	}
	d.ok("--as", "A", "checkpoint", "web/value", "-m", "Save web change")
	d.put("web/tmp.scratch", "ignored\n")
	if msg := encode(d.expect(coordination, final...)["error"]); !strings.Contains(msg, "web/tmp.scratch") {
		t.Errorf("root-relative input ignored with cwd set: %s", msg)
	}
	if err := os.Remove(filepath.Join(d.root, "web/tmp.scratch")); err != nil {
		t.Fatal(err)
	}
	id = requestID(d.ok(final...))
	if d.ok("logs", id)["log"] != "draft\n" {
		t.Fatal("final missed the checkpointed change")
	}
}

func TestCheckProfileDiscoveryAndRecovery(t *testing.T) {
	const quick = "[quick]\ncommand=[\"cat\",\"auth\"]\n"
	d := newLab(t, quick)
	d.init()
	if names := encode(d.ok("doctor")["checks"]); names != "[]" {
		t.Errorf("quick-only policy returned %s for checks", names)
	}
	for _, name := range []string{"all", "quick"} {
		msg := encode(d.expect(prerequisite, "check", name)["error"])
		if !strings.Contains(msg, "[checks.NAME]") || !strings.Contains(msg, "atc quick") {
			t.Errorf("quick-only policy lacks a recovery path: %s", msg)
		}
	}
	if len(list(d.ok("jobs")["jobs"])) != 0 {
		t.Fatal("queued a check without a pinned profile")
	}
	if live := d.ok("quick"); live["verified"] != false || live["stdout"] != "old\n" {
		t.Fatal("wrong live feedback", live["verified"])
	}
	d.put("atc.toml", "[checks.unit]\ncommand=[\"true\"]\n[checks.quick]\ncommand=[\"cat\",\"auth\"]\n")
	d.ok("trust", "--digest", d.ok("doctor")["config_digest"].(string))
	d.put("auth", "draft\n")
	d.expect(prerequisite, "quick")
	if msg := encode(d.expect(prerequisite, "check", "all")["error"]); !strings.Contains(msg, "quick, unit") {
		t.Errorf("missing sorted alternatives: %s", msg)
	}
	id := requestID(d.ok("check", "quick", "--workspace", "--wait"))
	if d.ok("logs", id)["log"] != "old\n" {
		t.Fatal("pinned quick profile saw a draft")
	}
}

func TestQuickPolicyChangeGuidesReview(t *testing.T) {
	d := newLab(t, policy)
	d.ok("init")
	d.ok("task", "add", "test", "--owner", "A")
	review := func() string {
		t.Helper()
		diagnosis := d.ok("doctor")
		start := d.ok("--as", "A", "start", "1")
		for _, m := range []M{diagnosis, start} {
			if m["quick_available"] != false || !strings.Contains(fmt.Sprint(m["quick_issue"]), "atc doctor") {
				t.Errorf("missing policy review advice: %v", m["quick_issue"])
			}
		}
		d.expect(prerequisite, "--as", "A", "quick")
		return diagnosis["config_digest"].(string)
	}
	first := review()
	d.ok("trust", "--digest", first)
	d.ok("--as", "A", "quick")
	d.put("atc.toml", policy+"\n# Review this revision too\n")
	second := review()
	if msg := encode(d.expect(coordination, "trust", "--digest", first)["error"]); !strings.Contains(msg, "atc doctor") {
		t.Errorf("stale approval lacks recovery path: %s", msg)
	}
	d.expect(prerequisite, "--as", "A", "quick")
	d.ok("trust", "--digest", second)
	if m := d.ok("--as", "A", "start", "1"); m["quick_available"] != true || m["quick_issue"] != nil {
		t.Error("reviewed policy did not restore live feedback")
	}
	d.ok("--as", "A", "quick")
}
