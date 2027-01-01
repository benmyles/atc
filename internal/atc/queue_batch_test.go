package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestBatchWaitReportsApplicabilityAfterLastCheck(t *testing.T) {
	for _, change := range []string{"advance-task", "lose-lfs-media"} {
		t.Run(change, func(t *testing.T) {
			var d *lab
			path := "auth"
			if change == "advance-task" {
				d = newLab(t, "")
			} else {
				d = newLFSLab(t)
				path = "art/data.bin"
			}
			d.put("atc.toml", fmt.Sprintf(`[checks.all]
command=["sh","-ec",'if grep -qx hold other; then touch "$1/start"; while ! test -e "$1/go"; do sleep .05; done; fi; cat "$2"', "check", %q, %q]
timeout_seconds=25
`, d.base, path))
			d.git("add", "atc.toml")
			d.git("commit", "-qm", "hold the second check")
			d.init()
			d.start("A", 1)
			d.start("B", 2)
			const payload = "first revision\n"
			d.commit("A", path, payload)
			d.commit("B", "other", "hold\n")
			done := make(chan response, 1)
			go func() { done <- d.invoke(nil, "check", "all", "--each", "--wait") }()
			d.paused()
			defer d.unblock()
			before := d.ok("receipt", "1")
			if before["applicable"] != true {
				t.Fatal("first check should still apply")
			}
			if change == "advance-task" {
				d.commit("A", path, "next revision\n")
			} else {
				store := filepath.Join(d.state, "objects.git")
				if err := os.Remove(mediaFile(store, payload)); err != nil {
					t.Fatal(err)
				}
			}
			d.unblock()
			r := <-done
			if r.code != 0 || r.err != nil {
				t.Fatal("ordinary check lost its outcome", r.err, r.code)
			}
			requests := list(r.data["requests"])
			first, second := obj(requests[0]), obj(requests[1])
			if first["task"] != float64(1) || second["task"] != float64(2) || second["applicable"] != true {
				t.Error("unaffected task lost credit")
			}
			after := d.ok("receipt", "1")
			if after["applicable"] != false || first["applicable"] != false || first["outdated"] != after["outdated"] {
				t.Errorf("first pass reported applicable=%v after %s", first["applicable"], change)
			}
			if encode(first["receipt"]) != encode(before["receipt"]) || encode(after["receipt"]) != encode(before["receipt"]) {
				t.Error("historical receipt changed")
			}
		})
	}
}

func TestWaitRechecksSessionBeforeReporting(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("W", 1)
	token := d.ok("--as", "W", "start", "1")["session"].(string)
	d.commit("W", "auth", "first\n")
	id := requestID(d.ok("check", "pause", "--task", "1"))
	d.paused()
	defer d.unblock()
	r := d.pausedCommand("wait-pending", func() {
		d.ok("--as", "W", "stop")
		d.unblock()
	}, "--as", "W", "--session", token, "wait", id)
	if r.err != nil || r.code != coordination || r.data["requests"] != nil {
		t.Fatal("reported a receipt to the stopped session", r.err, r.code)
	}
	d.ok("wait", id)
}
