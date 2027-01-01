package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The process woken by submission can wait behind another check while
// a tool is replaced. Its inherited recipe ID describes the environment
// at admission. The available tools can change before dispatch.
func TestSubmittingRunnerRechecksQueuedTool(t *testing.T) {
	for _, mode := range []string{"ordinary", "final"} {
		t.Run(mode, func(t *testing.T) {
			d := newLab(t, "")
			d.barrier()
			tool := filepath.Join(d.base, "tool")
			writeTool := func(name string) {
				t.Helper()
				if err := os.WriteFile(tool, []byte("#!/bin/sh\necho "+name+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			writeTool("original")
			d.put("atc.toml", d.get("atc.toml")+fmt.Sprintf("\n[checks.tool]\ncommand=[%q]\n", tool))
			d.git("add", "atc.toml")
			d.git("commit", "-qm", "declare test tool")
			d.init()
			blocker := requestID(d.ok("check", "pause", "--workspace"))
			d.paused()
			defer d.unblock()
			args := []string{"check", "tool", "--workspace", "--wait"}
			if mode == "final" {
				args = append(args, "--final")
			}
			r := d.pausedCommand("wait-pending", func() {
				writeTool("replacement")
				d.unblock()
			}, args...)
			d.expect(assertion, "wait", blocker)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if mode == "final" {
				if r.code != stale || receiptOf(r.data)["stale"] == nil {
					t.Fatal("a changed runtime must stale the final", r.code)
				}
				return
			}
			if r.code != prerequisite || !strings.Contains(encode(r.data["error"]), "submitting environment") {
				t.Fatalf("expected a recoverable runtime mismatch, got %v", r.data["error"])
			}
			id := requestID(r.data)
			if pending := obj(d.expect(prerequisite, "receipt", id)["request"]); pending["status"] != "queued" {
				t.Fatal("lost original request")
			}
			writeTool("original")
			d.ok("run")
			if receiptOf(d.ok("wait", id))["attempt"] != float64(1) || d.ok("logs", id)["log"] != "original\n" {
				t.Fatal("original command did not run exactly once")
			}
		})
	}
}
