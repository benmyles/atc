// Package delivery turns approved private snapshots into ordinary commits.
// The caller journals each intent before applying it and supplies only export
// receipts read from durable state. This package never retries a Git write.
package delivery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/gitstore"
)

// Delivery is the one boundary where ordinary repository hooks, configuration
// and signing *must* run. Private object reads go through gitstore instead.
// Suppress Git diagnostics here. A hook can print anything, including source,
// authentication URLs and credential helper output.
type git string

type output struct {
	data     bytes.Buffer
	overflow bool
}

func (o *output) Write(p []byte) (int, error) {
	if o.overflow || len(p) > (8<<20)-o.data.Len() {
		o.overflow = true
		return len(p), nil
	}
	return o.data.Write(p)
}

func (g git) run(input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	flags := []string{"-c", "core.fsmonitor=false", "-c", "gc.auto=0",
		"-c", "maintenance.auto=false", "-c", "core.fsync=all", "-c", "submodule.recurse=false"}
	if args[0] == "lfs" || args[0] == "push" {
		// A local preference to skip missing media cannot weaken a
		// reviewed publication or its pre-push hook.
		flags = append(flags, "-c", "lfs.allowincompletepush=false")
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = string(g)
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(variable, "GIT_") && !strings.HasPrefix(variable, "ATC_") &&
			!strings.HasPrefix(variable, "PWD=") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C", "PWD="+string(g), "GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1",
		"GIT_LITERAL_PATHSPECS=1")
	if args[0] == "read-tree" {
		// A cache check cannot prevent a concurrent prune. Keep local
		// exports offline and expand the retained payloads ourselves.
		cmd.Env = append(cmd.Env, "GIT_LFS_SKIP_SMUDGE=1")
	}
	var out output
	cmd.Stdin = strings.NewReader(input)
	cmd.Stdout = &out
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	if out.overflow {
		return "", fmt.Errorf("git %s exceeded output limit", args[0])
	}
	return strings.TrimSuffix(out.data.String(), "\n"), nil
}

func (g git) read(args ...string) (string, error) {
	return g.run("", args...)
}

// Ordinary checkout filters and uploads see global and system configuration.
// Resolve their cache from that same configuration without invoking git-lfs.
func deliveryStorage(r *gitstore.Repo) (string, error) {
	name, err := git(r.Root).read("config", "--default=", "--get", "lfs.storage")
	if err != nil {
		return "", err
	}
	return r.ResolveLFSStorage(name)
}

// Even an empty tracked file can run a filter although it has no LFS object.
func checkLFSPolicy(cfg string) error {
	// Later single-valued settings supersede earlier ones, including
	// system or global filters replaced by git lfs install --local.
	filters := make(map[string]string)
	for record := range strings.SplitSeq(cfg, "\x00") {
		key, value, _ := strings.Cut(record, "\n")
		switch key {
		case "filter.lfs.clean", "filter.lfs.process", "filter.lfs.smudge":
			filters[key] = value
		default:
			if strings.HasPrefix(key, "lfs.extension.") &&
				(strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".smudge")) {
				return errors.New("unsupported Git LFS extension transform. Review the lfs.extension settings with the operator before delivery")
			}
		}
	}
	for key, command := range filters {
		if !gitstore.StandardLFSDriver(key, command) {
			return errors.New("only standard Git LFS filter commands are supported for delivery")
		}
	}
	return nil
}

func (g git) branch(name string) error {
	if name == "" || strings.HasPrefix(name, "refs/") || !utf8.ValidString(name) {
		return errors.New("supply a short branch name")
	}
	checked, err := g.read("check-ref-format", "--branch", name)
	if err != nil || checked != name {
		return errors.New("invalid or ambiguous branch name")
	}
	return nil
}

func (g git) head() (string, error) {
	return g.read("rev-parse", "--symbolic-full-name", "HEAD")
}

// Plans use only JSON-serializable value types populated by this package.
func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Policy identifies the Git configuration, commit identities and hooks seen at
// review time. Do not expose raw configuration, which can contain credentials.
type Policy struct {
	Digest         string   `json:"digest"`
	IdentityDigest string   `json:"identity_digest"`
	Signing        bool     `json:"signing"`
	Hooks          []string `json:"hooks"`
}

var hookNames = []string{"pre-commit", "prepare-commit-msg", "commit-msg",
	"post-commit", "post-checkout", "post-index-change", "reference-transaction", "pre-push"}

func (g git) policy() (Policy, error) {
	p := Policy{Hooks: []string{}}
	cfg, err := g.read("config", "--null", "--list", "--includes")
	if err != nil {
		return p, err
	}
	if err := checkLFSPolicy(cfg); err != nil {
		return p, err
	}
	signing, err := g.read("config", "--bool", "--default=false", "--get", "commit.gpgSign")
	if err != nil {
		return p, err
	}
	p.Signing = signing == "true"
	material := []string{cfg}
	for _, key := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		ident, err := g.read("var", key)
		if err != nil {
			return p, errors.New("configure the Git author and committer identity before delivery")
		}
		// Strip Git's timestamp and time zone, which change on each invocation.
		end := strings.LastIndex(ident, "> ")
		if end < 0 {
			return p, errors.New("invalid Git identity")
		}
		material = append(material, ident[:end+1])
	}
	p.IdentityDigest = fingerprint(strings.Join(material[1:], "\x00"))
	dir, err := g.read("rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil {
		return p, err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	if err == nil && dir != os.DevNull {
		if !filepath.IsAbs(dir) || real != dir {
			return p, errors.New("the Git hooks path must resolve without symlink aliases")
		}
		hooks := gitstore.Repo{Root: dir, Format: "sha256"}
		for _, name := range hookNames {
			c, err := hooks.Capture(name)
			if err != nil {
				return p, fmt.Errorf("inspect %s hook: %w", name, err)
			}
			if c.OID != "" {
				material = append(material, name, c.Mode, c.OID)
				if c.Mode == "100755" {
					p.Hooks = append(p.Hooks, name)
				}
			}
		}
	}
	// Hash raw bytes directly so invalid UTF-8 in unrelated config values
	// cannot collapse distinct configurations into the same JSON string.
	h := sha256.New()
	for _, item := range material {
		fmt.Fprintf(h, "%d:", len(item))
		h.Write([]byte(item))
	}
	p.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return p, nil
}

// A relative hooks path is evaluated inside the new checkout. Verify that Git
// will see exactly the reviewed hooks there before checkout can execute a
// post-checkout hook. In particular, never treat a missing local installation
// as permission to bypass the project's hooks.
func (g git) relativeHooks(r *gitstore.Repo, base string, steps []Step) error {
	dir, err := g.read("config", "--path", "--default=", "--get", "core.hooksPath")
	if err != nil || dir == "" || filepath.IsAbs(dir) {
		return err
	}
	if !filepath.IsLocal(dir) {
		return errors.New("relative hooks directory must stay inside the worktree")
	}
	paths := make([]string, 0, len(hookNames))
	reviewed := make(map[string]gitstore.Entry)
	for _, name := range hookNames {
		path := filepath.Join(dir, name)
		c, err := r.CaptureAs(path, false)
		if err != nil {
			return err
		}
		paths = append(paths, path)
		reviewed[path] = c.Entry
	}
	revisions := []string{base}
	for _, step := range steps {
		revisions = append(revisions, step.Tip)
	}
	for _, revision := range revisions {
		entries, err := r.Entries(revision, paths)
		if err != nil {
			return err
		}
		for path, expected := range reviewed {
			if entries[path] != expected {
				return fmt.Errorf("hook %q differs between the live checkout and the proposed export", path)
			}
		}
		if len(entries) != 0 {
			// Even when the live hook is itself a pointer, checkout can
			// expand it and run different bytes before ATC regains control.
			media, err := r.LFSObjects(revision)
			if err != nil {
				return err
			}
			for path := range entries {
				if _, ok := media[path]; ok {
					return fmt.Errorf("hook %q cannot use Git LFS in a review checkout", path)
				}
			}
		}
	}
	return nil
}

func (g git) unchanged(policy Policy) error {
	current, err := g.policy()
	if err != nil {
		return err
	}
	if current.Digest != policy.Digest {
		return errors.New("the Git configuration, identity or hooks differ from the reviewed policy")
	}
	return nil
}
