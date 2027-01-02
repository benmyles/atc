package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func eventually(t *testing.T, description string, test func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !test() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitPID(t *testing.T, path string) int {
	t.Helper()
	var pid int
	eventually(t, "worker PID", func() bool {
		data, _ := os.ReadFile(path)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid > 1
	})
	return pid
}

func waitExited(t *testing.T, pid int) {
	t.Helper()
	eventually(t, fmt.Sprintf("exit of %d", pid), func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

func TestConcurrencyAndCancellation(t *testing.T) {
	gate := t.TempDir()
	t.Setenv("ATC_TEST_UNUSED", "private")
	t.Setenv("GATE", gate)
	f := newFixture(t, "sha1", `[quick]
command=["cat","src/main.txt"]
[checks.long]
command=["sh","-ec",'echo $$ >"$GATE/leader"; exec sleep 60']
env=["GATE"]
[checks.fast]
command=["true"]
`)
	pin := f.pin()
	f.write("src/main.txt", "editing\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q := f.request(pin, "long")
	done := make(chan Result, 1)
	go func() { done <- Run(ctx, q) }()
	pid := waitPID(t, filepath.Join(gate, "leader"))
	if err := Cleanup(f.state); err == nil {
		t.Fatal("accepted cleanup during active command")
	}
	if r := f.run(pin, "fast"); r.Outcome != "setup" || r.Valid || !strings.Contains(r.Diagnostic, "active") {
		t.Fatalf("concurrent run accepted: %+v", r)
	}
	cfg, err := Load(f.root)
	must(t, err)
	var quick bytes.Buffer
	must(t, Quick(ctx, f.root, cfg, &quick, &quick))
	if quick.String() != "editing\n" {
		t.Fatalf("quick did not see live input: %q", quick.String())
	}
	cancel()
	select {
	case r := <-done:
		if r.Valid || r.Outcome != "canceled" {
			t.Fatalf("cancellation: %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel failed")
	}
	waitExited(t, pid)
	f.pass(pin, "fast")
}

func TestOrphanAndTimeout(t *testing.T) {
	gate := t.TempDir()
	t.Setenv("GATE", gate)
	f := newFixture(t, "sha1", `[checks.orphan]
command=["sh","-ec", """
    setsid sh -ec 'echo $$ >"$GATE/orphan"; exec sleep 60' &
    while [ ! -s "$GATE/orphan" ]; do sleep 0.01; done
"""]
env=["GATE"]
[prepare.stall]
command=["sh","-ec",'mkdir deps; echo $$ >"$GATE/installer"; exec sleep 60']
env=["GATE"]
outputs=["deps"]
timeout_seconds=1
[checks.stall]
command=["echo","should not reach check"]
prepare=["stall"]
`)
	pin := f.pin()
	orphan := f.run(pin, "orphan")
	if orphan.Valid || !strings.Contains(orphan.Diagnostic, "background") || !strings.Contains(orphan.Validation, "background") {
		t.Fatalf("orphan: %+v", orphan)
	}
	waitExited(t, waitPID(t, filepath.Join(gate, "orphan")))
	timeout := f.run(pin, "stall")
	if timeout.Valid || timeout.Outcome != "timeout" || strings.Contains(read(t, timeout.Log), "should not reach") {
		t.Fatalf("timeout: %+v", timeout)
	}
	waitExited(t, waitPID(t, filepath.Join(gate, "installer")))
}

// Run the actual worker in a separate process so signals and file-size
// limits never affect the test driver or any other ATC client.
func TestVerificationHelper(t *testing.T) {
	file := os.Getenv("RUNNER_FIXTURE_REQUEST")
	if file == "" {
		t.Skip("subprocess entry point")
	}
	var q Request
	must(t, json.Unmarshal([]byte(read(t, file)), &q))
	if os.Getenv("RUNNER_LIMIT") == "1" {
		signal.Ignore(syscall.SIGXFSZ)
		must(t, syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 65536, Max: 65536}))
	}
	r := Run(context.Background(), q)
	data, err := json.Marshal(r)
	must(t, err)
	write(t, file+".result", string(data))
}

func helper(t *testing.T, q Request, limit bool) (*exec.Cmd, string) {
	file := filepath.Join(t.TempDir(), "input.json")
	data, err := json.Marshal(q)
	must(t, err)
	write(t, file, string(data))
	self, err := os.Executable()
	must(t, err)
	cmd := exec.Command(self, "-test.run=^TestVerificationHelper$")
	cmd.Env = append(os.Environ(), "RUNNER_FIXTURE_REQUEST="+file, "GORACE=atexit_sleep_ms=0")
	if limit {
		cmd.Env = append(cmd.Env, "RUNNER_LIMIT=1")
	}
	return cmd, file + ".result"
}

func TestInterruptedInstallerQuarantine(t *testing.T) {
	gate := t.TempDir()
	t.Setenv("GATE", gate)
	f := newFixture(t, "sha1", `[prepare.dependencies]
command=["sh","-ec", """
    mkdir deps
    if ! test -e "$GATE/resume"; then
        echo partial >deps/file
        setsid sh -ec 'echo $$ >"$GATE/writer"; exec sleep 60' &
        echo $$ >"$GATE/installer"
        wait
    fi
    echo complete >deps/file
"""]
inputs=["src/main.txt"]
outputs=["deps"]
env=["GATE"]
[checks.all]
command=["grep","-qx","complete","deps/file"]
prepare=["dependencies"]
`)
	q := f.pin()
	cmd, _ := helper(t, f.request(q, "all"), false)
	must(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	parent := waitPID(t, filepath.Join(gate, "installer"))
	writer := waitPID(t, filepath.Join(gate, "writer"))
	must(t, cmd.Process.Kill())
	if cmd.Wait() == nil {
		t.Fatal("worker did not terminate")
	}
	waitExited(t, parent)
	waitExited(t, writer)
	eventually(t, "supervisor lock release", func() bool {
		pool, err := openPool(f.state, false)
		if err != nil {
			return false
		}
		pool.guard.Close()
		if pool.Slots[0].Phase != "quarantine" {
			t.Fatal("supervisor omitted writer shutdown evidence")
		}
		return true
	})
	write(t, filepath.Join(gate, "resume"), "")
	if r := f.pass(q, "all"); r.Slot == 1 || len(r.Prepared) != 1 {
		t.Fatalf("interrupted slot was reused: %+v", r)
	}
	if read(t, f.slot(1, "deps/file")) != "partial\n" {
		t.Fatal("overwrote quarantine")
	}
	must(t, Cleanup(f.state))
	if _, err := os.Stat(f.slot(1, "")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("confirmed-stopped slot was not cleaned")
	}
}

func TestUnconfirmedExitStaysQuarantined(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["true"]
`)
	q := f.pin()
	f.pass(q, "all")
	pool, err := openPool(f.state, false)
	must(t, err)
	// Simulate death of the next coordinator and its supervisor before
	// the supervisor could finish. The previous shutdown record is stale.
	pool.Slots[0].Phase = "busy"
	pool.Slots[0].Writer = strings.Repeat("a", 32)
	must(t, pool.save())
	must(t, pool.guard.Close())
	write(t, f.slot(1, "deps/file"), "partial\n")
	if r := f.pass(q, "all"); r.Slot == 1 {
		t.Fatal("unconfirmed slot reused")
	}
	if err := Cleanup(f.state); err == nil || !strings.Contains(err.Error(), "quarantined") {
		t.Fatalf("ambiguous cleanup: %v", err)
	}
	if read(t, f.slot(1, "deps/file")) != "partial\n" {
		t.Fatal("removed uncertain slot")
	}
}

func TestConflictingSlotAndWriterRecordsPreserveState(t *testing.T) {
	for _, phase := range []string{"idle", "quarantine", "deleting"} {
		t.Run(phase, func(t *testing.T) {
			f := newFixture(t, "sha1", `[checks.all]
command=["true"]
`)
			pin := f.pin()
			f.pass(pin, "all")
			p, err := openPool(f.state, false)
			must(t, err)
			p.Slots[0].Phase = phase
			p.Slots[0].Writer = strings.Repeat("a", 32)
			must(t, p.save())
			must(t, p.guard.Close())
			write(t, f.slot(1, "partial.txt"), "retain this\n")
			before := read(t, p.registry)
			if err := Cleanup(f.state); err == nil || !strings.Contains(err.Error(), "writer") {
				t.Fatalf("contradictory registry accepted for cleanup: %v", err)
			}
			if r := f.run(pin, "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "writer") {
				t.Fatal("unsafe reuse", r)
			}
			if read(t, p.registry) != before || read(t, f.slot(1, "partial.txt")) != "retain this\n" {
				t.Fatal("changed interrupted work")
			}
		})
	}
}

func TestLogAndFilesystemFailure(t *testing.T) {
	f := newFixture(t, "sha1", `[runner]
log_bytes=100000
[checks.all]
command=["sh","-ec","head -c 250000 /dev/zero"]
`)
	q := f.pin()
	good := f.pass(q, "all")
	if !good.Truncated || len(read(t, good.Log)) != 100000 {
		t.Fatal("log limit ignored")
	}
	pin := f.request(q, "all")
	pin.Log = good.Log
	if r := Run(context.Background(), pin); r.Valid || r.Outcome != "setup" || len(read(t, good.Log)) != 100000 {
		t.Fatalf("overwrote earlier log: %+v", r)
	}
	cmd, result := helper(t, f.request(q, "all"), true)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var got Result
	must(t, json.Unmarshal([]byte(read(t, result)), &got))
	if got.Valid || got.Outcome != "passed" || !strings.Contains(got.Diagnostic, "file too large") || !strings.Contains(got.Validation, "file too large") {
		t.Fatalf("file size failure: %+v", got)
	}
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	must(t, err)
	log := commandLog{file: full, left: 1024}
	n, err := log.Write([]byte("contents"))
	if n != 8 || err != nil || !errors.Is(log.err, syscall.ENOSPC) || !errors.Is(log.close(), syscall.ENOSPC) {
		t.Fatal("disk full not preserved")
	}
	f.pass(q, "all")
}

func TestAllocationSkipsUnregisteredHome(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["true"]
`)
	p, err := openPool(f.state, true)
	must(t, err)
	must(t, p.guard.Close())
	stray := filepath.Join(p.root, "1.home", "existing")
	write(t, stray, "belongs to another checkout")
	r := f.pass(f.pin(), "all")
	if r.Slot != 2 {
		t.Fatal(r)
	}
	if _, err := os.Lstat(f.slot(1, "")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("left an unregistered slot: %v", err)
	}
	must(t, Cleanup(f.state))
	if read(t, stray) != "belongs to another checkout" {
		t.Fatal("unregistered home modified")
	}
}

func TestOwnerGuardAndSelectiveCleanup(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["true"]
`)
	q := f.pin()
	r := f.pass(q, "all")
	live := filepath.Join(f.root, "src/main.txt")
	stray := f.slot(22, "unregistered")
	write(t, stray, "not ours")
	must(t, os.Symlink(f.root, f.slot(1, "back-to-live")))
	must(t, Cleanup(f.state))
	must(t, Cleanup(f.state))
	if _, err := os.Lstat(f.slot(1, "")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("idle slot not cleaned")
	}
	if read(t, live) != "original\n" || read(t, stray) != "not ours" || read(t, r.Log) != "" {
		t.Fatal("cleanup damaged live, log or foreign path")
	}
	f.pass(q, "all")
	must(t, os.Rename(f.slot(1, ""), f.slot(3, "")))
	must(t, os.Symlink(f.root, f.slot(1, "")))
	if err := Cleanup(f.state); err == nil {
		t.Fatal("accepted replaced slot")
	}
	if r := f.run(q, "all"); r.Valid || r.Outcome != "setup" {
		t.Fatalf("ran in replaced slot: %+v", r)
	}
	if read(t, live) != "original\n" {
		t.Fatal("damaged external work")
	}
}

func TestMetadataTamperingAndRunnerLinks(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["cat","link"]
`)
	link := filepath.Join(f.root, "link")
	must(t, os.Symlink("src/main.txt", link))
	q := f.pin()
	r := f.pass(q, "all")
	if read(t, r.Log) != "original\n" {
		t.Fatal("internal link resolution")
	}
	write(t, f.slot(1, ".git/config"), "invalid")
	if r := f.pass(q, "all"); r.Slot == 1 {
		t.Fatal("adopted changed Git metadata")
	}
	must(t, os.Remove(link))
	must(t, os.Symlink(filepath.Join(f.root, "src/main.txt"), link))
	if r := f.run(f.pin(), "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "symlink") {
		t.Fatalf("escaped symlink: %+v", r)
	}
	must(t, os.Remove(link))
	f.write(".gitattributes", "src/*.txt filter=test\n")
	if r := f.run(f.pin(), "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "filter") {
		t.Fatalf("unexpected filter: %+v", r)
	}
}

func TestManagedOutputsAndProfileReuse(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.web]
command=["sh","-ec","mkdir deps; cp lock deps/installed"]
inputs=["lock"]
outputs=["deps"]
[checks.all]
command=["sh","-ec","cmp lock deps/installed; if test -e out/cache; then echo warm; fi; mkdir -p out; touch out/cache"]
caches=["out"]
prepare=["web"]
[checks.assets]
command=["cmp","lock","deps/installed"]
prepare=["web"]
[checks.collision]
command=["true"]
caches=["src"]
`)
	f.write("lock", "A")
	q := f.pin()
	cold := f.pass(q, "all")
	if len(cold.Prepared) != 1 || read(t, cold.Log) != "" {
		t.Fatal("expected cold run")
	}
	if warm := f.pass(q, "all"); len(warm.Reused) != 1 || read(t, warm.Log) != "warm\n" {
		t.Fatalf("cache miss: %+v", warm)
	}
	if assets := f.pass(q, "assets"); len(assets.Reused) != 1 || assets.Installation != cold.Installation {
		t.Fatalf("reinstalled switching profiles: %+v", assets)
	}
	must(t, os.RemoveAll(f.slot(1, "deps")))
	f.write("node_modules/installed", "live")
	must(t, os.Symlink(filepath.Join(f.root, "node_modules"), f.slot(1, "deps")))
	if r := f.pass(q, "assets"); len(r.Prepared) != 1 || read(t, filepath.Join(f.root, "node_modules/installed")) != "live" {
		t.Fatal("symlinked dependencies reused")
	}
	if r := f.run(q, "collision"); r.Valid || !strings.Contains(r.Diagnostic, "collides") {
		t.Fatalf("cache collision: %+v", r)
	}
}

func TestResourceBudget(t *testing.T) {
	f := newFixture(t, "sha1", `[runner]
cpu=1
memory_mb=512
[checks.all]
command=["sh","-ec",'test "$(nproc)" -eq 1; test "$(ulimit -v)" -eq 524288']
`)
	f.pass(f.pin(), "all")
}
