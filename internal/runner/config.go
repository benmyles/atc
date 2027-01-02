// Package runner executes trusted project commands. The coordinator pins
// the recipe and commit before submission and decides whether a receipt is
// still current. A runner never resolves a moving target or invokes a shell
// implicitly.
package runner

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"github.com/benmyles/atc/internal/gitstore"
)

const (
	defaultTimeout = 600
	maxConfig      = 1 << 20
	defaultLog     = 8 << 20
	// MaxLogBytes is the largest retained log allowed by a runner policy.
	MaxLogBytes = 1 << 30
)

type Config struct {
	sourceVersion string
	Root          string             `toml:"-" json:"-"`
	Digest        string             `toml:"-" json:"digest"`
	Lease         int                `toml:"lease_seconds" json:"lease_seconds"`
	Runner        Limits             `toml:"runner" json:"runner"`
	Quick         Profile            `toml:"quick" json:"quick"`
	Checks        map[string]Profile `toml:"checks" json:"checks"`
	Prepare       map[string]Profile `toml:"prepare" json:"prepare"`
}

type Limits struct {
	CPU      int      `toml:"cpu" json:"cpu"`
	MemoryMB int      `toml:"memory_mb" json:"memory_mb"`
	LogBytes int64    `toml:"log_bytes" json:"log_bytes"`
	Tools    []string `toml:"tools" json:"tools,omitempty"`
}

type Profile struct {
	Command []string `toml:"command" json:"command"`
	Timeout int      `toml:"timeout_seconds" json:"timeout_seconds"`
	Cwd     string   `toml:"cwd" json:"cwd,omitempty"`
	Env     []string `toml:"env" json:"env,omitempty"`
	Inputs  []string `toml:"inputs" json:"inputs,omitempty"`
	Outputs []string `toml:"outputs" json:"outputs,omitempty"`
	Prepare []string `toml:"prepare" json:"prepare,omitempty"`
	Caches  []string `toml:"caches" json:"caches,omitempty"`
}

type Step struct {
	Name string `json:"name"`
	Profile
}

// Recipe is self-contained except for environment variable values. Only
// their digests are recorded. Never save credentials in project commands.
type Recipe struct {
	Root         string   `json:"root"`
	Profile      string   `json:"profile"`
	ConfigDigest string   `json:"config_digest"`
	Command      []string `json:"command"`
	Timeout      int      `json:"timeout_seconds"`
	Cwd          string   `json:"cwd,omitempty"`
	Env          []string `json:"env,omitempty"`
	Inputs       []string `json:"inputs,omitempty"`
	Caches       []string `json:"caches,omitempty"`
	Prepare      []Step   `json:"prepare,omitempty"`
	Limits       Limits   `json:"limits"`
	Environment  string   `json:"environment"`
	Digest       string   `json:"digest"`
}

func digest(v any) string {
	// Internal callers pass only strings, slices, and JSON-safe records.
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func readSmall(path string, limit int64) ([]byte, error) {
	data, _, err := readSmallVersion(path, limit)
	return data, err
}

func readSmallVersion(path string, limit int64) ([]byte, string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	if !fi.Mode().IsRegular() {
		return nil, "", fmt.Errorf("expected regular file %q", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, "", fmt.Errorf("file %q exceeds %d bytes", path, limit)
	}
	return data, version(fi), err
}

// SourceCurrent is a metadata-only guard for a short approval transaction.
// Keep the file identity local to this read. A future use of an identical
// policy still depends on the content digest, independent of timestamps.
func (c Config) SourceCurrent() bool {
	fi, err := os.Lstat(filepath.Join(c.Root, "atc.toml"))
	if c.sourceVersion == "" {
		return errors.Is(err, os.ErrNotExist)
	}
	return err == nil && fi.Mode().IsRegular() && version(fi) == c.sourceVersion
}

// ErrPolicyPointer keeps project commands disabled until the actual
// policy is available to inspect and approve.
var ErrPolicyPointer = errors.New("atc.toml is a Git LFS pointer. Have the operator hydrate and review the policy before granting trust")

func Load(root string) (Config, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return Config{}, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{Root: abs, Lease: 300}
	data, stamp, err := readSmallVersion(filepath.Join(abs, "atc.toml"), maxConfig)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg.sourceVersion = stamp
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		if gitstore.IsLiveLFSPointer(abs, "atc.toml", data) {
			return Config{}, ErrPolicyPointer
		}
		for _, key := range md.Keys() {
			profile := len(key) == 2 && key[0] == "quick" || len(key) == 3 && (key[0] == "checks" || key[0] == "prepare")
			if profile && key[len(key)-1] == "command" && md.Type(key...) == "String" {
				return Config{}, fmt.Errorf("invalid atc.toml: %s must be an argument array like [\"program\", \"arg\"]", key)
			}
		}
		return Config{}, fmt.Errorf("invalid atc.toml: %w", err)
	}
	if keys := md.Undecoded(); len(keys) != 0 {
		return Config{}, fmt.Errorf("unknown atc.toml settings: %v", keys)
	}
	// TOML keys are case-sensitive, but the decoder matches struct fields
	// with EqualFold. Two spellings of command can otherwise compete in
	// map iteration order under the same approved digest. Profile names
	// are map keys and retain their exact case.
	for _, key := range md.Keys() {
		for i, part := range key {
			if i == 1 && (key[0] == "checks" || key[0] == "prepare") {
				continue
			}
			if !settingName.MatchString(part) {
				return Config{}, fmt.Errorf("invalid atc.toml key %s. Use lowercase setting names such as %q", key, strings.ToLower(part))
			}
		}
	}
	cfg.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
	if cfg.Lease < 1 || cfg.Lease > 86400 {
		return Config{}, errors.New("lease_seconds must be 1..86400")
	}
	if err := cfg.Runner.validate(); err != nil {
		return Config{}, err
	}
	if md.IsDefined("quick") {
		if err := cfg.Quick.validate("quick"); err != nil {
			return Config{}, fmt.Errorf("quick: %w", err)
		}
	}
	for name, step := range cfg.Prepare {
		if !ValidProfileName(name) {
			return Config{}, fmt.Errorf("invalid prepare name %q", name)
		}
		if err := step.validate("prepare"); err != nil {
			return Config{}, fmt.Errorf("prepare.%s: %w", name, err)
		}
	}
	for name, p := range cfg.Checks {
		if !ValidProfileName(name) {
			return Config{}, fmt.Errorf("invalid check name %q", name)
		}
		if err := p.validate("check"); err != nil {
			return Config{}, fmt.Errorf("checks.%s: %w", name, err)
		}
		if _, err := cfg.steps(p); err != nil {
			return Config{}, fmt.Errorf("checks.%s: %w", name, err)
		}
	}
	return cfg, nil
}

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
var settingName = regexp.MustCompile(`^[a-z0-9_]+$`)

// ValidProfileName is shared by configuration and task requirements.
func ValidProfileName(name string) bool { return validName.MatchString(name) }

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (l Limits) validate() error {
	switch {
	case l.CPU < 0 || l.CPU > 1024:
		return errors.New("runner.cpu must be 0..1024")
	case l.MemoryMB < 0 || l.MemoryMB > 1<<30:
		return errors.New("runner.memory_mb must be 0..1073741824")
	case l.LogBytes < 0 || l.LogBytes > MaxLogBytes:
		return fmt.Errorf("runner.log_bytes must be 0..%d", MaxLogBytes)
	}
	for _, tool := range l.Tools {
		if tool == "" || strings.ContainsRune(tool, 0) || strings.Contains(tool, "/") && !filepath.IsAbs(tool) {
			return fmt.Errorf("expected executable name or absolute tool path, got %q", tool)
		}
	}
	return nil
}

func localPath(name string) bool {
	if name == "." || !utf8.ValidString(name) || !filepath.IsLocal(name) || filepath.Clean(name) != name || strings.ContainsRune(name, 0) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		part = strings.TrimRight(part, " .")
		if strings.EqualFold(part, ".git") || strings.HasPrefix(strings.ToLower(part), "git~") {
			return false
		}
	}
	return true
}

func (p Profile) validate(kind string) error {
	if len(p.Command) == 0 || p.Command[0] == "" {
		return errors.New("command must be a non-empty argument array")
	}
	for _, arg := range p.Command {
		if strings.ContainsRune(arg, 0) {
			return errors.New("NUL in command argument")
		}
	}
	if p.Timeout < 0 || p.Timeout > 86400 {
		return errors.New("timeout_seconds must be 0..86400")
	}
	if p.Cwd != "" && p.Cwd != "." && !localPath(p.Cwd) {
		return fmt.Errorf("unsafe cwd %q", p.Cwd)
	}
	for _, name := range p.Env {
		if !envName.MatchString(name) || strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "ATC_") || strings.HasPrefix(name, "LD_") ||
			name == "PATH" || name == "HOME" || name == "PWD" || name == "OLDPWD" || name == "TMPDIR" || name == "BASH_ENV" || name == "ENV" {
			return fmt.Errorf("invalid or reserved environment name %q", name)
		}
	}
	if kind == "prepare" && len(p.Outputs) == 0 {
		return errors.New("declare at least one owned output")
	}
	if kind != "prepare" && len(p.Outputs) > 0 {
		return errors.New("only prepare steps own outputs")
	}
	if kind != "check" && (len(p.Prepare) > 0 || len(p.Caches) > 0) {
		return errors.New("only checks use prepare and caches")
	}
	if kind == "quick" && len(p.Inputs) > 0 {
		return errors.New("quick checks cannot declare verification inputs")
	}
	for _, field := range []struct {
		key   string
		paths []string
	}{{"inputs", p.Inputs}, {"outputs", p.Outputs}, {"caches", p.Caches}} {
		for _, name := range field.paths {
			if !localPath(name) || strings.ContainsAny(name, "*?[") {
				return fmt.Errorf("invalid %s path %q. Use literal paths relative to the project root even when cwd is set. Omit ./, trailing slashes and globs", field.key, name)
			}
		}
	}
	return nil
}

func within(name, dir string) bool { return name == dir || strings.HasPrefix(name, dir+"/") }
func overlaps(a, b string) bool    { return within(a, b) || within(b, a) }

func (c Config) steps(p Profile) ([]Step, error) {
	var steps []Step
	outputs := append([]string{}, p.Caches...)
	inputs := append([]string{}, p.Inputs...)
	for _, name := range p.Prepare {
		step, ok := c.Prepare[name]
		if !ok {
			return nil, fmt.Errorf("unknown prepare step %q", name)
		}
		steps = append(steps, Step{Name: name, Profile: step})
		outputs = append(outputs, step.Outputs...)
		inputs = append(inputs, step.Inputs...)
	}
	for i, path := range outputs {
		for _, other := range outputs[:i] {
			if overlaps(path, other) {
				return nil, fmt.Errorf("overlapping managed outputs %q and %q", path, other)
			}
		}
		for _, input := range inputs {
			if overlaps(input, path) {
				return nil, fmt.Errorf("input %q overlaps managed output %q", input, path)
			}
		}
	}
	return steps, nil
}

// CheckNames lists the pinned profiles, independently of live feedback.
func (c Config) CheckNames() []string {
	names := make([]string, 0, len(c.Checks))
	for name := range c.Checks {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (c Config) Recipe(name string) (Recipe, error) {
	p, ok := c.Checks[name]
	if !ok {
		hint := ""
		if (name == "quick" || len(c.Checks) == 0) && len(c.Quick.Command) != 0 {
			hint = " atc quick runs [quick] on live files."
		}
		names := c.CheckNames()
		if len(names) == 0 {
			return Recipe{}, fmt.Errorf("unknown check %q.%s For pinned checks, define [checks.NAME] in atc.toml and review the policy with atc doctor", name, hint)
		}
		more := ""
		if len(names) > 8 {
			more = ". See atc doctor for the full list"
			names = names[:8]
		}
		return Recipe{}, fmt.Errorf("unknown check %q in atc.toml.%s Choose a pinned [checks.NAME] profile from %s%s", name, hint, strings.Join(names, ", "), more)
	}
	steps, err := c.steps(p)
	if err != nil {
		return Recipe{}, err
	}
	r := Recipe{Root: c.Root, ConfigDigest: c.Digest, Profile: name, Limits: c.Runner,
		Command: p.Command, Cwd: p.Cwd, Env: p.Env, Inputs: p.Inputs, Caches: p.Caches,
		Timeout: p.Timeout, Prepare: steps}
	r.Environment, err = r.runtimeID()
	if err != nil {
		return Recipe{}, err
	}
	r.Digest = digest(r)
	return r, nil
}

func (r Recipe) Validate() error {
	saved := r.Digest
	r.Digest = ""
	if saved == "" || saved != digest(r) {
		return errors.New("invalid pinned recipe digest")
	}
	id, err := r.runtimeID()
	if err != nil {
		return err
	}
	if id != r.Environment {
		return errors.New("verification toolchain or environment changed since submission")
	}
	return nil
}
