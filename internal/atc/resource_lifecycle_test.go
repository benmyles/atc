package atc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The resource is part of the final-verification barrier for the whole
// command lifetime, even if the client attempts to stop its session.
func TestStopDuringQuickPreservesReservation(t *testing.T) {
	d := newLab(t, `[quick]
command=["sh","-ec","touch ready.scratch; while ! test -e finish.scratch; do sleep .025; done"]
timeout_seconds=30
[checks.all]
command=["true"]
`)
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "ready\n")
	result := make(chan response, 1)
	go func() { result <- d.invoke(nil, "--as", "W", "quick", "--resource", "build", "--resource", "assets") }()
	defer d.put("finish.scratch", "finish")
	waitFile(t, filepath.Join(d.root, "ready.scratch"))
	attempt := d.invoke(nil, "--as", "W", "stop")
	final := d.invoke(nil, "check", "all", "--workspace", "--final")
	if attempt.code != coordination || !strings.Contains(string(attempt.output), "quick") ||
		final.code != coordination || attempt.err != nil || final.err != nil {
		t.Fatalf("lost quick reservation: stop exit %d, final exit %d, %s", attempt.code, final.code, attempt.output)
	}
	state := d.ok("status")
	if len(obj(state["claims"])) != 2 || obj(state["sessions"])["W"] == nil {
		t.Fatal(state)
	}
	d.put("finish.scratch", "finish")
	if r := <-result; r.code != 0 || r.err != nil {
		t.Fatalf("%s %v", r.output, r.err)
	}
	d.ok("--as", "W", "stop")
	d.ok("check", "all", "--workspace", "--final")
}

// Pause our own supervisor between coordinator loss and child shutdown.
// This makes the cancellation window deterministic, without racing sleep.
func TestQuickReservationsSurviveCoordinatorLoss(t *testing.T) {
	d := newLab(t, `[quick]
command=["sh","-ec",'echo "$PPID" > pid.scratch; touch ready.scratch; while ! test -e finish.scratch; do sleep .025; done']
timeout_seconds=30
`)
	d.init()
	d.start("W", 1)
	cmd := exec.Command(d.bin, "--as", "W", "quick", "--resource", "assets", "--resource", "build")
	cmd.Dir, cmd.Env = d.root, d.env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		d.put("finish.scratch", "finish")
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	waitFile(t, filepath.Join(d.root, "ready.scratch"))
	pid, err := strconv.Atoi(strings.TrimSpace(d.get("pid.scratch")))
	if err != nil || pid <= 1 {
		t.Fatalf("bad supervisor pid %v %d", err, pid)
	}
	supervisor, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Release()
	status := func() string {
		t.Helper()
		raw, e := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if e != nil || !strings.Contains(string(raw), fmt.Sprintf("PPid:\t%d\n", cmd.Process.Pid)) {
			t.Fatalf("quick supervisor is not our command's child %v", e)
		}
		return string(raw)
	}
	status()
	if err := supervisor.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	defer supervisor.Signal(syscall.SIGCONT)
	until := time.Now().Add(5 * time.Second)
	for !strings.Contains(status(), "State:\tT") {
		if time.Now().After(until) {
			t.Fatal("supervisor did not pause")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exited *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exited) {
		t.Fatal(err)
	}
	for _, resource := range []string{"assets", "build"} {
		d.expect(coordination, "--as", "W", "release", "--resource", resource)
	}
	d.expect(coordination, "--as", "W", "stop")
	if err := supervisor.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	until = time.Now().Add(5 * time.Second)
	for {
		r := d.invoke(nil, "--as", "W", "stop")
		if r.err == nil && r.code == 0 {
			break
		}
		if r.code != coordination || time.Now().After(until) {
			t.Fatalf("could not stop after the command exited %s", r.output)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(obj(d.ok("status")["claims"])) != 0 {
		t.Fatal("locks did not release")
	}
}

func actionCount(reply M, action string) int {
	total := 0
	for _, raw := range list(reply["events"]) {
		if obj(raw)["action"] == action {
			total++
		}
	}
	return total
}

func TestResourceContentionSubscribesOnce(t *testing.T) {
	d := newLab(t, `[quick]
command=["sh","-ec","touch ready.scratch; while ! test -e finish.scratch; do sleep .025; done"]
timeout_seconds=30
`)
	d.init()
	d.start("Builder", 1)
	d.start("Waiting", 2)
	ch := make(chan response, 1)
	go func() { ch <- d.invoke(nil, "--as", "Builder", "quick", "--resource", "build") }()
	defer d.put("finish.scratch", "finish")
	waitFile(t, filepath.Join(d.root, "ready.scratch"))
	for _, args := range [][]string{{"claim", "other", "--resource", "build"}, {"quick", "--resource", "build"}} {
		r := d.expect(coordination, append([]string{"--as", "Waiting"}, args...)...)
		for _, part := range []string{"Builder", "task 1", "inbox"} {
			if !strings.Contains(encode(r), part) {
				t.Errorf("missing %s in %v", part, r)
			}
		}
	}
	if n := actionCount(d.ok("events"), "waiting"); n != 1 {
		t.Errorf("%d subscriptions", n)
	}
	if _, ok := obj(d.ok("status")["claims"])["other"]; ok {
		t.Fatal("partial group")
	}
	d.put("finish.scratch", "finish")
	if r := <-ch; r.err != nil || r.code != 0 {
		t.Fatalf("%s %v", r.output, r.err)
	}
	if n := actionCount(d.ok("--as", "Waiting", "inbox"), "available"); n != 1 {
		t.Errorf("%d release notices", n)
	}
	d.ok("--as", "Waiting", "claim", "other", "--resource", "build")
}

func TestOwnOverlapDoesNotSubscribeToSelf(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "future")
	msg := d.expect(coordination, "--as", "W", "claim", "future/item")
	if strings.Contains(encode(msg), "subscribed") || !strings.Contains(encode(msg), "overlap") {
		t.Errorf("%v", msg)
	}
	d.ok("--as", "W", "release", "future")
	if n := actionCount(d.ok("--as", "W", "inbox"), "available"); n != 0 {
		t.Fatalf("%d notices to self", n)
	}
	d.ok("--as", "W", "claim", "future/item")
}
