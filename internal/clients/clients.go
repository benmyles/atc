package clients

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

type client struct {
	file, skills, matcher string
	lifecycle             []string
}

var names = []string{"codex", "claude", "droid", "agy"}
var hosts = map[string]client{
	"codex":  {".codex/hooks.json", ".agents/skills", "^(Bash|apply_patch|Read|Edit|MultiEdit|Write)$", []string{"SubagentStop", "SessionEnd"}},
	"claude": {".claude/settings.json", ".claude/skills", "^(Bash|PowerShell|Read|Edit|MultiEdit|Write|NotebookEdit)$", []string{"SubagentStop", "SessionEnd"}},
	"droid":  {".factory/hooks.json", ".agents/skills", "^(Execute|Read|Create|Edit|ApplyPatch)$", []string{"SubagentStop", "SessionEnd"}},
	"agy":    {".agents/hooks.json", ".agents/skills", "^(run_command|read_file|write_file|edit_file|view_file|write_to_file|replace_file_content|multi_replace_file_content)$", []string{"PreInvocation", "Stop"}},
}

func canonical(host string) string {
	switch host {
	case "antigravity":
		return "agy"
	case "claude-code":
		return "claude"
	}
	return host
}

var (
	ErrClient      = errors.New("specify codex, claude, droid or agy")
	ErrConflict    = errors.New("client settings conflict")
	ErrUnavailable = errors.New("client unavailable")
)

// Hooks returns a copyable project-local configuration for the given client.
// A single-quoted executable path avoids PATH lookup in hook processes.
func Hooks(host string) (json.RawMessage, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return hooksFor(canonical(host), exe)
}

func hooksFor(host, exe string) (json.RawMessage, error) {
	h, ok := hosts[host]
	if !ok {
		return nil, ErrClient
	}
	// JSON replaces invalid UTF-8, which would change the executable.
	if !filepath.IsAbs(exe) || !utf8.ValidString(exe) || strings.ContainsAny(exe, "\x00\r\n") {
		return nil, fmt.Errorf("%w. Use an absolute UTF-8 path to the ATC executable without line breaks", ErrConflict)
	}
	command := "'" + strings.ReplaceAll(exe, "'", "'\\''") + "' hook " + host
	handler := map[string]any{"type": "command", "command": command, "timeout": 15}
	events := map[string]any{}
	for _, name := range append([]string{"PreToolUse", "PostToolUse"}, h.lifecycle...) {
		group := map[string]any{"hooks": []any{handler}}
		if name == "PreToolUse" || name == "PostToolUse" {
			group["matcher"] = h.matcher
		} else if host == "agy" {
			group = handler
		}
		events[name] = []any{group}
	}
	config := map[string]any{"hooks": events}
	switch host {
	case "droid":
		config = events
	case "agy":
		config = map[string]any{"atc": events}
	}
	data, err := json.MarshalIndent(config, "", "  ")
	return append(data, '\n'), err
}

// Launch preserves the caller's cwd, terminal, process status and arguments.
// Hook installation, project trust, and sandbox access are separate choices.
func Launch(root, host, worker string, args []string) error {
	host = canonical(host)
	if _, ok := hosts[host]; !ok {
		return ErrClient
	}
	if !labelRE.MatchString(worker) {
		return errors.New("launch requires a worker label")
	}
	bin, err := exec.LookPath(host)
	if err != nil {
		return fmt.Errorf("%w. %s: %w", ErrUnavailable, host, err)
	}
	// Do not implicitly run a client binary supplied by the project.
	resolved, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(root, resolved); err != nil || filepath.IsLocal(rel) {
		return fmt.Errorf("%w. Use a client executable outside the checkout", ErrUnavailable)
	}
	env := []string{"ATC_AGENT=" + worker}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	for _, pair := range os.Environ() {
		switch {
		case strings.HasPrefix(pair, "ATC_AGENT="), strings.HasPrefix(pair, "ATC_SESSION="):
			continue // Never inherit a previous ATC session token.
		case strings.HasPrefix(pair, "PATH=") && filepath.Base(exe) == "atc":
			pair = "PATH=" + filepath.Dir(exe) + string(os.PathListSeparator) + strings.TrimPrefix(pair, "PATH=")
		}
		env = append(env, pair)
	}
	return syscall.Exec(bin, append([]string{host}, args...), env)
}
