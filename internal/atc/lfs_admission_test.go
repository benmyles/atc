package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLFSAdmissionAuditsSharedPayloadOnce(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.commit("A", "auth", "lower\n")
	d.commit("B", "other", "upper\n")
	d.apply("depends", "2", "1")

	// Exercise admission directly so that later runner integrity
	// checks cannot be counted as part of the selection.
	t.Setenv("ATC_STATE_DIR", filepath.Dir(d.state))
	a, err := discover(d.root)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err = a.open(); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Skip("inotify unavailable")
	}
	defer unix.Close(fd)
	path := mediaFile(a.repo.Store, "base payload\n")
	// Alternate open and close events so consecutive opens cannot
	// coalesce. A file watch has no variable-length child names.
	if _, err := unix.InotifyAddWatch(fd, path, unix.IN_OPEN|unix.IN_CLOSE_NOWRITE); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  []string
		count int
	}{
		{[]string{"--each"}, 2},
		{[]string{"--stack", "2"}, 2},
		{[]string{"--workspace", "--final"}, 1},
	} {
		o, err := parse(append([]string{"check", "all"}, tc.args...))
		if err != nil {
			t.Fatal(err)
		}
		requests, untested, err := a.enqueue(o)
		if err != nil || len(untested) != 0 || len(requests) != tc.count {
			t.Fatalf("admit %v: got %d requests, %v %v", tc.args, len(requests), untested, err)
		}
		var events [512]byte
		n, err := unix.Read(fd, events[:])
		if err != nil || n != 2*unix.SizeofInotifyEvent {
			t.Errorf("%v: expected one payload open and close, got %d events, %v", tc.args, n/unix.SizeofInotifyEvent, err)
		}
	}
}

func TestLFSBatchAdmissionRejectsMissingPayload(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.commit("A", "auth", "lower\n")
	const payload = "only in task B\n"
	d.commit("B", "art/new.bin", payload)
	path := mediaFile(filepath.Join(d.state, "objects.git"), payload)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	failed := d.expect(prerequisite, "check", "all", "--each")
	if !strings.Contains(encode(failed), filepath.Base(path)) || len(list(d.ok("jobs")["jobs"])) != 0 {
		t.Fatal("lost the missing object diagnostic or admitted a partial batch", failed)
	}
	if err := os.WriteFile(path, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	if got := d.ok("check", "all", "--each", "--wait"); len(list(got["requests"])) != 2 {
		t.Fatal("did not admit both repaired inputs")
	}
}
