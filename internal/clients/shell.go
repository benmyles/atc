package clients

import (
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	labelRE = regexp.MustCompile(`^[a-zA-Z0-9_./:@+][a-zA-Z0-9_./:@+-]{0,149}$`)
	// A quote in a line comment cannot continue onto the next command.
	psToken = regexp.MustCompile(`#[^\n]*|(?:[^\s"';|&]+|"[^"]*"|'[^']*')+|[;|&\n]`)
)

// A cooperative check for recognizable direct Git commands, not a shell
// sandbox. Never expand variables, evaluate scripts or log the original text.
func inspectShell(command string, powerShell bool) (label string, git, replace bool, err error) {
	var calls shellCalls
	if powerShell {
		if calls.scanPowerShell(command) {
			return "", true, false, nil
		}
		return calls.result()
	}
	if len(command) > 256<<10 || !(strings.Contains(command, "git") || strings.Contains(command, "atc")) {
		return "", false, false, nil
	}
	script, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return "", false, false, nil
	}
	syntax.Walk(script, func(n syntax.Node) bool {
		call, ok := n.(*syntax.CallExpr)
		if ok && blockedGit(call.Args) {
			git = true
		}
		return !git
	})
	if git {
		return "", true, false, nil
	}
	// Binding is stricter. Ignore declarations of functions, shell examples,
	// nested scripts, conditionals, command substitutions and here-doc bodies.
	for _, stmt := range script.Stmts {
		calls.scanStatement(stmt)
	}
	return calls.result()
}

// A single native tool call can establish only one worker binding. A
// preliminary inspection must not hide a later replacement or select a
// worker on behalf of a lead inspecting several labels.
type shellCalls struct {
	worker, inspected string
	replace, several  bool
	err               error
}

func (c *shellCalls) result() (string, bool, bool, error) {
	if c.err != nil {
		return "", false, false, c.err
	}
	if c.worker == "" && !c.several {
		return c.inspected, false, false, nil
	}
	return c.worker, false, c.replace, nil
}

func (c *shellCalls) atc(args []string) {
	label, replace := startBinding(args)
	if label == "" {
		var inspection bool
		label, inspection = prefixBinding(args)
		if label == "" {
			return
		}
		if inspection {
			if c.inspected != "" && c.inspected != label {
				c.several = true
			}
			c.inspected = label
			return
		}
	}
	switch {
	case c.worker != "" && c.worker != label:
		c.err = errors.New("multiple worker labels in one shell call. Use separate clients for different workers")
	case c.worker != "" && (c.replace || replace):
		c.err = errors.New("run atc --as WORKER start TASK --new in a separate shell call before other worker actions")
	default:
		c.worker, c.replace = label, replace
	}
}

// Only a global prefix can bind a non-start command. Stop at the command
// name to avoid mistaking a message, filename or forwarded flag for a label.
func prefixBinding(args []string) (string, bool) {
	var label string
	var task bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		flag, value, has := strings.Cut(arg, "=")
		switch flag {
		case "--json":
			continue
		case "--as", "--session":
			if !has {
				i++
				if i == len(args) {
					return "", false
				}
				value = args[i]
			}
			if flag == "--as" {
				if label != "" || !labelRE.MatchString(value) {
					return "", false
				}
				label = value
			}
		default:
			if label == "" {
				return "", false
			}
			if task {
				return label, arg == "list" || arg == "--" && i+1 < len(args) && args[i+1] == "list"
			}
			// As in the CLI, a help flag takes precedence over any
			// action, unless it is a literal argument after --.
			for _, v := range args[i:] {
				if v == "--" {
					break
				}
				if v == "-h" || v == "--help" {
					return label, true
				}
			}
			switch arg {
			case "status", "board", "next", "explain", "review", "doctor", "help", "version", "--version", "hooks", "diff", "history", "show", "jobs", "logs", "receipt", "events":
				return label, true
			case "task":
				// Global options may precede the task subcommand.
				task = true
				continue
			case "inbox":
				for _, v := range args[i+1:] {
					if v == "" || v == "--ack" || strings.HasPrefix(v, "--ack=") {
						return label, false
					}
				}
				return label, true
			}
			// A tracked read records a version for this worker.
			return label, false
		}
	}
	return "", false
}

// Collect direct ATC calls and report any blocked Git command. Keep quoted
// PowerShell arguments together, including paths after the call operator (&).
func (c *shellCalls) scanPowerShell(command string) bool {
	var invoke bool
	var name string
	var args []string
	blocked := func() bool {
		if name == "atc" {
			c.atc(args)
		}
		return (name == "git" || name == "git-lfs") && !readOnly(name, args)
	}
	for {
		pos := psToken.FindStringIndex(command)
		if pos == nil {
			return blocked()
		}
		word := command[pos[0]:pos[1]]
		command = command[pos[1]:]
		if strings.HasPrefix(word, "#") {
			continue
		}
		if len(word) == 1 && strings.ContainsAny(word, ";|&\n") {
			if blocked() {
				return true
			}
			invoke = word == "&"
			name, args = "", args[:0]
			continue
		}
		arg := strings.Trim(word, "'\"")
		if name == "" {
			base := path.Base(strings.ReplaceAll(arg, `\`, "/"))
			name = strings.TrimSuffix(strings.ToLower(base), ".exe")
			if name == "atc" && !invoke && (word[0] == '\'' || word[0] == '"') {
				name = "literal" // A quoted path alone is a string.
			}
		} else if name == "git" || name == "git-lfs" || name == "atc" {
			if word[0] != '\'' && strings.HasPrefix(arg, "$") {
				arg = "" // Unknown value, as for a Bash expansion.
			}
			args = append(args, arg)
		}
	}
}

// The CLI accepts worker labels on either side of a start command.
// Recognize that literal form without scanning filenames, notes or
// arguments passed through to another executable.
func startBinding(args []string) (string, bool) {
	var label string
	start, task, options := false, false, true
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if options && strings.HasPrefix(a, "--") {
			k, v, has := strings.Cut(a, "=")
			if seen[k] {
				return "", false
			}
			seen[k] = true
			switch k {
			case "--", "--json", "--new":
				if has {
					return "", false
				}
				if k == "--" {
					options = false
				}
			case "--as", "--session", "--client":
				if !has {
					i++
					if i >= len(args) || strings.HasPrefix(args[i], "--") {
						return "", false
					}
					v = args[i]
				}
				if v == "" {
					return "", false
				}
				if k == "--as" {
					label = v
				}
			default:
				return "", false
			}
			continue
		}
		if !start {
			if a != "start" || !options {
				return "", false
			}
			start = true
		} else {
			n, err := strconv.Atoi(a)
			if err != nil || n < 1 || task {
				return "", false
			}
			task = true
		}
	}
	if !task || !labelRE.MatchString(label) {
		return "", false
	}
	return label, seen["--new"]
}

func blockedGit(args []*syntax.Word) bool {
	for len(args) > 0 {
		name := path.Base(literal(args[0]))
		args = args[1:]
		switch name {
		case "git", "git.exe", "git-lfs", "git-lfs.exe":
			words := make([]string, len(args))
			for i, w := range args {
				// The output path may be dynamic. The literal flag
				// already tells us that Git will write a file.
				if prefix, complete := literalPrefix(w.Parts); complete || strings.HasPrefix(prefix, "--output=") || quotedGitLocation(w, prefix) {
					words[i] = prefix
				}
			}
			return !readOnly(strings.TrimSuffix(name, ".exe"), words)
		case "command", "env", "exec", "sudo":
			for len(args) > 0 {
				s, complete := literalPrefix(args[0].Parts)
				if name == "env" && strings.Contains(s, "=") {
					args = args[1:] // The assignment value may be dynamic.
					continue
				}
				if !complete {
					break
				}
				if name == "command" && (s == "-v" || s == "-V") {
					return false // executable lookup
				}
				if name == "env" && (s == "-u" || s == "--unset" || s == "-C" || s == "--chdir") && len(args) > 1 {
					args = args[2:]
					continue
				}
				if !strings.HasPrefix(s, "-") {
					break
				}
				args = args[1:]
			}
		default:
			return false
		}
	}
	return false
}

// A quoted value in --git-dir="$repo" stays in one argument. Do not infer
// a command from an expansion or allow an unquoted value to split into words.
func quotedGitLocation(w *syntax.Word, prefix string) bool {
	if !strings.HasPrefix(prefix, "--git-dir=") && !strings.HasPrefix(prefix, "--work-tree=") && !strings.HasPrefix(prefix, "--attr-source=") {
		return false
	}
	for _, part := range w.Parts {
		switch part.(type) {
		case *syntax.Lit, *syntax.DblQuoted:
		default:
			return false
		}
	}
	return true
}

// Return true for direct ATC calls and simple setup commands that may
// precede another direct call in an && chain.
func (c *shellCalls) scanStatement(stmt *syntax.Stmt) bool {
	if stmt.Background || stmt.Negated {
		return false
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		return c.scanStatement(cmd.X) && cmd.Op == syntax.AndStmt && c.scanStatement(cmd.Y)
	case *syntax.DeclClause:
		return cmd.Variant.Value == "export"
	case *syntax.CallExpr:
		args := cmd.Args
		if len(args) == 0 {
			return true // assignments
		}
		switch path.Base(literal(args[0])) {
		case "set", "cd", "cat", "pwd":
			return true
		case "atc":
			words := make([]string, len(args)-1)
			for i, w := range args[1:] {
				words[i] = literal(w)
			}
			c.atc(words)
			return true
		}
	}
	return false
}

func literal(w *syntax.Word) string {
	if s, complete := literalPrefix(w.Parts); complete {
		return s
	}
	return ""
}

// Join adjacent literal and quoted parts without evaluating expansions.
func literalPrefix(parts []syntax.WordPart) (string, bool) {
	var b strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return b.String(), false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return b.String(), false
			}
			s, complete := literalPrefix(p.Parts)
			b.WriteString(s)
			if !complete {
				return b.String(), false
			}
		default:
			return b.String(), false
		}
	}
	return b.String(), true
}
