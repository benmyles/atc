package clients

import (
	"slices"
	"strings"
)

func readOnly(name string, args []string) bool {
	if name == "git-lfs" {
		return lfsRead(args)
	}
	return gitRead(args)
}

// Only recognize built-in inspection forms. Unknown commands may be
// aliases, external helpers or future writes. No Git process runs here.
func gitRead(args []string) bool {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch arg {
		case "--version", "-v", "--help", "-h", "--exec-path", "--html-path", "--man-path", "--info-path":
			return true
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--attr-source":
			if len(args) == 0 {
				return false
			}
			args = args[1:]
			continue
		case "-p", "--paginate", "-P", "--no-pager", "--no-optional-locks", "--no-replace-objects", "--no-lazy-fetch", "--bare", "--literal-pathspecs", "--no-literal-pathspecs", "--glob-pathspecs", "--noglob-pathspecs", "--icase-pathspecs":
			continue
		}
		key, _, hasValue := strings.Cut(arg, "=")
		if key == "--list-cmds" && hasValue {
			return len(args) == 0
		}
		if hasValue && slices.Contains([]string{"--git-dir", "--work-tree", "--namespace", "--config-env", "--attr-source", "--exec-path"}, key) || len(arg) > 2 && (strings.HasPrefix(arg, "-C") || strings.HasPrefix(arg, "-c")) {
			continue
		}
		if writesOutput(args) {
			return false
		}
		// Recognize a help request only in place of the entire argument
		// list. Unknown aliases and external commands retain their policy.
		if helpOnly(args) {
			switch arg {
			case "add", "am", "apply", "archive", "bisect", "branch", "bundle", "checkout", "cherry-pick",
				"clean", "clone", "commit", "config", "fetch", "format-patch", "gc", "hook", "init", "maintenance", "merge", "merge-file", "mv", "notes",
				"pack-refs", "pull", "push", "rebase", "remote", "request-pull", "reset", "restore", "revert", "rm",
				"sparse-checkout", "stash", "submodule", "switch", "tag", "update-ref", "worktree":
				return true
			}
		}
		switch arg {
		case "status", "diff", "diff-files", "diff-index", "diff-tree", "range-diff", "log", "shortlog", "show", "show-branch", "show-ref",
			"rev-parse", "rev-list", "describe", "name-rev", "merge-base", "for-each-ref",
			"ls-files", "ls-tree", "ls-remote", "cat-file", "grep", "blame", "annotate", "whatchanged", "cherry", "count-objects", "verify-commit", "verify-tag", "verify-pack",
			"check-attr", "check-ignore", "check-mailmap", "check-ref-format", "get-tar-commit-id", "patch-id", "show-index", "stripspace", "var", "version", "help":
			return true
		case "hash-object":
			for i := 0; i < len(args); i++ {
				flag := args[i]
				if flag == "--" {
					break
				}
				// A path value can itself be "--". Git also accepts
				// unambiguous abbreviations of its long options.
				if len(flag) > 2 && strings.HasPrefix("--path", flag) {
					i++
					continue
				}
				if strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.Contains(flag, "w") {
					return false
				}
			}
			return true
		case "fsck", "fsck-objects":
			return !slices.ContainsFunc(args, func(flag string) bool {
				return len(flag) > 2 && strings.HasPrefix("--lost-found", flag)
			})
		case "branch", "tag":
			return listRefs(args, arg == "tag")
		case "config":
			return configRead(args)
		case "remote":
			for len(args) > 0 && (args[0] == "-v" || args[0] == "--verbose") {
				args = args[1:]
			}
			return len(args) == 0 || args[0] == "get-url" || args[0] == "show"
		case "archive":
			return len(args) == 1 && (args[0] == "--list" || args[0] == "-l")
		case "bundle":
			return len(args) > 0 && (args[0] == "list-heads" || args[0] == "verify")
		case "worktree", "sparse-checkout":
			return len(args) > 0 && args[0] == "list"
		case "stash":
			return len(args) > 0 && (args[0] == "list" || args[0] == "show")
		case "reflog":
			return len(args) == 0 || !slices.Contains([]string{"delete", "drop", "expire", "write"}, args[0]) && args[0] != ""
		case "symbolic-ref":
			for len(args) > 0 && slices.Contains([]string{"-q", "--quiet", "--short", "--no-recurse", "--recurse"}, args[0]) {
				args = args[1:]
			}
			if len(args) > 0 && args[0] == "--" {
				args = args[1:]
			}
			return len(args) == 1 && args[0] != "" && !strings.HasPrefix(args[0], "-")
		case "submodule":
			for len(args) > 0 && (args[0] == "-q" || args[0] == "--quiet" || args[0] == "--cached") {
				args = args[1:]
			}
			return len(args) == 0 || args[0] == "status" || args[0] == "summary"
		case "notes":
			return len(args) == 0 || args[0] == "list" || args[0] == "show"
		case "lfs":
			return lfsRead(args)
		}
		return false
	}
	return false
}

func writesOutput(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--output" || strings.HasPrefix(a, "--output=") {
			return true
		}
	}
	return false
}

func helpOnly(args []string) bool {
	return len(args) == 1 && (args[0] == "-h" || args[0] == "--help")
}

func lfsRead(args []string) bool {
	if len(args) == 0 {
		return true
	}
	help := helpOnly(args[1:])
	switch args[0] {
	case "-v", "-h":
		return len(args) == 1
	case "version", "env", "help", "--version", "--help", "ls-files", "status", "locks", "pointer":
		return true
	case "track", "untrack", "checkout", "fetch", "fsck", "install", "lock", "unlock",
		"migrate", "prune", "pull", "push", "uninstall", "update",
		"clean", "smudge", "filter-process", "standalone-file", "dedup", "ext",
		"post-checkout", "post-commit", "post-merge", "pre-push":
		// Even listing patterns and --dry-run can install Git hooks.
		return help
	case "logs":
		return help || len(args) == 1 || args[1] == "last" || args[1] == "show"
	}
	return false
}

// A bare branch/tag name creates a ref. Explicit list mode accepts patterns,
// and short options can be combined (e.g. branch -avv).
func listRefs(args []string, tag bool) bool {
	acceptNames := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		key, _, value := strings.Cut(a, "=")
		switch key {
		case "--list", "--show-current":
			acceptNames = true
		case "--verify":
			if !tag || value {
				return false
			}
			acceptNames = true
		case "--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--sort", "--format":
			if !value && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
			}
		case "--column", "--color", "--abbrev", "--all", "--remotes", "--verbose", "--no-color", "--no-column", "--no-abbrev", "--ignore-case", "--omit-empty":
		case "--":
			return acceptNames || i == len(args)-1
		default:
			if strings.HasPrefix(a, "-") {
				flags, allowed := a[1:], "arvliq"
				if tag {
					// In -lnNUM the optional line count consumes the
					// rest of the word. -v verifies existing tag names.
					allowed = "liv"
					var lines string
					flags, lines, _ = strings.Cut(flags, "n")
					if strings.Trim(lines, "0123456789") != "" {
						return false
					}
				}
				if len(a) < 2 || strings.Trim(flags, allowed) != "" {
					return false
				}
				acceptNames = acceptNames || strings.Contains(flags, "l") || tag && strings.Contains(flags, "v")
			} else if !acceptNames {
				return false
			}
		}
	}
	return true
}

func configRead(args []string) bool {
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch a {
		case "--list", "-l", "-lz", "-zl", "--get", "--get-all", "--get-regexp", "--get-urlmatch", "--get-color", "--get-colorbool", "list", "get":
			return true
		case "--local", "--global", "--system", "--worktree", "--includes", "--no-includes", "--show-origin", "--show-scope", "--name-only", "--show-names", "--null", "-z", "--bool", "--int", "--bool-or-int", "--path", "--fixed-value":
			continue
		case "--file", "-f", "--blob", "--type", "--default":
			if len(args) == 0 {
				return false
			}
			args = args[1:]
			continue
		}
		if strings.HasPrefix(a, "-f") { // Attached filename, e.g. -f.git/config.
			continue
		}
		if key, _, has := strings.Cut(a, "="); has && slices.Contains([]string{"--file", "--blob", "--type", "--default"}, key) {
			continue
		}
		return len(args) == 0 && !strings.HasPrefix(a, "-") && strings.Contains(a, ".")
	}
	return false
}
