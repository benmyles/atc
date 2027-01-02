// Package clients translates native client hooks to ATC operations.
// Coordination decisions, including lease generation checks, live in ATC.
package clients

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Event deliberately excludes prompts, commands, tool output and file contents.
// Session and Call are opaque correlation keys, not authentication credentials.
type Event struct {
	Host, Kind, Session, Cwd, Call, Worker string
	Paths                                  []string
	NewSession                             bool
	eventName                              string
}

// Keep native envelopes private. Both formats include sensitive fields we
// never need to deserialize, log, or pass through to the coordinator.
type payload struct {
	Name    string    `json:"hook_event_name"`
	Cwd     string    `json:"cwd"`
	Session string    `json:"session_id"`
	Caller  string    `json:"calling_session_id"`
	Agent   string    `json:"agent_id"`
	Turn    string    `json:"turn_id"`
	Message string    `json:"message_id"`
	Tool    string    `json:"tool_name"`
	ID      string    `json:"tool_use_id"`
	Args    arguments `json:"tool_input"`
	Error   string    `json:"error"`

	// Antigravity
	Event        string   `json:"hookEventName"`
	Conversation string   `json:"conversationId"`
	Workspaces   []string `json:"workspacePaths"`
	Idle         *bool    `json:"fullyIdle"`
	Continuing   bool     `json:"continuationActive"`
	Call         struct {
		ID   string    `json:"id"`
		Name string    `json:"name"`
		Args arguments `json:"args"`
	} `json:"toolCall"`
}

type arguments struct {
	Command     string `json:"command"`
	CommandLine string `json:"CommandLine"`
	File        string `json:"file_path"`
	Notebook    string `json:"notebook_path"`
	Path        string `json:"Path"`
	Target      string `json:"TargetFile"`
	Absolute    string `json:"AbsolutePath"`
	Patch       string `json:"patch"`
	Input       string `json:"input"`
}

const maxEvent = 16 << 20

func key(parts ...string) string {
	// JSON tuple. A delimiter within a client ID cannot turn it
	// into a distinct session's child or a different tool call.
	data, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Decode reads exactly one bounded JSON message. On failure, use the returned
// Event to report the error in the caller's native protocol.
func Decode(r io.Reader, host string) (Event, error) {
	if host == "" {
		host = "codex"
	}
	e := Event{Host: canonical(host), Kind: "other"}
	if _, ok := hosts[e.Host]; !ok {
		return e, errors.New("unknown hook client")
	}
	b, err := io.ReadAll(io.LimitReader(r, maxEvent+1))
	if err != nil || len(b) > maxEvent {
		return e, errors.New("cannot read hook input within 16 MiB")
	}
	var p payload
	if !utf8.Valid(b) || json.Unmarshal(b, &p) != nil {
		return e, errors.New("invalid hook input")
	}
	if e.Host == "agy" {
		p.Session, p.Agent, p.Name = p.Conversation, "", p.Event
		p.Tool, p.ID, p.Args = p.Call.Name, p.Call.ID, p.Call.Args
		if p.Cwd == "" && len(p.Workspaces) == 1 {
			p.Cwd = p.Workspaces[0]
		}
		if p.Cwd == "" && len(p.Workspaces) > 1 {
			e.eventName = p.Event
			return e, errors.New("ambiguous hook workspace")
		}
	}
	if p.Name == "" {
		return e, errors.New("missing hook event name")
	}
	e.Cwd, e.eventName = p.Cwd, p.Name
	if e.Cwd != "" && (!filepath.IsAbs(e.Cwd) || strings.ContainsRune(e.Cwd, 0)) {
		return e, errors.New("expected an absolute hook working directory")
	}
	if p.Session != "" || p.Agent != "" {
		e.Session = key(e.Host, "session", p.Session, p.Agent)
	} else if e.Host == "codex" && p.Turn != "" {
		e.Session = key(e.Host, "turn", p.Turn)
	}
	if p.ID != "" && e.Session != "" {
		e.Call = key(e.Session, "call", p.Tool, p.ID)
	}
	switch p.Name {
	case "SessionEnd", "SubagentStop", "Stop":
		// Modern Droid sends this in the child session. Older versions
		// also used the parent session, without a distinct caller ID.
		droidChild := e.Host == "droid" && p.Caller != "" && p.Caller != p.Session
		if p.Name == "SubagentStop" && p.Agent == "" && !droidChild {
			// Never use a parent session as a guess for a child.
			return e, nil
		}
		if p.Name == "Stop" && (e.Host != "agy" || p.Continuing || p.Idle != nil && !*p.Idle) {
			return e, nil
		}
		if e.Session != "" {
			e.Kind = "stop"
		}
		return e, nil
	case "PreInvocation":
		if e.Host == "agy" {
			e.Kind = "notice"
		}
		return e, nil
	case "PreToolUse", "PostToolUse":
		if p.Tool == "" {
			return e, errors.New("missing tool name")
		}
	default:
		return e, nil
	}
	pre := p.Name == "PreToolUse"
	if !pre {
		if p.Error != "" {
			return e, nil
		}
		if e.Host != "agy" {
			e.Kind = "notice"
		}
	}
	switch p.Tool {
	case "Bash", "PowerShell", "Execute", "run_command":
		if pre {
			command := p.Args.Command
			if p.Tool == "run_command" {
				command = p.Args.CommandLine
			}
			label, git, replace, err := inspectShell(command, p.Tool == "PowerShell")
			if err != nil {
				return e, err
			}
			if git {
				e.Kind = "direct-git"
			} else if label != "" {
				e.Kind, e.Worker, e.NewSession = "bind", label, replace
			}
		}
		return e, nil
	case "Read", "read_file", "view_file":
		if pre {
			return e, nil
		}
		e.Kind = "read"
	case "apply_patch", "ApplyPatch", "Write", "Create", "Edit", "MultiEdit", "NotebookEdit",
		"edit_file", "write_file", "write_to_file", "replace_file_content", "multi_replace_file_content":
		if e.Host == "droid" && e.Call == "" && p.Message != "" && e.Session != "" {
			// Droid can omit tool_use_id. Distinguish two edits to the
			// same file within one message without retaining the edits.
			// Decode nested objects and escaped strings before hashing.
			// Keep numbers exact, even when larger than float64 can hold.
			var input struct {
				Args map[string]any `json:"tool_input"`
			}
			decoder := json.NewDecoder(bytes.NewReader(b))
			decoder.UseNumber()
			if decoder.Decode(&input) != nil {
				return e, errors.New("invalid Droid tool input")
			}
			args, _ := json.Marshal(input.Args)
			e.Call = key(e.Session, "message", p.Tool, p.Message, fmt.Sprintf("%x", sha256.Sum256(args)))
		}
		if pre {
			e.Kind = "write"
		} else if e.Call != "" {
			e.Kind = "after-write"
		} else {
			return e, nil // A missing call ID cannot safely renew a newer claim.
		}
	default:
		return e, nil
	}
	if p.Tool == "apply_patch" || p.Tool == "ApplyPatch" {
		patch, err := uniqueArg(p.Args.Input, p.Args.Command, p.Args.Patch)
		if err != nil {
			return e, err
		}
		e.Paths, err = patchPaths(patch)
		return e, err
	}
	file, err := uniqueArg(p.Args.File, p.Args.Path, p.Args.Notebook, p.Args.Absolute, p.Args.Target)
	if err != nil {
		return e, err
	}
	e.Paths = []string{file}
	return e, nil
}

func uniqueArg(values ...string) (string, error) {
	var value string
	for _, arg := range values {
		if arg == "" {
			continue
		}
		if value != "" && arg != value {
			return "", errors.New("ambiguous file tool input")
		}
		value = arg
	}
	if value == "" || strings.ContainsRune(value, 0) {
		return "", errors.New("missing or invalid file tool input")
	}
	return value, nil
}

func patchPaths(patch string) ([]string, error) {
	var paths []string
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(patch, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if !strings.HasPrefix(line, "*** ") {
			continue // Added lines and context retain their patch prefix.
		}
		action, file, found := strings.Cut(line, ": ")
		if !slices.Contains([]string{"*** Add File", "*** Update File", "*** Delete File", "*** Move to"}, action) {
			if line == "*** Begin Patch" || line == "*** End Patch" || line == "*** End of File" {
				continue
			}
			return nil, errors.New("unknown patch header")
		}
		if !found || file == "" || strings.TrimSpace(file) != file || len(file) > 4096 || len(seen) >= 4096 {
			return nil, errors.New("missing, ambiguous or excessive patch paths")
		}
		if !seen[file] {
			seen[file] = true
			paths = append(paths, file)
		}
	}
	if len(paths) == 0 {
		return nil, errors.New("no paths found in file patch")
	}
	return paths, nil
}

// Reply requests a denial only before a tool call. A successful hook leaves
// the client's own approval flow intact and never replaces tool output.
func (e Event) Reply(w io.Writer, err error, notices []string) error {
	out := json.NewEncoder(w)
	deny := err != nil && (e.eventName == "" || e.eventName == "PreToolUse")
	if deny {
		reason := "atc: " + err.Error()
		if e.Host == "agy" {
			return out.Encode(map[string]string{"decision": "deny", "reason": reason})
		}
		return out.Encode(map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason,
		}})
	}
	if err != nil {
		notices = []string{err.Error()}
	}
	if len(notices) > 0 {
		msg := "atc: " + strings.Join(notices, "\n")
		switch {
		case e.Host == "agy" && e.eventName == "PreInvocation":
			return out.Encode(map[string]any{"injectSteps": []any{map[string]any{"systemMessage": map[string]string{"systemMessage": msg}}}})
		case e.Host != "agy" && e.eventName == "PostToolUse":
			return out.Encode(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": e.eventName, "additionalContext": msg}})
		}
	}
	return out.Encode(struct{}{})
}
