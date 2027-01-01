package atc

import (
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestBoardChecksForATerminal(t *testing.T) {
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("non-terminal character device would receive screen clear codes")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if isTerminal(w) {
		t.Fatal("pipe would receive screen clear codes")
	}
	tty, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err == nil {
		defer tty.Close()
		if !isTerminal(tty) {
			t.Fatal("missed terminal")
		}
	}
}

func TestEventWatchOnlyPausesWhenCaughtUp(t *testing.T) {
	o, err := parse([]string{"events", "--watch", "--limit", "1"})
	if err != nil {
		t.Fatal(err)
	}
	if delay := o.advanceWatch(M{"after": int64(35), "more": true}); delay != 0 || o.get("after") != "35" {
		t.Fatal("paused with a known backlog or lost cursor", delay, o)
	}
	if delay := o.advanceWatch(M{"after": int64(36), "more": false}); delay != time.Second || o.get("after") != "36" {
		t.Fatal("failed to idle after the last event", delay, o)
	}
	board, err := parse([]string{"board", "--watch"})
	if err != nil {
		t.Fatal(err)
	}
	if delay := board.advanceWatch(M{"more": true}); delay != time.Second || board.has("after") {
		t.Fatal("board polling changed", delay, board)
	}
}
