package atc

import (
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// A WAL write is only a hint to re-read SQLite. The write can precede the
// commit or be unrelated. A missed event, a replaced WAL or an unavailable
// inotify watch must leave normal polling and runner recovery working.
type receiptWatch struct {
	fd    int
	delay time.Duration
}

const (
	receiptPoll  = 65 * time.Millisecond
	receiptRetry = 5 * time.Millisecond
)

func watchReceipts(dir string) receiptWatch {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return receiptWatch{fd: -1}
	}
	_, err = unix.InotifyAddWatch(fd, filepath.Join(dir, "state.sqlite-wal"), unix.IN_MODIFY|unix.IN_DONT_FOLLOW)
	if err != nil {
		unix.Close(fd)
		return receiptWatch{fd: -1}
	}
	return receiptWatch{fd: fd, delay: receiptPoll}
}

func (w receiptWatch) close() {
	if w.fd >= 0 {
		unix.Close(w.fd)
	}
}

func (w *receiptWatch) pause() {
	if w.fd < 0 {
		time.Sleep(receiptPoll)
		return
	}
	fds := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, int(w.delay/time.Millisecond))
	if err == unix.EINTR {
		return
	}
	if err == nil && n == 0 {
		w.delay = min(receiptPoll, 3*w.delay)
		return
	}
	if err != nil || fds[0].Revents&unix.POLLIN == 0 {
		time.Sleep(receiptPoll)
		return
	}
	// Group page writes and recheck promptly if a slow commit is still
	// in progress. Idle waits return to the normal interval.
	time.Sleep(receiptRetry)
	var events [1024]byte
	_, _ = unix.Read(w.fd, events[:])
	w.delay = receiptRetry
}
