package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartReportsOnlyUnresolvedTaskChecks(t *testing.T) {
	pass := filepath.Join(t.TempDir(), "fixed")
	d := newLab(t, policy+fmt.Sprintf(`
[checks.flaky]
command = ["sh","-c",'test -f "$1" || { echo "error: retry after repair"; exit 42; }',"check",%q]
`, pass))
	d.init()
	d.start("A", 1)
	d.commit("A", "dashboard", "exit 9\n")
	d.expect(assertion, "check", "all", "--task", "1", "--wait")
	tip := d.commit("A", "dashboard", "exit 0\n")
	d.ok("check", "all", "--task", "1", "--wait")
	resumed := func(worker string) M { return d.ok("--as", worker, "start", "1") }
	clear := func(worker string) {
		t.Helper()
		if got := resumed(worker)["failure"]; got != nil {
			t.Errorf("stale failure revived: %v", got)
		}
	}
	clear("A")
	unresolved := d.expect(assertion, "check", "flaky", "--task", "1", "--wait")
	// Replaying old work and running a different profile must not hide
	// the one task check that still needs attention.
	d.expect(assertion, "check", "all", "--checkpoint", "1.1", "--wait")
	d.ok("check", "lint", "--task", "1", "--wait")
	d.ok("--as", "A", "handoff", "1", "--to", "B", "--note", "Reread diagnostics")
	failed := obj(resumed("B")["failure"])
	if failed["commit"] != tip["commit"] || failed["profile"] != "flaky" || fmt.Sprint(failed["request"]) != requestID(unresolved) {
		t.Errorf("wrong failure for replacement owner: %v", failed)
	} else if text := d.ok("logs", fmt.Sprint(failed["request"]))["log"].(string); !strings.Contains(text, "retry after repair") {
		t.Fatal(text)
	}
	if err := os.WriteFile(pass, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	d.ok("check", "flaky", "--task", "1", "--wait")
	clear("B")
	if saved := d.ok("receipt", requestID(unresolved)); obj(obj(saved["receipt"])["result"])["outcome"] != "failed" {
		t.Fatal(saved)
	}
}

func TestOneRelevantNoticePerFailedJob(t *testing.T) {
	for _, tc := range []struct {
		name, second string
		advance      bool
		want         int
	}{
		{"two reviewers", "Lead2", false, 1},
		{"owner also reviewing", "Owner", false, 0},
		{"historical", "Lead2", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newLab(t, "")
			d.barrier()
			d.init()
			d.start("Owner", 1)
			// Handle the separate assignment notice before checking
			// the inbox delivered by the runner.
			for _, e := range list(d.ok("--as", "Owner", "inbox")["events"]) {
				if obj(e)["action"] != "task" {
					t.Fatal(e)
				}
				d.ok("--as", "Owner", "inbox", "--ack", fmt.Sprint(obj(e)["seq"]))
			}
			d.commit("Owner", "auth", "fails\n")
			one := requestID(d.ok("--as", "Reviewer", "check", "pause", "--task", "1"))
			d.paused()
			defer d.unblock()
			two := requestID(d.ok("--as", tc.second, "check", "pause", "--task", "1"))
			if tc.advance {
				d.commit("Owner", "auth", "first\n")
			}
			d.unblock()
			d.expect(assertion, "wait", one)
			d.expect(assertion, "wait", two)
			if got := strings.Count(encode(d.ok("--as", "Owner", "inbox")), "check-failure"); got != tc.want {
				t.Fatalf("got %d task failure notices, want %d", got, tc.want)
			}
			for _, who := range []string{"Reviewer", tc.second} {
				events := list(d.ok("--as", who, "inbox")["events"])
				if len(events) != 1 || obj(events[0])["action"] != "receipt" || strings.Contains(encode(events), "historical") != tc.advance {
					t.Error(who, events)
				}
			}
		})
	}
}
