package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every ref, hook, checkout and simulated upstream is in the same
// disposable lab. Never rely on a real remote for these cases.
type deliveryLab struct {
	*lab
	upstream, dest, head, index string
}

func newDeliveryLab(t *testing.T, cfg string) *deliveryLab {
	d := newLab(t, cfg)
	test := &deliveryLab{lab: d, upstream: filepath.Join(d.base, "upstream.git"), dest: filepath.Join(d.base, "review")}
	d.git("init", "--bare", "-q", "--template=", test.upstream)
	d.git("remote", "add", "origin", test.upstream)
	d.git("config", "user.name", "Test Owner")
	d.git("config", "user.email", "owner@example.invalid")
	d.put("human", "staged\n")
	d.git("add", "human")
	d.put("human", "unstaged\n")
	test.head = d.git("rev-parse", "HEAD")
	test.index = d.get(".git/index")
	d.init()
	d.start("Owner", 1)
	d.commit("Owner", "auth", "reviewed\n")
	return test
}

func (d *deliveryLab) upstreamRefs() string {
	return d.git("--git-dir", d.upstream, "for-each-ref", "--format=%(refname) %(objectname)")
}
func (d *deliveryLab) assertCleanDelivery() {
	d.t.Helper()
	if d.git("rev-parse", "HEAD") != d.head || d.get(".git/index") != d.index || d.get("human") != "unstaged\n" || d.get("auth") != "reviewed\n" {
		d.t.Fatal("delivery changed live input")
	}
	if pending := d.ok("status")["pending"]; pending != "" {
		d.t.Fatal("leaked operation", pending)
	}
}
func (d *deliveryLab) exportArgs() []string {
	return []string{"export", "--task", "1", "--dest", d.dest, "--branch", "review/one"}
}
func (d *deliveryLab) publishArgs(export string) []string {
	return []string{"publish", "--export", export, "--remote", "origin", "--branch", "review/one"}
}

func TestExportStopsAtLateTaskBlocker(t *testing.T) {
	for _, phase := range []string{"delivery-intent", "export-hook"} {
		t.Run(phase, func(t *testing.T) {
			d := newDeliveryLab(t, policy)
			if phase == "export-hook" {
				// The checkout already exists when a pre-commit hook
				// runs. Preserve the worktree, but do not attach a ref.
				hook := filepath.Join(d.root, ".git", "hooks", "pre-commit")
				if err := os.MkdirAll(filepath.Dir(hook), 0700); err != nil {
					t.Fatal(err)
				}
				err := os.WriteFile(hook, []byte(`#!/bin/sh
touch "$HOME/paused-export-hook" || exit 3
for i in $(seq 1000); do
    test ! -e "$HOME/resume-export-hook" || exit 0
    sleep .02
done
exit 4
`), 0700)
				if err != nil {
					t.Fatal(err)
				}
			}
			args := d.exportArgs()
			p := d.ok(append(args, "--preview")...)
			r := d.pausedCommand(phase, func() { d.ok("task", "ask", "1", "Hold this review") }, append(args, "--apply", p["plan"].(string))...)
			if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "Hold this review") {
				t.Errorf("export passed a blocker: %s", r.output)
			}
			if ref := d.git("for-each-ref", "--format=%(refname)", "refs/heads/review"); ref != "" {
				t.Errorf("created unapproved ref %s", ref)
			}
			if _, err := os.Stat(d.dest); phase == "delivery-intent" && !os.IsNotExist(err) || phase == "export-hook" && err != nil {
				t.Error("unexpected partial checkout", err)
			}
			d.assertCleanDelivery()
		})
	}
}

func TestPublishChecksLastApprovalBeforeSending(t *testing.T) {
	for _, change := range []string{"question", "policy", "stop", "preserve-final", "invalidate-final"} {
		t.Run(change, func(t *testing.T) {
			d := newDeliveryLab(t, policy)
			ex := d.apply(d.exportArgs()...)
			id := ex["export"].(string)
			pub := d.publishArgs(id)
			d.expect(prerequisite, append(pub, "--preview")...)
			args := []string{"check", "all", "--export", id, "--wait"}
			if strings.HasSuffix(change, "-final") {
				args = append(args, "--final")
			}
			d.ok(args...)
			if change == "stop" {
				se := d.ok("--as", "Owner", "start", "1")["session"].(string)
				pub = append([]string{"--as", "Owner", "--session", se}, pub...)
			}
			approval := d.ok(append(pub, "--preview")...)
			apply := append(pub, "--apply", approval["plan"].(string), "--request-id", "delivery-1")
			result := d.pausedCommand("publish-before", func() {
				switch change {
				case "question":
					d.ok("task", "ask", "1", "Please hold the export")
				case "policy":
					d.put("atc.toml", policy+"\n# updated\n")
				case "stop":
					d.ok("--as", "Owner", "stop")
				case "preserve-final":
					d.ok("task", "note", "1", "Continue as approved")
				case "invalidate-final":
					d.ok("task", "ask", "1", "Check a detail")
					d.ok("task", "answer", "1", "Resolved after the final")
				}
			}, apply...)
			d.assertCleanDelivery()
			if change == "preserve-final" {
				tip := obj(ex["candidate"])["commit"]
				if result.err != nil || result.code != 0 || d.upstreamRefs() != fmt.Sprint("refs/heads/review/one ", tip) {
					t.Fatal(string(result.output), d.upstreamRefs())
				}
				if again := d.ok(apply...); encode(again) != encode(result.data) {
					t.Fatal("idempotent reply changed", again)
				}
				return
			}
			if got := d.upstreamRefs(); got != "" {
				t.Errorf("upstream changed after %s: %s", change, got)
			}
			if result.err != nil || result.code != coordination {
				t.Errorf("unexpected status: %s", result.output)
			}
		})
	}
}

func TestPublicationRechecksExactExportReceipts(t *testing.T) {
	for _, code := range []int{0, 1} {
		t.Run(fmt.Sprintf("newer-exit-%d", code), func(t *testing.T) {
			barrier := t.TempDir()
			d := newDeliveryLab(t, fmt.Sprintf(`
[checks.all]
command = ["sh", "-ec", 'if test -f "$1/again"; then touch "$1/started"; while test ! -f "$1/release"; do sleep .02; done; exit %d; fi', "check", %q]
timeout_seconds = 30
`, code, barrier))
			id := d.apply(d.exportArgs()...)["export"].(string)
			check := []string{"check", "all", "--export", id}
			d.ok(append(check, "--wait")...)
			pub := d.publishArgs(id)
			approval := d.ok(append(pub, "--preview")...)
			signal := func(name string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(barrier, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			signal("again")
			second := requestID(d.ok(check...))
			defer signal("release")
			waitFile(t, filepath.Join(barrier, "started"))
			result := d.pausedCommand("publish-before", func() {
				signal("release")
				d.expect(code, "wait", second)
			}, append(pub, "--apply", approval["plan"].(string))...)
			if result.err != nil || result.code != coordination || d.upstreamRefs() != "" {
				t.Fatal("sent with superseded evidence", string(result.output), d.upstreamRefs())
			}
			d.assertCleanDelivery()
			if code == 0 {
				fresh := d.ok(append(pub, "--preview")...)
				if fresh["plan"] == approval["plan"] {
					t.Fatal("approved IDs did not change")
				}
				d.ok(append(pub, "--apply", fresh["plan"].(string))...)
			} else {
				d.expect(prerequisite, append(pub, "--preview")...)
			}
		})
	}
}

// Once Git has confirmed a write, a worker stop should not strand the
// operation in an ambiguous phase. Journal the exact confirmed result.
func TestDeliveryRecordsConfirmationAfterSessionStop(t *testing.T) {
	d := newDeliveryLab(t, policy)
	complete := func(point string, args []string) M {
		t.Helper()
		token := d.ok("--as", "Owner", "start", "1")["session"].(string)
		cmd := append([]string{"--as", "Owner", "--session", token}, args...)
		approval := d.ok(append(cmd, "--preview")...)
		result := d.pausedCommand(point, func() { d.ok("--as", "Owner", "stop") }, append(cmd, "--apply", approval["plan"].(string), "--request-id", point)...)
		if result.code != 0 || result.err != nil {
			t.Fatalf("%s failed after Git success: %s", point, result.output)
		}
		d.assertCleanDelivery()
		d.expect(coordination, "--as", "Owner", "--session", token, "claim", "other")
		return result.data
	}
	ex := complete("export-created", d.exportArgs())
	id := ex["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	pub := complete("publish-after", d.publishArgs(id))
	tip := obj(ex["candidate"])["commit"]
	if obj(pub["published"])["commit"] != tip || d.upstreamRefs() != fmt.Sprint("refs/heads/review/one ", tip) {
		t.Fatal(pub, d.upstreamRefs())
	}
}
