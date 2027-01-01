package atc

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestReceiptWatchFallbackAndReplacement(t *testing.T) {
	dir := t.TempDir()
	unavailable := watchReceipts(dir)
	if unavailable.fd >= 0 {
		unavailable.close()
		t.Fatal("unexpected watch on missing WAL")
	}
	start := time.Now()
	unavailable.pause()
	unavailable.close()
	if time.Since(start) < receiptPoll {
		t.Fatal("watch failure would spin on the requests table")
	}

	wal := filepath.Join(dir, "state.sqlite-wal")
	if err := os.WriteFile(wal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	w := watchReceipts(dir)
	if w.fd < 0 {
		t.Skip("inotify unavailable. Poll fallback checked")
	}
	defer w.close()
	flags, err := unix.FcntlInt(uintptr(w.fd), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("watch may survive runner exec", err)
	}
	if err := os.WriteFile(wal, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	w.pause()
	var events [1024]byte
	if n, err := unix.Read(w.fd, events[:]); n > 0 || err != unix.EAGAIN {
		t.Fatal("missed notification or blocking descriptor", n, err)
	}
	if w.delay != receiptRetry || w.delay >= receiptPoll {
		t.Fatal("a write could race a slow commit without a prompt follow-up")
	}
	// Inactivity must return to the normal polling rate. A signal can
	// interrupt poll, so allow additional wakeups.
	for i := 0; w.delay != receiptPoll && i < 10; i++ {
		w.pause()
	}
	if w.delay != receiptPoll {
		t.Fatal("an idle watch kept the fast polling rate")
	}
	if err := os.Remove(wal); err != nil {
		t.Fatal(err)
	}
	w.pause()
	// No further notifications are possible. A request check still resumes.
	w.pause()
}

func TestWaitPendingCancellationIsPerRequest(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("W", 1)
	d.commit("W", "auth", "first\n")
	original := d.ok("check", "pause", "--task", "1")
	d.paused()
	defer d.unblock()
	shared := d.ok("--as", "W", "check", "pause", "--task", "1")
	id := requestID(shared)
	if obj(list(original["requests"])[0])["job"] != obj(list(shared["requests"])[0])["job"] {
		t.Fatal("jobs not shared")
	}
	resumed := make(chan response, 1)
	go func() { resumed <- d.invoke([]string{"ATC_TEST_PAUSE=wait-pending"}, "--as", "W", "wait", id) }()
	waitFile(t, filepath.Join(d.base, "paused-wait-pending"))
	d.ok("task", "note", "1", "unrelated database write")
	d.ok("cancel", id)
	if err := os.WriteFile(filepath.Join(d.base, "resume-wait-pending"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	result := <-resumed
	if result.err != nil || result.code != canceled || requestID(result.data) != id ||
		encode(receiptOf(result.data)) != encode(d.ok("receipt", id)["receipt"]) {
		t.Fatalf("wrong receipt %s %v", result.output, result.err)
	}
	d.expect(prerequisite, "receipt", requestID(original))
	d.unblock()
	d.ok("wait", requestID(original))
}
