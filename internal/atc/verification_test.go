package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (d *lab) barrier() {
	d.t.Helper()
	d.put("atc.toml", policy+fmt.Sprintf(`
[checks.pause]
command=["sh","-c","echo started >%s/start; while test ! -e %s/go; do sleep .05; done; cat auth; grep -q first auth"]
timeout_seconds=25
[checks.color]
command=["sh","-c","test $COLOR = blue"]
env=["COLOR"]
[checks.watch]
command=["true"]
inputs=["ignored/env"]
`, d.base, d.base))
	d.git("add", "atc.toml")
	d.git("commit", "-qm", "controlled checks")
}
func (d *lab) unblock() {
	d.t.Helper()
	if err := os.WriteFile(filepath.Join(d.base, "go"), []byte("go"), 0600); err != nil {
		d.t.Fatal(err)
	}
}
func (d *lab) paused() {
	d.t.Helper()
	waitFile(d.t, filepath.Join(d.base, "start"))
}
func requestID(m M) string { return fmt.Sprint(obj(list(m["requests"])[0])["id"]) }

func TestHandoffDuringBlockedPreparation(t *testing.T) {
	d := newLab(t, "")
	d.put("atc.toml", fmt.Sprintf(`[quick]
command = ["cat", "other"]
[checks.old]
command = ["sh", "-c", "echo 'error: unfinished work' >&2; exit 7"]
[prepare.install]
command = ["sh", "-ec", 'touch "$1/start"; while test ! -e "$1/go"; do sleep .05; done; mkdir -p ignored/cache; cp auth ignored/cache/value', "prepare", %q]
inputs = ["auth"]
outputs = ["ignored/cache"]
timeout_seconds = 40
[checks.installed]
prepare = ["install"]
command = ["sh", "-ec", "cmp auth ignored/cache/value; grep -qx initial other"]
`, d.base))
	d.git("add", "atc.toml")
	d.git("commit", "-qm", "Install and test separately")
	d.init()
	d.start("W1", 1)
	pin := d.commit("W1", "auth", "pinned\n")
	d.expect(assertion, "check", "old", "--task", "1", "--wait")
	id := requestID(d.ok("check", "installed", "--task", "1"))
	d.paused()
	defer d.unblock()

	// An installer in the verification checkout holds no live path or
	// SQLite writer lock. These operations finish before it is unblocked.
	d.start("W2", 2)
	d.ok("--as", "W2", "claim", "remove me")
	d.ok("--as", "W2", "release", "remove me")
	d.ok("--as", "W1", "claim", "other")
	d.put("other", "later draft\n")
	if quick := d.ok("--as", "W1", "quick"); quick["stdout"] != "later draft\n" || quick["verified"] != false {
		t.Fatal(quick)
	}
	d.ok("--as", "W1", "release")
	seq := fmt.Sprint(d.ok("status")["sequence"])
	d.ok("--as", "W1", "handoff", "1", "--to", "W3", "--note", "Continue the live edit")
	inbox := d.ok("--as", "W3", "inbox")
	if len(list(inbox["events"])) == 0 || len(list(d.ok("events", "--after", seq)["events"])) == 0 {
		t.Fatal("missing handoff notification")
	}
	d.ok("board", "--once")
	if encode(d.ok("--as", "W3", "inbox")) != encode(inbox) {
		t.Fatal("read-only board consumed the handoff")
	}
	resumed := d.ok("--as", "W3", "start", "1")
	if obj(resumed["failure"])["commit"] != pin["commit"] || obj(resumed["failure"])["outcome"] != "failed" ||
		obj(list(resumed["drafts"])[0])["path"] != "other" || obj(resumed["task"])["note"] != "Continue the live edit" {
		t.Fatal(resumed)
	}
	if d.ok("--as", "W3", "read", "other")["content"] != "later draft\n" {
		t.Fatal("new holder missed live bytes")
	}
	d.ok("--as", "W3", "claim", "--review", "other")
	d.ok("--as", "W3", "checkpoint", "other", "-m", "Advance while installing")
	d.expect(prerequisite, "receipt", id)
	d.unblock()

	saved := d.ok("wait", id)
	r := receiptOf(saved)
	if obj(r["input"])["commit"] != pin["commit"] || obj(list(saved["requests"])[0])["applicable"] != false ||
		encode(obj(r["result"])["prepared"]) != `["install"]` {
		t.Fatal("the installer lost its original revision", saved)
	}
	current := d.expect(assertion, "check", "installed", "--task", "1", "--wait")
	if encode(obj(receiptOf(current)["result"])["reused"]) != `["install"]` || d.get("other") != "later draft\n" {
		t.Fatal("the current version must exercise the changed code with the same installation", current)
	}
}

func TestQueueSharingPinnedExecutionAndPerClientEnvironment(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("W", 1)
	one := d.commit("W", "auth", "first\n")
	cold := d.invoke([]string{"COLOR=green"}, "check", "pause", "--task", "1")
	if cold.err != nil || cold.code != 0 {
		t.Fatal(string(cold.output))
	}
	d.paused()
	shared := d.ok("--as", "W", "check", "pause", "--task", "1")
	if obj(list(cold.data["requests"])[0])["job"] != obj(list(shared["requests"])[0])["job"] || requestID(shared) == requestID(cold.data) {
		t.Fatal("coalescing lost identity")
	}
	d.ok("cancel", requestID(shared))
	d.expect(canceled, "wait", requestID(shared))
	blue := d.invoke([]string{"COLOR=blue"}, "check", "color", "--workspace")
	if blue.err != nil || blue.code != 0 {
		t.Fatal(string(blue.output))
	}
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "second\n")
	if out := d.ok("--as", "W", "quick"); out["verified"] != false {
		t.Fatal(out)
	}
	d.ok("--as", "W", "checkpoint", "-m", "advance while running")
	d.unblock()
	normal := d.ok("wait", requestID(cold.data))
	rec := receiptOf(normal)
	if obj(rec["input"])["commit"] != one["commit"] || obj(list(normal["requests"])[0])["applicable"] != false {
		t.Fatal(normal)
	}
	if text := d.ok("logs", requestID(cold.data))["log"]; text != "first\n" {
		t.Fatalf("runner saw an unpinned edit: %q", text)
	}
	if r := d.invoke([]string{"COLOR=blue"}, "wait", requestID(blue.data)); r.code != 0 || r.err != nil {
		t.Fatalf("different environment: %s", r.output)
	}
	d.ok("check", "pause", "--checkpoint", "1.1", "--wait")
	d.expect(assertion, "check", "pause", "--task", "1", "--wait")
}
func TestFinalAndHistoricalOutcomes(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprint("queued-", queued), func(t *testing.T) {
			d := newLab(t, "")
			d.barrier()
			d.init()
			d.start("A", 1)
			d.commit("A", "auth", "first\n")
			if queued {
				d.ok("check", "pause", "--workspace")
				d.paused()
			}
			output := make(chan response, 1)
			go func() { output <- d.invoke(nil, "check", "pause", "--workspace", "--final") }()
			if queued {
				deadline := time.Now().Add(15 * time.Second)
				for {
					if len(list(d.ok("jobs")["jobs"])) >= 2 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("final not queued")
					}
					time.Sleep(10 * time.Millisecond)
				}
			} else {
				d.paused()
			}
			d.ok("--as", "A", "claim", "auth")
			d.ok("--as", "A", "release")
			d.unblock()
			r := <-output
			if r.code != stale || r.err != nil {
				t.Fatalf("wanted stale final, got %s", r.output)
			}
			rec := receiptOf(r.data)
			if rec["stale"] == nil {
				t.Fatal(rec)
			}
			if !queued && obj(rec["result"])["outcome"] != "passed" {
				t.Fatalf("process outcome lost: %s", r.output)
			}
			d.ok("check", "all", "--workspace", "--final")
		})
	}
}
func TestWatchedIgnoredInputAndInvalidatingEvidence(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "first\n")
	d.ok("check", "lint", "--task", "1", "--wait")
	if obj(list(d.ok("status")["tasks"])[0])["ready_for_review"] != false {
		t.Fatal("wrong profile credited")
	}
	d.ok("check", "all", "--task", "1", "--wait")
	final := d.ok("check", "watch", "--final", "--workspace")
	d.put("ignored/env", "unexpected")
	d.expect(stale, "wait", requestID(final))
	d.expect(coordination, "check", "watch", "--workspace", "--final")
	board := d.ok("status")
	if obj(list(board["workspace"])[0])["current"] != false || obj(list(board["tasks"])[0])["ready_for_review"] != true {
		t.Fatal(board)
	}
	if err := os.Remove(filepath.Join(d.root, "ignored", "env")); err != nil {
		t.Fatal(err)
	}
	d.put("new source", "extra")
	d.expect(coordination, "check", "all", "--final")
	if err := os.Remove(filepath.Join(d.root, "new source")); err != nil {
		t.Fatal(err)
	}
	d.put("atc.toml", policy+"\n# changed policy\n")
	d.expect(prerequisite, "check", "all", "--workspace")
	if d.ok("receipt", "2")["applicable"] != false {
		t.Fatal("changed policy credited")
	}
	d.expect(coordination, "trust", "--digest", "wrong")
	hash := d.ok("doctor")["config_digest"].(string)
	d.ok("trust", "--digest", hash)
	d.expect(coordination, "check", "all", "--final")
}
func TestMutationAndFailedDiagnostic(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, profile := range []string{"mutate", "both"} {
		m := d.expect(invalid, "check", profile, "--wait")
		r := obj(receiptOf(m)["result"])
		if r["valid"] != false || r["exit_code"] != []float64{0, 24}[i] || r["outcome"] != []string{"passed", "failed"}[i] {
			t.Fatal(r)
		}
		if text := d.ok("logs", strconv.Itoa(i+1))["log"].(string); !strings.Contains(text, "error:") {
			t.Fatal("lost command diagnostic")
		}
		if d.get("auth") != "old\n" {
			t.Fatal("live checkout altered")
		}
	}
	d.ok("check", "all", "--workspace", "--final")
}
func TestLossOfPinDuringCheck(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("W", 1)
	tip := d.commit("W", "auth", "first\n")["commit"].(string)
	d.ok("check", "all", "--task", "1", "--wait")
	ch := make(chan response, 1)
	go func() { ch <- d.invoke(nil, "check", "pause", "--workspace", "--final") }()
	d.paused()
	path := filepath.Join(d.state, "objects.git", "refs", "atc", "pins", tip)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	d.unblock()
	if r := <-ch; r.code != stale || r.err != nil {
		t.Fatalf("lost pin still certified: %s", r.output)
	}
	if d.ok("receipt", "1")["applicable"] != false {
		t.Fatal("lost pin still applicable")
	}
	d.ok("--as", "W", "claim", "other")
	d.put("other", "new")
	d.expect(prerequisite, "--as", "W", "checkpoint", "-m", "unretained")
	restore := d.expect(prerequisite, "recover", "--preview")
	d.ok("recover", "--apply", restore["plan"].(string))
	d.ok("--as", "W", "checkpoint", "-m", "after repair")
}
