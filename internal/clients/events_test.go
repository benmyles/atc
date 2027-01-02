package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

type fields map[string]any

// Synthetic client payloads with unrelated private fields. The hook must
// return only routing data, even when decoding a client error.
func message(host, name, tool string, args fields) fields {
	p := fields{"cwd": "/work", "transcript_path": "private", "prompt": "private", "result": "private"}
	if host == "agy" {
		p["hookEventName"], p["conversationId"] = name, "shared"
		p["toolCall"] = fields{"name": tool, "args": args, "id": "same"}
	} else {
		p["hook_event_name"], p["session_id"] = name, "shared"
		p["tool_name"], p["tool_input"] = tool, args
		if host == "droid" {
			p["message_id"] = "same"
		} else {
			p["tool_use_id"] = "same"
		}
	}
	return p
}

func decode(t *testing.T, host string, p fields) Event {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	e, err := Decode(bytes.NewReader(b), host)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(e)
	if err != nil || bytes.Contains(data, []byte("private")) {
		t.Fatalf("private data in decoded event, marshal error %v", err)
	}
	return e
}

func reply(t *testing.T, e Event, err error, notices ...string) string {
	t.Helper()
	var b bytes.Buffer
	if err := e.Reply(&b, err, notices); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(b.Bytes()) {
		t.Fatal("non-JSON hook output")
	}
	return strings.TrimSpace(b.String())
}

func TestNativeHooks(t *testing.T) {
	const pre, post = "PreToolUse", "PostToolUse"
	const patch = "*** Begin Patch\r\n*** Update File: lib/a b.go\r\n*** Move to: lib/c.go\r\n@@\n+*** Add File: private\n*** Delete File: d\n*** Add File: e\n+private\n*** End Patch"
	ids := map[string]bool{}
	for _, tt := range []struct {
		host, shell, arg, edit, read string
		input                        fields
		paths                        []string
	}{
		{"codex", "Bash", "command", "apply_patch", "Read", fields{"command": patch}, []string{"lib/a b.go", "lib/c.go", "d", "e"}},
		{"claude", "Bash", "command", "NotebookEdit", "Read", fields{"notebook_path": "book.ipynb", "new_source": "private"}, []string{"book.ipynb"}},
		{"droid", "Execute", "command", "ApplyPatch", "Read", fields{"input": patch}, []string{"lib/a b.go", "lib/c.go", "d", "e"}},
		{"agy", "run_command", "CommandLine", "write_file", "read_file", fields{"Path": "/work/one", "Content": "private"}, []string{"/work/one"}},
	} {
		t.Run(tt.host, func(t *testing.T) {
			send := func(name, tool string, args fields) Event {
				return decode(t, tt.host, message(tt.host, name, tool, args))
			}
			bind := send(pre, tt.shell, fields{tt.arg: "atc --as W2 start 2"})
			if bind.Host != tt.host || bind.Kind != "bind" || bind.Worker != "W2" || bind.Cwd != "/work" || bind.Session == "" || ids[bind.Session] {
				t.Fatal(bind)
			}
			ids[bind.Session] = true
			p := send(pre, tt.edit, tt.input)
			if p.Kind != "write" || p.Session != bind.Session || p.Worker != "" || p.Call == "" || ids[p.Call] || !reflect.DeepEqual(p.Paths, tt.paths) {
				t.Fatal(p)
			}
			ids[p.Call] = true
			q := send(post, tt.edit, tt.input)
			if q.Kind != "after-write" || q.Call != p.Call || q.Session != p.Session || !reflect.DeepEqual(q.Paths, p.Paths) {
				t.Fatal(q)
			}
			r := send(post, tt.read, fields{"file_path": "a.go"})
			if r.Kind != "read" || r.Session != p.Session || !reflect.DeepEqual(r.Paths, []string{"a.go"}) {
				t.Fatal(r)
			}
			if a := send(pre, tt.read, fields{"file_path": "a.go"}); a.Kind != "other" {
				t.Fatal(a)
			}
			if a := send(pre, tt.shell, fields{tt.arg: "git status"}); a.Kind != "other" {
				t.Fatal(a)
			}
			if a := send(pre, tt.shell, fields{tt.arg: "git add file"}); a.Kind != "direct-git" {
				t.Fatal(a)
			}
			denied := reply(t, p, errors.New("held by W1"))
			if !strings.Contains(denied, "held by W1") || !strings.Contains(denied, `"deny"`) {
				t.Fatal(denied)
			}
			if got := reply(t, p, nil); got != "{}" {
				t.Fatal("hook should not grant permission", got)
			}
			if tt.host == "agy" {
				if !strings.Contains(denied, `"decision":"deny"`) || strings.Contains(denied, "permissionDecision") {
					t.Fatal(denied)
				}
				if out := reply(t, q, nil, "read file again"); out != "{}" {
					t.Fatal(out)
				}
				if n := send("PreInvocation", "", nil); n.Kind != "notice" || !strings.Contains(reply(t, n, nil, "re-read"), "injectSteps") {
					t.Fatal(n)
				}
			} else {
				if !strings.Contains(denied, `"permissionDecision":"deny"`) || !strings.Contains(denied, `"hookEventName":"PreToolUse"`) {
					t.Fatal(denied)
				}
				if out := reply(t, q, nil, "re-read"); !strings.Contains(out, `"additionalContext"`) || !strings.Contains(out, `"hookEventName":"PostToolUse"`) {
					t.Fatal(out)
				}
			}
		})
	}
}

func TestLifecycleAndLateReplies(t *testing.T) {
	t.Setenv("ATC_AGENT", "parent")
	for _, host := range []string{"claude", "codex", "droid"} {
		parent := message(host, "PreToolUse", "Write", fields{"file_path": "x"})
		main := decode(t, host, parent)
		parent["agent_id"] = "child"
		sub := decode(t, host, parent)
		if main.Worker != "" || sub.Worker != "" || sub.Session == main.Session || sub.Call == main.Call {
			t.Fatal("inherited parent identity")
		}
		p := message(host, "SubagentStop", "", nil)
		if e := decode(t, host, p); e.Kind == "stop" {
			t.Fatal("childless stop used parent ID")
		}
		p["agent_id"] = "child"
		if e := decode(t, host, p); e.Kind != "stop" || e.Session != sub.Session {
			t.Fatal(e)
		}
		if e := decode(t, host, message(host, "SessionEnd", "", nil)); e.Kind != "stop" || e.Session != main.Session {
			t.Fatal(e)
		}
		parent["hook_event_name"] = "PostToolUse"
		delete(parent, "tool_use_id")
		delete(parent, "message_id")
		if e := decode(t, host, parent); e.Kind == "after-write" || e.Call != "" {
			t.Fatal("renewed without correlation ID")
		}
	}
	droid := message("droid", "SubagentStop", "", nil)
	droid["calling_session_id"] = "parent"
	if e := decode(t, "droid", droid); e.Kind != "stop" || e.Session != decode(t, "droid", message("droid", "SessionEnd", "", nil)).Session {
		t.Fatal(e)
	}
	droid["calling_session_id"] = "shared"
	if e := decode(t, "droid", droid); e.Kind == "stop" {
		t.Fatal("ambiguous Droid caller")
	}
	p := message("agy", "Stop", "", nil)
	p["rootConversationId"], p["conversationId"] = "parent", "child"
	p["continuationActive"] = true
	if e := decode(t, "agy", p); e.Kind == "stop" {
		t.Fatal(e)
	}
	p["continuationActive"] = false
	p["workspacePaths"] = []string{"/work"}
	delete(p, "cwd")
	if e := decode(t, "agy", p); e.Kind != "stop" || e.Cwd != "/work" || e.Worker != "" {
		t.Fatal(e)
	}
	p["workspacePaths"] = []string{"/work", "/second"}
	data, err := json.Marshal(p)
	if _, e := Decode(bytes.NewReader(data), "agy"); err != nil || e == nil {
		t.Fatal("guessed workspace")
	}
	p = message("agy", "PostToolUse", "write_file", fields{"Path": "a"})
	p["error"] = "private"
	if e := decode(t, "agy", p); e.Kind == "after-write" {
		t.Fatal(e)
	}
}

func TestDroidMessageHasSeveralCalls(t *testing.T) {
	p := message("droid", "PreToolUse", "Edit", fields{"file_path": "a", "new_str": "private first"})
	first := decode(t, "droid", p)
	p["hook_event_name"] = "PostToolUse"
	p["tool_response"] = "private result"
	if first.Call == "" || decode(t, "droid", p).Call != first.Call {
		t.Fatal("post did not match the pre-tool key")
	}
	p["hook_event_name"] = "PreToolUse"
	p["tool_input"].(fields)["new_str"] = "private second"
	if next := decode(t, "droid", p); next.Call == first.Call {
		t.Fatal("different edit within a message reused its key")
	}
}

func TestDroidMessageMatchesEquivalentInputs(t *testing.T) {
	keyFor := func(event, input string) string {
		t.Helper()
		body := `{"session_id":"s","message_id":"m","tool_name":"Edit","hook_event_name":"` + event + `","tool_input":` + input + `}`
		ev, err := Decode(strings.NewReader(body), "droid")
		if err != nil || ev.Call == "" {
			t.Fatalf("missing callback key for %s: %v", event, err)
		}
		return ev.Call
	}
	const original = `{"file_path":"a","new_str":"text","options":{"line":9007199254740992,"all":false}}`
	pre := keyFor("PreToolUse", original)
	for _, equivalent := range []string{
		strings.Replace(original, "text", `te\u0078t`, 1),
		`{"options":{"all":false,"line":9007199254740992},"new_str":"text","file_path":"a"}`,
	} {
		if keyFor("PostToolUse", equivalent) != pre {
			t.Error("equivalent JSON input lost its pre-tool call")
		}
	}
	if keyFor("PreToolUse", strings.Replace(original, "9007199254740992", "9007199254740993", 1)) == pre {
		t.Error("distinct numeric tool arguments were rounded together")
	}
}

func TestShell(t *testing.T) {
	for _, tt := range []struct {
		script, label string
		git           bool
	}{
		{"atc --as W1 start 12", "W1", false},
		{"atc start 12 --as W1", "W1", false},
		{"atc --json start --as=W2 7", "W2", false},
		{"atc start --client demo '7' --as 'W3'", "W3", false},
		{"atc start 7 -- --as W4", "", false},
		{"atc start 7 --client=--as=X", "", false},
		{"atc start help --as W4", "", false},
		{"atc start 7 --as W4 --help", "", false},
		{"atc start 7 --as $WORKER", "", false},
		{"atc launch claude -- start 12 --as W1", "", false},
		{"atc task note 7 'start 12 --as W1'", "", false},
		{"atc --json --as W1 start 12", "W1", false},
		{"atc --session abc --as W1 status", "W1", false},
		{"atc read -- --as W1 status", "", false},
		{"command -v git", "", false},
		{"env X=1 /usr/bin/git status", "", false},
		{"cd src && git diff | cat", "", false},
		{"cd src && '/usr/bin/atc' --as 'W2' read main.go | head", "W2", false},
		{"A=1; export X=y && atc --as=W3 start 2", "W3", false},
		{"atc --as W1 start 1; command git log", "W1", false},
		{"echo $(git status)", "", false},
		{"echo 'git commit' # atc --as W1 start 1", "", false},
		{"echo $(atc --as W4 status)", "", false},
		{"cat <<'EOF'\ngit add .\natc --as W2 claim f\nEOF", "", false},
		{"if false; then atc --as W1 status; fi", "", false},
		{"false && atc --as W1 claim file", "", false},
		{"example() { atc --as W1 status; }", "", false},
		{"other-atc --as W8 status", "", false},
		{"atc --as $WORKER status", "", false},
		{"atc --as 'bad label' start 1", "", false},
		{"atc --as W3 'invalid", "", false},
	} {
		if label, git, _, err := inspectShell(tt.script, false); err != nil || label != tt.label || git != tt.git {
			t.Errorf("%q: %q %v", tt.script, label, git)
		}
	}
	if label, git, _, err := inspectShell(`& C:\tools\atc.exe --as W1 start 7`, true); err != nil || label != "W1" || git {
		t.Fatal("PowerShell label")
	}
	if _, git, _, err := inspectShell(`git.exe log`, true); err != nil || git {
		t.Fatal("PowerShell Git")
	}
}

func TestDirectReplacementStart(t *testing.T) {
	for _, tc := range []struct {
		command string
		replace bool
	}{
		{"atc --as W1 start 1 --new", true},
		{"atc start 1 --as W1 --new", true},
		{"atc --json start --new --as=W1 2", true},
		{"cd src && atc --json --as=W1 start --client demo --new 1", true},
		{"atc --as W1 --json start --new 1 --help", false},
		{"atc --as W1 start 1 -- --new", false},
		{"atc --as W1 read -- --new", false},
		{"atc --as W1 task note 1 -- '--new'", false},
		{"atc --as W1 launch codex -- start 1 --new", false},
		{"atc --as W1 status; echo start --new", false},
	} {
		for _, host := range []string{"codex", "claude", "droid", "agy"} {
			tool, key := "Bash", "command"
			switch host {
			case "droid":
				tool = "Execute"
			case "agy":
				tool, key = "run_command", "CommandLine"
			}
			e := decode(t, host, message(host, "PreToolUse", tool, fields{key: tc.command}))
			if e.Worker != "W1" || e.NewSession != tc.replace {
				t.Errorf("%s %q: %v", host, tc.command, e)
			}
		}
	}
	if _, _, newSession, err := inspectShell(`& C:\tools\atc.exe --as W1 start 7 --new`, true); err != nil || !newSession {
		t.Fatal("missing replacement for PowerShell")
	}
	if w, _, replace, err := inspectShell(`& C:\tools\atc.exe start 7 --as W1 --new`, true); err != nil || w != "W1" || !replace {
		t.Fatal("missed a trailing worker option in PowerShell")
	}
}

func TestInvalidInput(t *testing.T) {
	for _, raw := range []string{
		"null", "{}", "{}{}", "{",
		`{"hook_event_name":"PreToolUse","cwd":"relative"}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Edit","tool_input":{"file_path":"a","Path":"b"}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":"*** Unsupported: private"}}`,
		`{"hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"content":"private"}}`,
	} {
		e, err := Decode(strings.NewReader(raw), "claude")
		if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(reply(t, e, err), `"deny"`) {
			t.Fatal("expected sanitized rejection")
		}
	}
	if _, err := Decode(strings.NewReader("{}"), "unknown"); err == nil {
		t.Fatal("unknown host")
	}
	oversized := io.LimitReader(zeroes{}, maxEvent+300)
	e, err := Decode(oversized, "agy")
	if err == nil || !strings.Contains(reply(t, e, err), `"decision":"deny"`) {
		t.Fatal("oversized payload")
	}
}

type zeroes struct{}

func (zeroes) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func FuzzHook(f *testing.F) {
	f.Add(`{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_input":{"command":"*** Add File: path"}}`)
	f.Add(`{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"atc --as W1 start 1"}}`)
	f.Add(`{"hookEventName":"Stop","conversationId":"s"}`)
	f.Fuzz(func(t *testing.T, raw string) {
		for _, host := range names {
			e, err := Decode(strings.NewReader(raw), host)
			if err == nil && e.Kind == "write" && len(e.Paths) == 0 {
				t.Fatal("missing target")
			}
			if out := reply(t, e, err); strings.Contains(out, `"permissionDecision":"allow"`) || strings.Contains(out, `"overwriteResult"`) {
				t.Fatal("unsafe response")
			}
		}
	})
}

func TestReadOnlyGitCommands(t *testing.T) {
	for _, command := range []string{
		"git status --short", "git --version", "git lfs version", "git-lfs env", "git lfs ls-files -l", "git lfs status",
		"git --no-pager -C 'source tree' -c color.ui=false diff --cached -- file", "git show HEAD:file", "git log --oneline | head",
		"git --git-dir=/repo/.git --work-tree=/repo rev-parse HEAD", "git ls-files -z", "git cat-file -p HEAD",
		"git branch -avv", "git branch --show-current", "git branch --list 'topic/*'", "git tag --points-at HEAD",
		"git config --local --get user.name", "git config --list --show-origin", "git config remote.origin.url",
		"git remote -v", "git remote get-url origin", "git worktree list --porcelain", "git stash show -p", "git reflog show",
		"git symbolic-ref --short HEAD", "git diff -- --output", "git hash-object --stdin", "git grep foo",
		"git merge-base --is-ancestor HEAD main", "command git check-attr filter -- a", "git for-each-ref refs/heads",
	} {
		if _, blocked, _, err := inspectShell(command, false); err != nil || blocked {
			t.Errorf("denied %q", command)
		}
	}
	for _, command := range []string{
		"git commit -am msg", "git -C src reset --hard", "git -c color.ui=auto push", "git switch main", "git checkout -- f",
		"git status && git add .", "git diff | command git apply", "echo $(git clean -fd)", "env X=1 /usr/bin/git fetch",
		"git branch foo", "git branch -D foo", "git branch --list -m a b", "git branch --color foo", "git tag latest",
		"git config user.name value", "git config --global --unset user.name", "git config set a.b val", "git remote set-url origin x",
		"git worktree prune", "git stash", "git stash pop", "git reflog expire --all", "git symbolic-ref HEAD refs/heads/foo",
		"git hash-object -w f", "git diff --output=patch", "git fsck --lost-found", "git unknown", "git $verb file",
		"git lfs install", "git lfs track '*.bin'", "git lfs pull", "git-lfs push origin main", "git lfs lock asset",
		"git status; atc --as W start 3; git reset",
	} {
		if _, blocked, _, err := inspectShell(command, false); err != nil || !blocked {
			t.Errorf("allowed %q", command)
		}
	}
	for command, want := range map[string]bool{
		`& C:\tools\git.exe -C repo status`: false, "git diff | Out-String": false, "git.exe status; git.exe push": true,
		"git lfs ls-files": false, "git lfs fetch": true, "git add file": true,
	} {
		if _, blocked, _, err := inspectShell(command, true); err != nil || blocked != want {
			t.Errorf("PowerShell: %q", command)
		}
	}
}
