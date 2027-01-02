package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeliverySelectorsAndApprovals(t *testing.T) {
	d := newDeliveryLab(t, policy)
	require := func(reply M, parts ...string) {
		t.Helper()
		msg := obj(reply["error"])["message"].(string)
		for _, part := range parts {
			if !strings.Contains(msg, part) {
				t.Errorf("missing %q in %q", part, msg)
			}
		}
	}
	require(d.expect(usage, "export", "--preview"), "--task")
	require(d.expect(usage, "publish", "--preview"), "--task", "--export")
	require(d.expect(usage, "publish", "--task", "1", "--export", "1", "--preview"), "--task", "--export")
	require(d.expect(prerequisite, "publish", "--task", "1", "--preview"), "atc export --task 1 --preview")
	require(d.expect(prerequisite, "check", "all", "--export", "1"), "--export", "--task")
	require(d.expect(prerequisite, "publish", "--export", "1", "--preview"), "--export", "--task")
	require(d.expect(coordination, "export", "--task", "1", "--dest", filepath.Join(d.base, "missing", "new"), "--preview"), "--dest", "parent")
	exp := d.exportArgs()
	preview := d.ok(append(exp, "--preview")...)
	nested := obj(obj(preview["review"])["export"])["id"].(string)
	require(d.expect(coordination, append(exp, "--apply", nested)...), "--preview", "top-level plan")
	if _, err := os.Stat(d.dest); !os.IsNotExist(err) {
		t.Fatal("used an inner ID for export approval")
	}
	ex := d.ok(append(exp, "--apply", preview["plan"].(string))...)
	id := ex["export"].(string)
	require(d.expect(prerequisite, "publish", "--export", preview["plan"].(string), "--preview"), "top-level export")
	d.ok("check", "all", "--task", "1", "--wait")
	require(d.expect(prerequisite, "publish", "--task", "1", "--preview"), "atc check all --export "+id+" --wait")
	d.ok("check", "all", "--export", id, "--wait")
	pub := d.ok("publish", "--task", "1", "--preview")
	if pub["plan"] != d.ok("publish", "--export", id, "--preview")["plan"] {
		t.Fatal("task and exact export selected different candidates")
	}
	require(d.expect(coordination, "publish", "--task", "1", "--apply", id), "--preview", "top-level plan")
	if d.upstreamRefs() != "" {
		t.Fatal("an export ID authorized publication")
	}
	d.assertCleanDelivery()
}

func TestExportCheckGuidanceForStack(t *testing.T) {
	allow := filepath.Join(t.TempDir(), "allow")
	d := newDeliveryLab(t, fmt.Sprintf(`[checks.all]
command = ["true"]
[checks.lint]
command = ["test", "-f", %q]
`, allow))
	d.ok("task", "add", "Second", "--owner", "Next", "--check", "lint", "--check", "all")
	d.ok("--as", "Next", "start", "2")
	d.commit("Next", "other", "stacked\n")
	d.apply("depends", "2", "1")
	ex := d.apply("export", "--task", "2")
	id := ex["export"].(string)
	all := "atc check all --export " + id + " --wait"
	lint := "atc check lint --export " + id + " --wait"
	if encode(ex["check_commands"]) != encode([]string{all, lint}) {
		t.Fatalf("expected exact export checks in stack order, got %v", ex["check_commands"])
	}
	d.ok(strings.Fields(all)[1:]...)
	failed := requestID(d.expect(assertion, strings.Fields(lint)[1:]...))
	pub := []string{"publish", "--task", "2", "--preview"}
	msg := encode(d.expect(prerequisite, pub...)["error"])
	for _, want := range []string{"failed", "atc logs " + failed, lint} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
	if err := os.WriteFile(allow, nil, 0600); err != nil {
		t.Fatal(err)
	}
	d.ok(strings.Fields(lint)[1:]...)
	fresh := requestID(d.ok("check", "all", "--export", id, "--final"))
	d.ok(pub...)
	d.ok("task", "add", "Unrelated")
	msg = encode(d.expect(prerequisite, pub...)["error"])
	if !strings.Contains(msg, "atc receipt "+fresh) || !strings.Contains(msg, "coordination changed") || !strings.Contains(msg, all+" --final") {
		t.Errorf("missing stale check reason: %s", msg)
	}
	d.ok(strings.Fields(all + " --final")[1:]...)
	d.ok(pub...)
	if d.upstreamRefs() != "" {
		t.Fatal("publication preview changed remote")
	}
	d.assertCleanDelivery()
}
