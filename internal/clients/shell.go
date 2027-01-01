package clients

import (
	"path"
	"regexp"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	labelRE   = regexp.MustCompile(`^[a-zA-Z0-9_./:@+][a-zA-Z0-9_./:@+-]{0,149}$`)
	psATC     = regexp.MustCompile(`(?i)^[ \t]*(?:&[ \t]+)?(?:[^ \t"'\n]*[/\\])?atc(?:\.exe)?[ \t]+--as(?:[ \t]+|=)([^\s;|&]+)[ \t]+`)
	psLiteral = regexp.MustCompile(`(?i)^[ \t]*(?:&[ \t]+)?(?:[^ \t"'\n]*[/\\])?atc(?:\.exe)?[ \t]+([a-z0-9_./:@+= \t-]+)$`)
	psToken   = regexp.MustCompile(`(?:[^\s"';|&]+|"[^"]*"|'[^']*')+|[;|&\n]`)
)

// A cooperative check for recognizable direct Git commands, not a shell
// sandbox. Never expand variables, evaluate scripts or log the original text.
func inspectShell(command string, powerShell bool) (label string, git, replace bool) {
	if powerShell {
		if blockedPowerShellGit(command) {
			return "", true, false
		}
		if m := psLiteral.FindStringSubmatch(command); m != nil {
			if name, fresh := startBinding(strings.Fields(m[1])); name != "" {
				return name, false, fresh
			}
		}
		if m := psATC.FindStringSubmatch(command); m != nil && labelRE.MatchString(m[1]) {
			return m[1], false, false
		}
		return "", false, false
	}
	if len(command) > 256<<10 || !(strings.Contains(command, "git") || strings.Contains(command, "atc")) {
		return "", false, false
	}
	script, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return "", false, false
	}
	syntax.Walk(script, func(n syntax.Node) bool {
		call, ok := n.(*syntax.CallExpr)
		if ok && blockedGit(call.Args) {
			git = true
		}
		return !git
	})
	if git {
		return "", true, false
	}
	// Binding is stricter. Ignore declarations of functions, shell examples,
	// nested scripts, conditionals, command substitutions and here-doc bodies.
	for _, stmt := range script.Stmts {
		name, _, replace := binding(stmt)
		if name != "" {
			return name, false, replace
		}
	}
	return "", false, false
}

// Keep quoted PowerShell arguments together, including a command path
// following the call operator (&). Never evaluate a script or expression.
func blockedPowerShellGit(command string) bool {
	var name string
	var args []string
	blocked := func() bool {
		return (name == "git" || name == "git-lfs") && !readOnly(name, args)
	}
	for {
		pos := psToken.FindStringIndex(command)
		if pos == nil {
			return blocked()
		}
		word := command[pos[0]:pos[1]]
		command = command[pos[1]:]
		if len(word) == 1 && strings.ContainsAny(word, ";|&\n") {
			if blocked() {
				return true
			}
			name, args = "", args[:0]
			continue
		}
		arg := strings.Trim(word, "'\"")
		if name == "" {
			base := path.Base(strings.ReplaceAll(arg, `\`, "/"))
			name = strings.TrimSuffix(strings.ToLower(base), ".exe")
		} else if name == "git" || name == "git-lfs" {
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
				if prefix, complete := literalPrefix(w.Parts); complete || strings.HasPrefix(prefix, "--output=") {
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

func binding(stmt *syntax.Stmt) (label string, setup, replace bool) {
	if stmt.Background || stmt.Negated {
		return "", false, false
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		label, setup, replace = binding(cmd.X)
		if setup && cmd.Op == syntax.AndStmt {
			return binding(cmd.Y)
		}
		return label, false, replace
	case *syntax.DeclClause:
		return "", cmd.Variant.Value == "export", false
	case *syntax.CallExpr:
		args := cmd.Args
		if len(args) == 0 {
			return "", true, false // assignments
		}
		switch path.Base(literal(args[0])) {
		case "set", "cd", "cat", "pwd":
			return "", true, false
		case "atc":
			words := make([]string, len(args)-1)
			for i, w := range args[1:] {
				words[i] = literal(w)
			}
			if name, fresh := startBinding(words); name != "" {
				return name, false, fresh
			}
			// Other commands only bind via the global prefix. A message or
			// filename containing "--as" must never establish an identity.
			for i := 1; i < len(args)-1; i++ {
				arg := literal(args[i])
				switch {
				case arg == "--json", strings.HasPrefix(arg, "--session="):
					continue
				case arg == "--session":
					i++
					continue
				case arg == "--as" && i+2 < len(args):
					i++
					label = literal(args[i])
				case strings.HasPrefix(arg, "--as="):
					label = strings.TrimPrefix(arg, "--as=")
				default:
					return "", false, false
				}
				if labelRE.MatchString(label) {
					return label, false, false
				}
				return "", false, false
			}
		}
	}
	return "", false, false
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
