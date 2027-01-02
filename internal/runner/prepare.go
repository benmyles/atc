package runner

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

func (j *job) outputs() []string {
	result := append([]string{}, j.req.Recipe.Caches...)
	for _, s := range j.req.Recipe.Prepare {
		result = append(result, s.Outputs...)
	}
	return result
}

func (r Recipe) watched() []string {
	result := append([]string{}, r.Inputs...)
	for _, s := range r.Prepare {
		result = append(result, s.Inputs...)
	}
	return result
}

// Key against the selected tree rather than a mutable stat cache. Missing
// manifests have their own identity. Include prior steps to conservatively
// invalidate an installer that may consume another step's outputs.
func (j *job) installKey(s Step, previous []string) (string, bool, error) {
	// The consuming test command may vary across profiles sharing this
	// installer. Only the installer's own toolchain and settings count.
	limits := j.req.Recipe.Limits
	runtime, err := (Recipe{Root: j.req.Root, Command: s.Command, Env: s.Env, Limits: limits}).runtimeID()
	if err != nil {
		return "", false, err
	}
	parts := []string{runtime, digest(s), digest(previous), fmt.Sprint(limits.CPU, limits.MemoryMB)}
	cacheable := len(s.Inputs) > 0
	if s.Cwd != "" && s.Cwd != "." {
		// Retaining an output such as web/node_modules can keep web/
		// present even after its last tracked file was deleted. Require
		// a cold setup when only an earlier installer could supply cwd.
		prefix := s.Cwd + "/"
		i, _ := slices.BinarySearch(j.paths, prefix)
		if i == len(j.paths) || !strings.HasPrefix(j.paths[i], prefix) {
			cacheable = false
		}
	}
	inputs := append([]string{}, s.Inputs...)
	if cmd := s.Command[0]; strings.Contains(cmd, "/") && !filepath.IsAbs(cmd) {
		execPath := filepath.Join(s.Cwd, cmd)
		if !localPath(execPath) {
			return "", false, fmt.Errorf("invalid installer path %q", execPath)
		}
		// A tracked symlink can keep the same blob while its executable
		// target changes. A symlink in a parent instead makes the lexical
		// path absent from the manifest. Only direct tracked executables
		// have a bounded key. Resolve and check any aliases after checkout,
		// but never trust an old installation built through one.
		// A parent traversal can also hide an alias in the cleaned key.
		if j.files[execPath].Mode != "100755" || strings.Contains(cmd, "/../") {
			cacheable = false
			parts = append(parts, j.req.Tree)
		}
		inputs = append(inputs, execPath)
	}
	for _, input := range inputs {
		parts = append(parts, input)
		for _, path := range j.paths {
			if within(path, input) {
				e := j.files[path]
				// The same Git blob can be literal pointer text in one
				// revision and an expanded LFS input in another.
				parts = append(parts, path, e.Mode, e.OID, j.lfs[path].OID)
			}
		}
	}
	return digest(parts), cacheable, nil
}

// An install marker is evidence only about the output set currently on
// disk. Check every output entry's identity, mode, size and change time,
// without reopening every installed library to hash its contents.
func (j *job) outputStamp(s Step) (string, error) {
	root, err := os.OpenRoot(j.repo)
	if err != nil {
		return "", err
	}
	defer root.Close()
	h := sha256.New()
	for _, out := range s.Outputs {
		full := filepath.Join(j.repo, out)
		if real, err := filepath.EvalSymlinks(full); err != nil || real != full {
			if errors.Is(err, os.ErrNotExist) && s.Cwd != "" && s.Cwd != "." {
				return "", fmt.Errorf("missing output %q. The command runs in %q, but outputs are relative to the project root", out, s.Cwd)
			}
			return "", fmt.Errorf("missing or symlinked output %q", out)
		}
		err := fs.WalkDir(root.FS(), out, func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := j.ctx.Err(); err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			switch {
			case fi.Mode()&os.ModeSymlink != 0:
				if _, err := root.Stat(name); err != nil {
					return fmt.Errorf("broken or external output link %q", name)
				}
			case fi.Mode().IsRegular():
				if fi.Sys().(*syscall.Stat_t).Nlink != 1 {
					return fmt.Errorf("hard-linked managed output %q", name)
				}
			case !fi.IsDir():
				return fmt.Errorf("unsupported managed output %q", name)
			}
			fmt.Fprintf(h, "%s\x00%s\n", name, version(fi))
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Keep candidates through checkout. A matching key alone is insufficient
// to reuse an installation. Validate the on-disk outputs against the new
// revision in confirmReuse before launching any commands.
func (j *job) reuseCandidates() ([]string, error) {
	keys := []string{}
	kept := []string{}
	ready := make(map[string]installation)
	reusable := !j.req.Final
	for _, s := range j.req.Recipe.Prepare {
		key, cacheable, err := j.installKey(s, keys)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
		j.keys[s.Name] = key
		prior := j.slot.Installed[s.Name]
		if reusable && cacheable && prior.Key == key {
			ready[s.Name] = prior
			kept = append(kept, s.Outputs...)
			continue
		}
		reusable = false
	}
	cacheKey := digest([]string{j.req.Recipe.Digest, digest(keys)})
	if reusable && cacheKey == j.slot.CacheKey {
		for _, cache := range j.req.Recipe.Caches {
			full := filepath.Join(j.repo, cache)
			if real, err := filepath.EvalSymlinks(full); err == nil && real == full {
				kept = append(kept, cache)
			}
		}
	}
	j.slot.CacheKey = cacheKey
	j.slot.Installed = ready
	// Invalidate *before* any installation or checkout can change outputs.
	return kept, j.pool.save()
}

// Switching revisions can break a link inside an otherwise unchanged
// installation. Drop that step, its dependents and the check caches before
// reinstalling, while preserving earlier independently valid steps.
func (j *job) confirmReuse() error {
	var kept []string
	steps := j.req.Recipe.Prepare
	for i, s := range steps {
		prior, ok := j.slot.Installed[s.Name]
		if !ok {
			break
		}
		if stamp, err := j.outputStamp(s); err == nil && stamp == prior.Outputs {
			kept = append(kept, s.Outputs...)
			continue
		}
		if err := j.ctx.Err(); err != nil {
			return err
		}
		for _, drop := range steps[i:] {
			delete(j.slot.Installed, drop.Name)
		}
		if err := j.pool.save(); err != nil {
			return err
		}
		return j.clean(kept)
	}
	return nil
}

func (j *job) prepare() error {
	var installed []Step
	for _, s := range j.req.Recipe.Prepare {
		if _, ok := j.slot.Installed[s.Name]; ok {
			j.result.Reused = append(j.result.Reused, s.Name)
			installed = append(installed, s)
			continue
		}
		if err := j.removeOutputs(s); err != nil {
			return err
		}
		j.result.Prepared = append(j.result.Prepared, s.Name)
		err := j.execute(s.Profile, true)
		if checkErr := j.validate(); checkErr != nil {
			return errors.Join(err, checkErr)
		}
		if err != nil {
			return fmt.Errorf("prepare %s: %w", s.Name, err)
		}
		stamp, err := j.outputStamp(s)
		if err != nil {
			return fmt.Errorf("prepare %s: %w", s.Name, err)
		}
		if err := j.validateInstall(installed); err != nil {
			return err
		}
		j.slot.Installed[s.Name] = installation{Key: j.keys[s.Name], Outputs: stamp}
		installed = append(installed, s)
		if err := j.validatePreparedScope(installed); err != nil {
			return fmt.Errorf("prepare %s: %w", s.Name, err)
		}
		if err := j.pool.save(); err != nil {
			return err
		}
	}
	j.result.Installation = digest(j.slot.Installed)
	return nil
}

// Reject an undeclared preparation output before it can influence the test
// or a later installer. If an installer runs, incompatible caches were
// dropped during checkout, leaving only tracked and owned files here.
func (j *job) validatePreparedScope(steps []Step) error {
	dirs := map[string]bool{".": true}
	outputs := map[string]bool{".git": true}
	parents := func(name string) {
		for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
			dirs[dir] = true
		}
	}
	for path := range j.files {
		parents(path)
	}
	for _, step := range steps {
		for _, out := range step.Outputs {
			outputs[out] = true
			parents(out)
		}
	}
	root, err := os.OpenRoot(j.repo)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if outputs[path] {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if dirs[path] && d.IsDir() || j.files[path].Mode != "" {
			return nil
		}
		return fmt.Errorf("undeclared preparation output %q", path)
	})
}

func (j *job) removeOutputs(s Step) error {
	root, err := os.OpenRoot(j.repo)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range s.Outputs {
		// Never let an earlier installer redirect removal into source via
		// a newly created parent symlink, even one within the checkout.
		parent := filepath.Join(j.repo, filepath.Dir(name))
		real, err := filepath.EvalSymlinks(parent)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || real != parent {
			return fmt.Errorf("unsafe output parent for %q", name)
		}
		if err := removeScratch(root, name); err != nil {
			return err
		}
	}
	return nil
}

func (j *job) validateInstall(steps []Step) error {
	for _, s := range steps {
		stamp, err := j.outputStamp(s)
		if err != nil {
			return err
		}
		if j.slot.Installed[s.Name].Outputs != stamp {
			return fmt.Errorf("managed outputs changed for prepare %q", s.Name)
		}
	}
	return nil
}
