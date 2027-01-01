// Package gitstore provides ATC's Git and filesystem boundary. It does not
// choose task ownership or publish generations. All history writes go to an
// independent, private Git repository.
package gitstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	// Bound a single Git response. A failure must not return a partial tree,
	// file or patch as though it were complete.
	maxResponse = 128 << 20
	maxFile     = 64 << 20
)

type boundedBuffer struct {
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.overflow || len(p) > b.limit-b.data.Len() {
		b.overflow = true
		return len(p), nil
	}
	return b.data.Write(p)
}

// Git can echo file bodies, local URLs and configuration in diagnostics. Only
// return the subcommand and exit status. Callers add operation-specific context.
type gitError struct {
	action string
	code   int
}

func (e *gitError) Error() string { return fmt.Sprintf("git %s exited %d", e.action, e.code) }

func exited(err error, code int) bool {
	var e *gitError
	return errors.As(err, &e) && e.code == code
}

type command struct {
	dir, index, date string
	attrSource       string
	input            []byte
	probe            bool
}

// Build the environment from scratch. In particular, do not inherit another
// worktree, index, replace namespace, alternates, pager, trace file, hooks or
// credential helpers. Do not let a partial clone turn inspection into network IO.
func (c command) run(args ...string) ([]byte, error) {
	if !filepath.IsAbs(c.dir) || len(args) == 0 {
		return nil, errors.New("git requires an explicit absolute directory and command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	flags := []string{
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
		"-c", "core.attributesFile=/dev/null",
		"-c", "gc.auto=0", "-c", "maintenance.auto=false",
		"-c", "fetch.fsckObjects=true", "-c", "submodule.recurse=false",
	}
	// read-tree only seeds a disposable index here. Keep durability
	// barriers on all commands that can write retained objects or refs.
	if c.index == "" || args[0] != "read-tree" {
		flags = append(flags, "-c", "core.fsync=all")
	}
	if args[0] != "config" {
		// Do not shadow the checkout's actual setting when diagnosing it.
		flags = append(flags, "-c", "core.autocrlf=false")
	}
	if args[0] == "status" {
		// Never execute an LFS process or populate the live media cache.
		flags = append(flags, "-c", "filter.lfs.clean=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false")
		// ATC compares file type as well as executable bits and versions.
		// core.symlinks=false would hide a tracked link replaced by a
		// regular file containing its target text.
		flags = append(flags, "-c", "core.symlinks=true", "-c", "core.fileMode=true",
			"-c", "core.trustctime=true", "-c", "core.checkStat=default")
	}
	if c.index != "" {
		// A temporary index must never create sharedindex.* in the live
		// Git directory, even in a checkout using split indexes.
		flags = append(flags, "-c", "core.splitIndex=false", "-c", "core.untrackedCache=false")
	}
	if c.attrSource != "" {
		flags = append(flags, "--attr-source="+c.attrSource)
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = c.dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "TZ=UTC",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=file", "GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1",
		"GIT_AUTHOR_NAME=ATC", "GIT_AUTHOR_EMAIL=atc@localhost",
		"GIT_COMMITTER_NAME=ATC", "GIT_COMMITTER_EMAIL=atc@localhost",
	}
	// check-ignore rejects pathspec magic, even "literal". It instead takes
	// NUL-delimited names prefixed with ./ to prevent leading-colon magic.
	if args[0] != "check-ignore" {
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	}
	if c.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+c.index)
	}
	if c.date != "" {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+c.date, "GIT_COMMITTER_DATE="+c.date)
	}
	out := boundedBuffer{limit: maxResponse}
	cmd.Stdin = bytes.NewReader(c.input)
	cmd.Stdout = &out
	if c.probe {
		cmd.Stderr = &out
	}
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("git %s: %w", args[0], ctx.Err())
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if c.probe && exit.ExitCode() == 129 && !out.overflow {
				return out.data.Bytes(), nil
			}
			// merge-tree reports conflict paths on stdout alongside a tree
			// that must never be credited as a successful integration.
			if args[0] == "merge-tree" && exit.ExitCode() == 1 && !out.overflow {
				return out.data.Bytes(), &gitError{args[0], 1}
			}
			return nil, &gitError{args[0], exit.ExitCode()}
		}
		return nil, fmt.Errorf("run git %s: %w", args[0], err)
	}
	if out.overflow {
		return nil, fmt.Errorf("git %s exceeded %d bytes", args[0], maxResponse)
	}
	return out.data.Bytes(), nil
}

func (c command) line(args ...string) (string, error) {
	data, err := c.run(args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}

func validOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, ch := range s {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func (c command) oid(args ...string) (string, error) {
	s, err := c.line(args...)
	if err != nil {
		return "", err
	}
	if !validOID(s) {
		return "", fmt.Errorf("invalid object ID from git %s", args[0])
	}
	return s, nil
}
