package runner

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"
)

// Build a fresh environment instead of trying to enumerate all Git,
// language server, credential, and package override variables to remove.
func defaultEnvironment(root, home string) map[string]string {
	paths := []string{}
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		abs, err := filepath.EvalSymlinks(dir)
		// Resolving a symlink can introduce a PATH separator, turning
		// one safe directory into multiple unchecked search locations.
		if err != nil || strings.ContainsRune(abs, filepath.ListSeparator) || within(abs, root) || seen[abs] {
			continue
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			continue
		}
		seen[abs] = true
		paths = append(paths, abs)
	}
	env := map[string]string{
		"PATH": strings.Join(paths, ":"),
		"LANG": "C.UTF-8", "LC_ALL": "C.UTF-8", "TZ": "UTC",
		"HOME": home, "TMPDIR": filepath.Join(home, "tmp"),
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_TERMINAL_PROMPT": "0", "GIT_OPTIONAL_LOCKS": "0", "GIT_NO_REPLACE_OBJECTS": "1",
		"GIT_NO_LAZY_FETCH": "1", "GIT_ATTR_NOSYSTEM": "1", "GIT_ALLOW_PROTOCOL": "file",
		"MISE_AUTO_INSTALL": "false", "MISE_OFFLINE": "true",
	}
	// A rustup or mise shim needs its installed toolchains even with a
	// private HOME. Never point an installer at the live project's cache.
	if host, err := os.UserHomeDir(); err == nil {
		for k, rel := range map[string]string{"RUSTUP_HOME": ".rustup", "MISE_CONFIG_DIR": ".config/mise", "MISE_DATA_DIR": ".local/share/mise"} {
			dir := os.Getenv(k)
			if dir == "" {
				dir = filepath.Join(host, rel)
			}
			if !filepath.IsAbs(dir) {
				continue
			}
			if resolved, err := filepath.EvalSymlinks(dir); err == nil && !within(resolved, root) {
				env[k] = resolved
			}
		}
	}
	return env
}

func environment(root, home string, names []string) (map[string]string, error) {
	return forwardSettings(root, defaultEnvironment(root, home), names)
}

func forwardSettings(root string, env map[string]string, names []string) (map[string]string, error) {
	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok {
			if refersToLive(value, root) {
				return nil, fmt.Errorf("variable %s refers to live checkout", name)
			}
			env[name] = value
		} else {
			delete(env, name)
		}
	}
	return env, nil
}

// Handle path lists and aliases into existing directories, including a
// cache path whose last component will only be created by a command.
func refersToLive(value, root string) bool {
	// The managed tree may have siblings such as project-cache. Check
	// the end of the actual path component, including in option lists,
	// before resolving aliases and as-yet nonexistent outputs below.
	if root == "" {
		return true
	}
	for tail := value; ; {
		_, rest, ok := strings.Cut(tail, root)
		if !ok {
			break
		}
		if rest == "" || strings.IndexByte("/:\t\n\r \"';,)", rest[0]) >= 0 {
			return true
		}
		tail = rest
	}
	for _, path := range filepath.SplitList(value) {
		for filepath.IsAbs(path) {
			resolved, err := filepath.EvalSymlinks(path)
			if err == nil {
				if within(resolved, root) {
					return true
				}
				break
			}
			parent := filepath.Dir(path)
			if parent == path {
				break
			}
			path = parent
		}
	}
	return false
}

func envStrings(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// Linux environment values are byte sequences. Encoding them as JSON
// text replaces non-UTF-8 bytes. Use byte slices for the private pipe,
// preserving the prior recipe format for ordinary text environments.
func envBytes(env []string) [][]byte {
	raw := make([][]byte, len(env))
	for i, pair := range env {
		raw[i] = []byte(pair)
	}
	return raw
}
func environmentID(env map[string]string) string {
	for _, v := range env {
		if !utf8.ValidString(v) {
			return digest(envBytes(envStrings(env)))
		}
	}
	return digest(env)
}

// A filename may contain spaces. Suggest splitting a command line only
// after lookup of the exact program name has failed.
func commandLookupError(program string, err error) error {
	if strings.ContainsAny(program, " \t\n") {
		return fmt.Errorf("%w. For a command with arguments, put each in a separate array element in atc.toml", err)
	}
	return err
}

func executable(name, path, root string) (string, error) {
	candidates := []string{name}
	if !filepath.IsAbs(name) {
		candidates = nil
		for _, dir := range filepath.SplitList(path) {
			candidates = append(candidates, filepath.Join(dir, name))
		}
	}
	for _, candidate := range candidates {
		fi, err := os.Stat(candidate)
		if err != nil || !fi.Mode().IsRegular() || !filepath.IsAbs(candidate) {
			continue
		}
		// Check the effective user's execute permission on this exact
		// path. A mode bit for another user does not make it runnable.
		// An absolute argument prevents searching the live PATH again.
		if _, err = exec.LookPath(candidate); err != nil {
			continue
		}
		dest, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return "", err
		}
		if within(dest, root) {
			return "", fmt.Errorf("executable %q resolves into live checkout", name)
		}
		return candidate, nil
	}
	if filepath.IsAbs(name) {
		return "", commandLookupError(name, fmt.Errorf("executable %q unavailable for verification. Check the path and execute permissions", name))
	}
	return "", commandLookupError(name, fmt.Errorf("executable %q unavailable in verification PATH. Check execute permissions and use an absolute PATH directory outside the live checkout", name))
}

func version(fi os.FileInfo) string {
	stat := fi.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d:%o:%d:%d:%d", stat.Dev, stat.Ino, fi.Mode(), fi.Size(), fi.ModTime().UnixNano(), stat.Ctim.Nano())
}

// Hard-linking a tool into an image (e.g. Jato) updates ctime without
// changing the executable. Use stat identity only as a process-local memo
// key. The durable identity describes actual bytes and executable mode.
var toolDigests sync.Map

type toolDigest struct{ stamp, identity string }

func toolIdentity(name string) (string, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !before.Mode().IsRegular() {
		return "", fmt.Errorf("tool %q is not a regular file", name)
	}
	stamp := version(before)
	if cached, ok := toolDigests.Load(name); ok && cached.(toolDigest).stamp == stamp {
		return cached.(toolDigest).identity, nil
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, before.Size()+1))
	if err != nil {
		return "", err
	}
	after, err := f.Stat()
	if err != nil {
		return "", err
	}
	if n != before.Size() || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return "", fmt.Errorf("tool %q changed during identification", name)
	}
	identity := fmt.Sprintf("%o:%x", before.Mode(), h.Sum(nil))
	if stamp == version(after) {
		toolDigests.Store(name, toolDigest{stamp, identity})
	}
	return identity, nil
}

// Fingerprint the actual validated executables and declared settings.
// Do not execute even a --version probe during status or recipe admission.
func (r Recipe) runtimeID() (string, error) {
	if len(r.Command) == 0 || !filepath.IsAbs(r.Root) {
		return "", errors.New("incomplete recipe")
	}
	names := append([]string{}, r.Env...)
	tools := append([]string{"git", r.Command[0]}, r.Limits.Tools...)
	for _, s := range r.Prepare {
		if len(s.Command) == 0 {
			return "", errors.New("incomplete prepare command")
		}
		tools = append(tools, s.Command[0])
		names = append(names, s.Env...)
	}
	defaults := defaultEnvironment(r.Root, "<private>")
	env, err := forwardSettings(r.Root, maps.Clone(defaults), names)
	if err != nil {
		return "", err
	}
	// Git can invoke this helper even when the recipe only calls git
	// diff. Account for installation, removal and upgrades on an otherwise
	// identical PATH. Keep the previous identity when it is unavailable.
	if !slices.Contains(tools, "git-lfs") {
		if helper, err := executable("git-lfs", env["PATH"], r.Root); err == nil && !slices.Contains(tools, helper) {
			tools = append(tools, helper)
		}
	}
	parts := []string{"atc-runner-v1", runtime.GOOS, runtime.GOARCH, environmentID(env)}
	for _, tool := range tools {
		if strings.Contains(tool, "/") && !filepath.IsAbs(tool) {
			continue
		} // tracked script
		name, err := executable(tool, env["PATH"], r.Root)
		if err != nil {
			return "", err
		}
		identity, err := toolIdentity(name)
		if err != nil {
			return "", err
		}
		parts = append(parts, name, identity)
	}
	// A setting can override a default in just one command. For example,
	// explicitly forwarding an unset RUSTUP_HOME removes it for the check
	// while the installer still consumes the implicit toolchain directory.
	inherited := map[string]string{}
	recordDefaults := func(forwarded []string) {
		for k, v := range defaults {
			if x, ok := env[k]; (!ok || x != v) && !slices.Contains(forwarded, k) {
				inherited[k] = v
			}
		}
	}
	recordDefaults(r.Env)
	for _, step := range r.Prepare {
		recordDefaults(step.Env)
	}
	if len(inherited) != 0 {
		parts = append(parts, "inherited", environmentID(inherited))
	}
	for _, settings := range []map[string]string{env, inherited} {
		for _, pair := range [][2]string{{"MISE_CONFIG_DIR", "config.toml"}, {"RUSTUP_HOME", "settings.toml"}} {
			if base := settings[pair[0]]; base != "" {
				fi, err := os.Stat(filepath.Join(base, pair[1]))
				if err == nil {
					parts = append(parts, pair[0], version(fi))
				}
			}
		}
	}
	return digest(parts), nil
}
