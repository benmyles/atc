package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentPreviewPublication(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	paths := []string{"auth", "other"}
	workers := []string{"A", "B"}
	args := make([][]string, 2)
	for i, w := range workers {
		d.ok("--as", w, "claim", paths[i])
		d.put(paths[i], "worker "+w)
		plan := d.ok("--as", w, "checkpoint", "--preview")["plan"].(string)
		args[i] = []string{"--as", w, "checkpoint", "--apply", plan, "--request-id", "req-" + w, "-m", w}
	}
	var results [2]response
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = d.invoke(nil, args[i]...) }()
	}
	wg.Wait()
	winner := 0
	if results[1].code == 0 {
		winner = 1
	}
	if results[winner].code != 0 || results[1-winner].code != coordination {
		t.Fatalf("%s %s", results[0].output, results[1].output)
	}
	d.assertGen(1)
	if again := d.ok(args[winner]...); encode(again) != encode(results[winner].data) {
		t.Fatal("replay did not return exact result")
	}
	d.ok("--as", workers[1-winner], "checkpoint", "-m", "retry after review")
	d.assertGen(2)
	d.expect(coordination, "--as", workers[winner], "checkpoint", "-m", "different arguments", "--request-id", "req-"+workers[winner])
	d.expect(usage, "--as", workers[winner], "checkpoint", "-m", "reserved", "--request-id", "init")
}

func TestInterruptedImportAndRecovery(t *testing.T) {
	for _, point := range []string{"import-pinned", "import-ready"} {
		t.Run(point, func(t *testing.T) {
			d := newLab(t, policy)
			original := d.get(".git/index")
			d.crash(point, "init")
			d.expect(prerequisite, "status")
			d.init()
			if d.get(".git/index") != original {
				t.Fatal("index changed")
			}
			d.ok("doctor")
		})
	}
	for _, point := range []string{"history-intent", "history-pinned", "history-before-transaction", "history-in-transaction", "history-committed"} {
		t.Run(point, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			d.ok("--as", "A", "claim", "auth")
			d.put("auth", "new")
			args := []string{"--as", "A", "checkpoint", "-m", "crash", "--request-id", "one"}
			d.crash(point, args...)
			if point == "history-committed" {
				if v := d.ok(args...); v["checkpoint"] != "1.1" {
					t.Fatal(v)
				}
			} else {
				d.assertGen(0)
				d.expect(coordination, args...)
				d.apply("recover")
			}
			if point == "history-intent" {
				d.assertGen(0)
				retired := encode(d.expect(coordination, args...))
				if strings.Contains(retired, "atc recover") || !strings.Contains(retired, "new request ID") || !strings.Contains(retired, "preview") {
					t.Error("retired operation sends the worker back to recovery", retired)
				}
				d.ok("--as", "A", "checkpoint", "-m", "new intent")
			} else {
				d.ok(args...)
			}
			d.assertGen(1)
			if d.get("auth") != "new" || len(list(d.ok("history")["checkpoints"])) != 1 {
				t.Fatal("crash lost or duplicated work")
			}
		})
	}
}
func TestAbandonStaleCandidate(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "extra")
	d.put("extra", "once")
	d.crash("history-pinned", "--as", "A", "checkpoint", "-m", "new")
	if err := os.Remove(filepath.Join(d.root, "other")); err != nil {
		t.Fatal(err)
	}
	if d.apply("recover")["aborted"] == nil {
		t.Fatal("expected explicit retirement")
	}
	d.assertGen(0)
	if d.get("extra") != "once" {
		t.Fatal("draft lost")
	}
	d.put("other", "initial\n")
	d.ok("--as", "A", "checkpoint", "-m", "replanned")
}

func TestInterruptedRestore(t *testing.T) {
	for _, point := range []string{"restore-before-write", "restore-after-write", "history-committed"} {
		t.Run(point, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			d.commit("A", "auth", "one")
			d.commit("A", "auth", "two")
			d.ok("--as", "B", "claim", "other")
			d.put("other", "unrelated")
			id := d.ok("restore", "1.1", "--preview")["plan"].(string)
			args := []string{"restore", "1.1", "--apply", id, "--request-id", "restore-1"}
			d.crash(point, args...)
			if point == "restore-before-write" && d.get("auth") != "two" {
				t.Fatal("early write")
			}
			if point == "history-committed" {
				d.put("auth", "post-commit")
			}
			d.apply("recover")
			d.ok(args...)
			want := "one"
			if point == "history-committed" {
				want = "post-commit"
			}
			if d.get("auth") != want || d.get("other") != "unrelated" {
				t.Fatal("lost later work")
			}
			d.assertGen(3)
		})
	}
}
func TestRestoreIgnorePolicyAndIncompleteRename(t *testing.T) {
	d := newLab(t, policy)
	d.put("outside", "human")
	d.init()
	d.start("A", 1)
	d.commit("A", ".gitignore", "foo\n")
	d.ok("--as", "A", "claim", ".gitignore")
	d.put(".gitignore", "bar\n")
	d.ok("--as", "A", "claim", "foo")
	d.put("foo", "contents")
	d.ok("--as", "A", "checkpoint", "-m", "change and unignore")
	d.apply("restore", "1.1")
	if _, err := os.Stat(filepath.Join(d.root, "foo")); !os.IsNotExist(err) {
		t.Fatal("restored deleted file still present")
	}
	d.assertGen(3)
	d.commit("A", "auth", "A only")
	d.start("B", 2)
	for _, path := range []string{"auth", "outside"} {
		d.ok("--as", "B", "claim", "renamed")
		from, to := filepath.Join(d.root, path), filepath.Join(d.root, "renamed")
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		d.expect(coordination, "--as", "B", "checkpoint", "-m", "unclaimed move")
		if err := os.Rename(to, from); err != nil {
			t.Fatal(err)
		}
		d.ok("--as", "B", "release")
	}
	d.assertGen(4)
}

func TestDisjointStageReinspection(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "draft")
	d.put("human", "newly staged")
	d.git("add", "human")
	d.put("human", "unstaged too")
	d.expect(coordination, "--as", "A", "checkpoint", "-m", "drift")
	d.ok("--as", "A", "release")
	before := d.get(".git/index")
	token := d.ok("reconcile", "--preview")["plan"].(string)
	d.put("auth", "late")
	d.expect(coordination, "reconcile", "--apply", token)
	d.apply("reconcile")
	d.ok("--as", "A", "read", "auth")
	d.ok("--as", "A", "claim", "auth", "--review")
	d.ok("--as", "A", "checkpoint", "-m", "reviewed")
	if d.get(".git/index") != before || d.get("human") != "unstaged too" || d.git("show", ":human") != "newly staged" {
		t.Fatal("human changes modified")
	}
	d.expect(coordination, "--as", "A", "claim", "human")
}
func TestLeaseExpiryResourceAndRecovery(t *testing.T) {
	d := newLab(t, "lease_seconds=1\n[quick]\ncommand=[\"sh\",\"-c\",\"touch ready.scratch; while ! test -e finish.scratch; do sleep 0.05; done\"]\ntimeout_seconds=15\n")
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "draft")
	result := make(chan response, 1)
	go func() { result <- d.invoke(nil, "--as", "A", "quick", "--resource", "build") }()
	waitFile(t, filepath.Join(d.root, "ready.scratch"))
	time.Sleep(1100 * time.Millisecond)
	d.expect(coordination, "--as", "B", "claim", "--resource", "build")
	d.expect(coordination, "--as", "A", "claim", "--review", "auth")
	d.ok("--as", "A", "read", "auth")
	d.ok("--as", "A", "claim", "--review", "auth")
	d.ok("--as", "A", "release")
	d.expect(coordination, "--as", "B", "claim", "--resource", "build")
	d.expect(coordination, "--as", "A", "start", "1", "--new")
	d.put("finish.scratch", "stop")
	if r := <-result; r.code != 0 || r.err != nil {
		t.Fatalf("resource run failed %s", r.output)
	}
	d.ok("--as", "A", "start", "1", "--new")
	d.expect(coordination, "--as", "A", "claim", "auth")
	d.ok("--as", "B", "claim", "--resource", "build")
}
func TestRecoverAmbiguousRunner(t *testing.T) {
	for _, point := range []string{"runner-dequeued", "runner-ambiguous", "runner-finished"} {
		t.Run(point, func(t *testing.T) {
			d := newLab(t, "")
			count := filepath.Join(d.base, "counter")
			d.put("atc.toml", fmt.Sprintf("[checks.all]\ncommand=[\"sh\",\"-c\",\"echo once >> %s; echo first; exit 17\"]\n", count))
			d.git("add", "atc.toml")
			d.git("commit", "-qm", "policy")
			d.init()
			resp := d.invoke([]string{"ATC_TEST_CRASH=" + point}, "check", "all", "--workspace")
			if resp.code != 0 || resp.err != nil {
				t.Fatal(string(resp.output))
			}
			waitFile(t, filepath.Join(d.base, "crashed-"+point))
			start := time.Now()
			d.ok("run")
			t.Logf("recovery after %s %d ms", point, time.Since(start).Milliseconds())
			code := assertion
			if point == "runner-ambiguous" {
				code = prerequisite
			}
			r := receiptOf(d.expect(code, "wait", "1"))
			if obj(r["result"])["valid"] != (point != "runner-ambiguous") {
				t.Fatal(r)
			}
			if text, err := os.ReadFile(count); err != nil || string(text) != "once\n" {
				t.Fatalf("duplicated or lost command: %q %v", text, err)
			}
			if raw := d.ok("logs", "1")["log"].(string); !strings.Contains(raw, "first") {
				t.Fatalf("lost diagnostic %q", raw)
			}
		})
	}
}
