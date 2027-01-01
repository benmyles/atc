package integration_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestStoppedHooksStayQuietAndCannotReattach(t *testing.T) {
	fixture := setup(t)
	for _, host := range []string{"claude", "codex", "droid", "agy"} {
		t.Run(host, func(t *testing.T) {
			p := fixture
			p.t = t
			worker := "worker-" + host
			task := p.atc("task", "add", "task-"+host, "--owner", worker)
			id := fmt.Sprint(task["id"])
			tool, arg, end := "Bash", "command", "SessionEnd"
			file, edit := object{"file_path": "app.go"}, "Edit"
			switch host {
			case "droid":
				tool = "Execute"
			case "agy":
				tool, arg, end = "run_command", "CommandLine", "Stop"
				file, edit = object{"Path": "app.go"}, "edit_file"
			}
			bind := object{arg: "atc --as " + worker + " start " + id}
			p.send(host, pre, tool, "start", bind, false)
			p.atc("--as", worker, "start", id)
			p.atc("task", "note", id, "pending", "--to", worker)
			notice := func() string {
				if host == "agy" {
					return p.send(host, "PreInvocation", "", "", nil, false)
				}
				return p.send(host, post, tool, "inspect", object{arg: "pwd"}, false)
			}
			if !strings.Contains(notice(), "atc --as "+worker+" inbox") {
				t.Fatal("active worker did not receive its reminder")
			}
			p.send(host, pre, edit, "original", file, false)
			p.atc("--as", worker, "stop")
			if got := strings.TrimSpace(notice()); got != "{}" {
				t.Error("stopped worker received a reminder", got)
			}
			p.send(host, pre, edit, "late", file, true)

			p.atc("--as", worker, "start", id)
			p.atc("--as", worker, "claim", "app.go")
			claims := p.atc("status")["claims"]
			if got := strings.TrimSpace(notice()); got != "{}" {
				t.Error("old client received a reminder after replacement", got)
			}
			if got := strings.TrimSpace(p.send(host, post, edit, "original", file, false)); got != "{}" {
				t.Error("late write callback received a reminder", got)
			}
			p.send(host, pre, tool, "late-start", bind, true)
			p.send(host, pre, edit, "later", file, true)
			p.send(host, end, "", "", nil, false)
			if !reflect.DeepEqual(claims, p.atc("status")["claims"]) {
				t.Fatal("late hook changed the new session's claim")
			}
			p.atc("--as", worker, "stop")
		})
	}
}
