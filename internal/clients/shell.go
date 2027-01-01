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
	psGit     = regexp.MustCompile(`(?i)^[ \t]*(?:&[ \t]+)?(?:[^ \t"'\n]*[/\\])?(git(?:-lfs)?)(?:\.exe)?(?:\s|$)`)
)

// A cooperative check for recognizable direct Git commands, not a shell
// sandbox. Never expand variables, evaluate scripts or log the original text.
func inspectShell(command string, powerShell bool) (label string, git, replace bool) {
	if powerShell {
		for _, part := range strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(";|&\n", r) }) {
			if match := psGit.FindStringSubmatch(part); match != nil {
				args := strings.Fields(part[len(match[0]):])
				if !readOnly(strings.ToLower(match[1]), args) {
					return "", true, false
				}
			}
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
				words[i] = literal(w)
			}
			return !readOnly(strings.TrimSuffix(name, ".exe"), words)
		case "command", "env", "exec", "sudo":
			for len(args) > 0 {
				s := literal(args[0])
				if name == "command" && (s == "-v" || s == "-V") {
					return false // executable lookup
				}
				if !strings.HasPrefix(s, "-") && !(name == "env" && strings.Contains(s, "=")) {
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
	if len(w.Parts) == 1 {
		switch p := w.Parts[0].(type) {
		case *syntax.SglQuoted:
			if !p.Dollar {
				return p.Value
			}
		case *syntax.DblQuoted:
			if !p.Dollar {
				return (&syntax.Word{Parts: p.Parts}).Lit()
			}
		}
	}
	return w.Lit()
}
