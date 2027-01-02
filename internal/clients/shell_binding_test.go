package clients

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestShellToolBindings(t *testing.T) {
	for _, tool := range []string{"Bash", "PowerShell"} {
		t.Run(tool, func(t *testing.T) {
			for _, tc := range []struct {
				command, kind, worker string
				newSession            bool
			}{
				{"atc --as W1 status; atc --as W2 status", "other", "", false},
				{"atc --as W1 next --mine; atc --as W2 diff --mine", "other", "", false},
				{"atc --as W1 task list; atc --as W2 inbox", "other", "", false},
				{"atc --as W1 task --json list; atc --as W2 task --json list", "other", "", false},
				{"atc --as W1 task --session abc list; atc --as W2 task -- list", "other", "", false},
				{"atc --as W1 --version; atc --as W2 --version", "other", "", false},
				{"atc --as W1 claim --help; atc --as W2 start -h", "other", "", false},
				{"atc --as W1 --help; atc --as W2 status", "other", "", false},
				{"atc --as W1 claim --help; atc --as W2 start 2 --new", "bind", "W2", true},
				{"atc --as W1 status; atc --as W1 inbox", "bind", "W1", false},
				{"atc --as W1 status # example; atc --as W2 claim a", "bind", "W1", false},
				{"atc --as W1 status # comment\ngit add .", "direct-git", "", false},
				{"atc --as W1 status #'example\natc --as W1 start 1 --new\n#'", "bind", "W1", true},
				{"#'example\ngit add .\n#'", "direct-git", "", false},
				{"atc --as W1 status; atc --as W2 claim a", "bind", "W2", false},
				{"atc --as W1 task note 1 'ready' --to W2; atc --as W1 inbox", "bind", "W1", false},
				{"atc --as W1 handoff 1 --to W2", "bind", "W1", false},
				{"atc --as W1 task note 1 '--as W2' --to W2", "bind", "W1", false},
				{"atc --as W1 status; atc --as W1 start 7 --new", "bind", "W1", true},
				{"atc start 7 --as W1 --new; atc --as W1 inbox", "bind", "W1", true},
				{"atc --as W1 status && atc --as W1 start 7 --new", "bind", "W1", true},
				{"atc --as W1 claim a; atc --as W1 claim b", "bind", "W1", false},
				{"atc --as W1 task note 1 'x; atc --as W2 claim x'", "bind", "W1", false},
				{"atc --as W1 status; atc --as W2 claim a; git add .", "direct-git", "", false},
				{"atc --as W1 --as W2 status", "other", "", false},
				{"atc --as W1 task note 1 '--as W2' --to W2; atc --as W2 status", "bind", "W1", false},
			} {
				e := decode(t, "claude", message("claude", "PreToolUse", tool, fields{"command": tc.command}))
				if e.Kind != tc.kind || e.Worker != tc.worker || e.NewSession != tc.newSession {
					t.Errorf("%q: got %+v", tc.command, e)
				}
			}
			for _, cmd := range []string{
				"atc --as W1 claim a; atc --as W2 claim b",
				"atc --as W1 read a && atc --as W2 claim b",
				"atc --as W1 claim -- --help; atc --as W2 claim b",
				"atc --as W1 task --json note 1 list; atc --as W2 claim b",
				"atc --as W1 task --session list note 1 hello; atc --as W2 claim b",
				"atc --as W1 launch codex -- --help; atc --as W2 claim b",
				"atc --as W1 inbox --ack 1; atc --as W2 release",
				"atc --as W1 claim a; atc --as W1 start 7 --new",
				"atc --as W1 start 7 --new; atc --as W1 release",
				"atc --as W1 start 7 --new; atc --as W1 start 8 --new",
			} {
				data, _ := json.Marshal(message("claude", "PreToolUse", tool, fields{"command": cmd}))
				e, err := Decode(bytes.NewReader(data), "claude")
				if err == nil || !strings.Contains(err.Error(), "separate") || !strings.Contains(reply(t, e, err), `"deny"`) || e.Worker != "" {
					t.Errorf("%q should be split into separate requests: %+v, %v", cmd, e, err)
				}
			}
		})
	}
}

func TestPowerShellBindingWithQuotedExecutable(t *testing.T) {
	const command = `& 'C:\Program Files\Tools\atc.exe' start '7' --as 'W1' --new`
	e := decode(t, "claude", message("claude", "PreToolUse", "PowerShell", fields{"command": command}))
	if e.Kind != "bind" || e.Worker != "W1" || !e.NewSession {
		t.Fatal("quoted executable lost the replacement request", e)
	}
	for _, text := range []string{`'atc' --as W1 start 1`, `Write-Output "atc --as W1 start 1"`, `atc --as $Worker start 1`} {
		e = decode(t, "claude", message("claude", "PreToolUse", "PowerShell", fields{"command": text}))
		if e.Kind != "other" {
			t.Fatal("guessed a worker from an example or variable", e)
		}
	}
}
