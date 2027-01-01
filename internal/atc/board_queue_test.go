package atc

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func TestBoardKeepsRunningJobAndLiveRequestVisible(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	cfg := d.get("atc.toml")
	for i := range 13 {
		cfg += fmt.Sprintf("\n[checks.queued%d]\ncommand=[\"true\"]\n", i)
	}
	d.put("atc.toml", cfg)
	d.git("add", "--", "atc.toml")
	d.git("commit", "-qm", "queue checks")
	d.init()
	d.start("Author", 1)
	d.commit("Author", "auth", "first\n")
	submit := func(w, profile string) string {
		t.Helper()
		return requestID(d.ok("--as", w, "check", profile, "--workspace"))
	}
	firstID := submit("Author", "pause")
	d.paused()
	defer func() { d.unblock(); d.ok("run") }()
	live := submit("Peer", "pause")
	mine := submit("Viewer", "pause")
	d.ok("--as", "Author", "cancel", firstID)
	for i := range 13 {
		submit("Author", fmt.Sprintf("queued%d", i))
	}
	status := d.ok("--as", "Viewer", "board", "--once")
	if status["active_jobs"] != float64(14) || status["active_jobs_hidden"] != float64(2) {
		t.Errorf("unreported queue depth %v, hidden %v", status["active_jobs"], status["active_jobs_hidden"])
	}
	for _, tc := range []struct {
		data M
		wait string
	}{
		{status, mine},
		{d.ok("--as", "Viewer", "jobs", "--limit", "1"), mine},
		{d.ok("--as", "Author", "jobs", "--limit", "1"), live},
	} {
		top := obj(list(tc.data["jobs"])[0])
		if top["profile"] != "pause" || top["status"] != "running" || fmt.Sprint(top["wait_request"]) != tc.wait {
			t.Errorf("running job with wait request %s hidden by newer jobs: %v", tc.wait, top)
		}
	}
	cmd := exec.Command(d.bin, "--as", "Viewer", "board", "--once")
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "atc --as Viewer wait "+mine) || !strings.Contains(string(out), "2 more active jobs") {
		t.Error("terminal omitted running request or remaining queue depth", err)
	}
}
