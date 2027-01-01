package runner

import (
	"bytes"
	"context"
	"crypto/sha1" // Git's sha1 object format.
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/benmyles/atc/internal/gitstore"
)

// metadata is deliberately independent of Git. Never invoke Git on a
// previously used slot until we know its administrative files are intact.
func metadata(repo string) (string, error) {
	root := filepath.Join(repo, ".git")
	if _, err := dirID(root); err != nil {
		return "", err
	}
	h := sha256.New()
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.IsDir() && (!fi.Mode().IsRegular() || fi.Sys().(*syscall.Stat_t).Nlink != 1) {
			return errors.New("unexpected link or special file in private Git metadata")
		}
		fmt.Fprintf(h, "%s\x00%s\n", name, version(fi))
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

type gitOutput struct {
	// Do not embed bytes.Buffer. Its promoted ReadFrom would allow
	// os/exec to bypass the size limit in Write.
	buf      bytes.Buffer
	overflow bool
}

func (b *gitOutput) Write(p []byte) (int, error) {
	if b.overflow || len(p) > 128<<20-b.buf.Len() {
		b.overflow = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (j *job) git(stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(j.ctx, 5*time.Minute)
	defer cancel()
	flags := []string{
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
		"-c", "core.attributesFile=/dev/null", "-c", "core.autocrlf=false",
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "submodule.recurse=false",
		"-c", "fetch.fsckObjects=true", "-c", "fetch.unpackLimit=1",
	}
	cmd := exec.CommandContext(ctx, j.gitPath, append(flags, args...)...)
	cmd.Dir = j.repo
	cmd.Env = j.gitEnv
	cmd.Stdin = bytes.NewReader(stdin)
	var out gitOutput
	cmd.Stdout = &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("private git %s: %w", args[0], err)
	}
	if out.overflow {
		return nil, fmt.Errorf("private git %s exceeded output limit", args[0])
	}
	return out.buf.Bytes(), nil
}

func (j *job) manifest(commit string) (map[string]gitstore.Entry, error) {
	data, err := j.git(nil, "ls-tree", "-rz", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	repo := gitstore.Repo{Format: j.req.Format}
	return repo.ParseTree(data)
}

func (j *job) fetch() error {
	env, err := environment(j.req.Root, j.home, nil)
	if err != nil {
		return err
	}
	j.gitPath, err = executable("git", env["PATH"], j.req.Root)
	if err != nil {
		return err
	}
	j.gitEnv = envStrings(env)
	if j.slot.Revision == "" {
		if _, err := j.git(nil, "init", "-q", "--template=", "--object-format="+j.req.Format, "."); err != nil {
			return err
		}
	}
	spec := "+refs/atc/pins/" + j.req.Commit + ":refs/atc/check"
	if _, err := j.git(nil, "fetch", "-q", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", j.req.Store, spec); err != nil {
		return fmt.Errorf("cannot fetch retained pin %s: %w", j.req.Commit, err)
	}
	out, err := j.git(nil, "rev-parse", "refs/atc/check", "refs/atc/check^{tree}")
	if err != nil {
		return err
	}
	if string(out) != j.req.Commit+"\n"+j.req.Tree+"\n" {
		return errors.New("fetched pin or tree differs from request")
	}
	j.files, err = j.manifest(j.req.Commit)
	if err != nil {
		return err
	}
	for path := range j.files {
		j.paths = append(j.paths, path)
		for _, out := range j.outputs() {
			if overlaps(path, out) {
				return fmt.Errorf("managed output %q collides with tracked source %q", out, path)
			}
		}
	}
	sort.Strings(j.paths)
	tracked, err := j.attributes(j.req.Commit, j.paths)
	if err != nil {
		return err
	}
	j.lfs, err = gitstore.ReadLFSPointers(j.req.Format, j.files, tracked, j.git)
	if err != nil {
		return err
	}
	return j.configureLFS(env["PATH"], len(tracked) > 0)
}

func (j *job) configureLFS(searchPath string, needsLFS bool) error {
	if !needsLFS && len(attributeRules(j.files)) > 0 {
		// LFS checks can also run before the first matching file is
		// added, or after the last one is removed. This is only a hint
		// to prepare the helper. check-attr alone governs projection.
		_, err := j.git(nil, "grep", "-q", "-F", "filter=lfs", j.req.Commit, "--", ":(glob)**/.gitattributes")
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
			return err
		}
		needsLFS = err == nil
	}
	if needsLFS {
		j.lfsPath, _ = executable("git-lfs", searchPath, j.req.Root)
	}
	if j.lfsPath != "" {
		// Skip smudging and network access. Hydration always uses the
		// retained object. A clean filter lets checks inspect Git diffs.
		if _, err := j.git(nil, "config", "--local", "core.hooksPath", "/dev/null"); err != nil {
			return err
		}
		if _, err := j.git(nil, "config", "--local", "lfs.storage", j.lfsStorage()); err != nil {
			return err
		}
		// Git expands %f before interpreting the clean driver as a shell
		// snippet. Preserve both literal percent signs and single quotes.
		escape := strings.NewReplacer("%", "%%", "'", "'\\''")
		driver := "'" + escape.Replace(j.lfsPath) + "' clean -- %f"
		_, err := j.git(nil, "config", "--local", "filter.lfs.clean", driver)
		return err
	}
	if j.slot.Revision == "" {
		return nil
	}
	// The previous checkout may have used Git LFS or a different
	// toolchain. Give an ordinary replay the same config as a fresh
	// slot, including when the old helper is no longer on PATH.
	keys, err := j.git(nil, "config", "--local", "--name-only", "-z", "--list")
	if err != nil {
		return err
	}
	for key := range strings.SplitSeq(string(keys), "\x00") {
		// Git LFS itself also records lfs.repositoryformatversion.
		if key == "core.hookspath" || key == "filter.lfs.clean" || strings.HasPrefix(key, "lfs.") {
			if _, err := j.git(nil, "config", "--local", "--unset-all", key); err != nil {
				return err
			}
		}
	}
	return nil
}

func (j *job) lfsStorage() string {
	return filepath.Join(j.home, "tmp", "lfs")
}

// A reviewed checkpoint may have added new attribute rules. Check this
// revision before checkout even when the imported base was supported.
func (j *job) attributes(commit string, paths []string) (map[string]bool, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	names := []byte(strings.Join(paths, "\x00") + "\x00")
	args := []string{"check-attr", "--source=" + commit, "-z", "--stdin"}
	data, err := j.git(names, append(args, gitstore.ConversionAttributes()...)...)
	if err != nil {
		return nil, err
	}
	return gitstore.ParseAttributes(data, paths, true)
}

func attributeRules(files map[string]gitstore.Entry) map[string]gitstore.Entry {
	rules := map[string]gitstore.Entry{}
	for name, entry := range files {
		if filepath.Base(name) == ".gitattributes" {
			rules[name] = entry
		}
	}
	return rules
}

// Keep tracked paths from the current index until Git switches commits.
// Everything else, including ignored files, must belong to this request's
// compatible installation or cache. No Git ignore rules govern this step.
func (j *job) clean(kept []string) error {
	if j.slot.Revision == "" {
		return nil
	}
	old, err := j.manifest(j.slot.Revision)
	if err != nil {
		return err
	}
	keep := map[string]bool{".git": true}
	parents := map[string]bool{}
	for name := range old {
		keep[name] = true
	}
	if j.slot.Revision != j.req.Commit && !maps.Equal(attributeRules(old), attributeRules(j.files)) {
		// A forced checkout can still leave an expanded asset in place
		// if its blob ID is unchanged. Make Git restore the literal blob
		// when the target no longer expands that path.
		var unchanged []string
		for _, name := range j.paths {
			prev := old[name]
			if _, expanded := j.lfs[name]; !expanded && prev.OID == j.files[name].OID && prev.Mode != "120000" {
				unchanged = append(unchanged, name)
			}
		}
		tracked, err := j.attributes(j.slot.Revision, unchanged)
		if err != nil {
			return err
		}
		for name := range tracked {
			delete(keep, name)
		}
	}
	for _, name := range kept {
		keep[name] = true
	}
	for name := range keep {
		for p := filepath.Dir(name); p != "."; p = filepath.Dir(p) {
			parents[p] = true
		}
	}
	root, err := os.OpenRoot(j.repo)
	if err != nil {
		return err
	}
	defer root.Close()
	var visit func(string) error
	visit = func(path string) error {
		entries, err := fs.ReadDir(root.FS(), path)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := filepath.Join(path, entry.Name())
			if keep[name] {
				continue
			}
			if parents[name] && entry.IsDir() {
				if err := visit(name); err != nil {
					return err
				}
			} else if err := removeScratch(root, name); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(".")
}

func (j *job) checkout() error {
	kept, err := j.reusable()
	if err != nil {
		return err
	}
	if err := j.clean(kept); err != nil {
		return err
	}
	if _, err := j.git(nil, "checkout", "-q", "--detach", "--force", "--no-recurse-submodules", j.req.Commit); err != nil {
		return err
	}
	head, err := readSmall(filepath.Join(j.repo, ".git", "HEAD"), 128)
	if err != nil {
		return err
	}
	if string(head) != j.req.Commit+"\n" {
		return errors.New("private HEAD is not detached at requested commit")
	}
	projection := gitstore.Repo{Root: j.repo, Format: j.req.Format, Store: j.req.Store}
	for path, o := range j.lfs {
		if err = j.ctx.Err(); err != nil {
			return err
		}
		if err = projection.Hydrate(path, j.files[path], o); err != nil {
			return err
		}
	}
	if j.lfsPath != "" {
		if len(j.lfs) == 0 {
			// An empty stream lets Git LFS initialize its own local
			// metadata before validation, even with no payload to clean.
			if _, err := j.git(nil, "lfs", "clean"); err != nil {
				return fmt.Errorf("initialize Git LFS: %w", err)
			}
		}
		if _, err = j.git(nil, "update-index", "--refresh"); err != nil {
			return fmt.Errorf("refresh Git LFS index: %w", err)
		}
		// Git can skip the clean filter on an unchanged file, but the
		// temporary media cache starts empty on every run. Verify or
		// populate each distinct object for commands like git lfs fsck.
		cached := make(map[gitstore.LFSObject]bool)
		for _, o := range j.lfs {
			if err := j.ctx.Err(); err != nil {
				return err
			}
			if !cached[o] {
				if err := projection.ExportLFS(j.lfsStorage(), o); err != nil {
					return fmt.Errorf("populate temporary Git LFS cache: %w", err)
				}
				cached[o] = true
			}
		}
	}
	j.slot.Revision = j.req.Commit
	j.slot.Metadata, err = metadata(j.repo)
	if err != nil {
		return err
	}
	j.identities = make(map[string]string, len(j.files))
	return nil
}

func (j *job) validateSources() error {
	if err := j.pool.check(j.slot); err != nil {
		return err
	}
	if err := noMounts(j.pool.root); err != nil {
		return err
	}
	if stamp, err := metadata(j.repo); err != nil || stamp != j.slot.Metadata {
		return errors.New("verification Git metadata changed")
	}
	projection := gitstore.Repo{Root: j.repo, Format: j.req.Format}
	root, err := os.OpenRoot(j.repo)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, path := range j.paths {
		if err := j.ctx.Err(); err != nil {
			return err
		}
		want := j.files[path]
		var identity string
		if want.Mode == "120000" {
			identity, err = j.verifyLink(root, path, want)
			if err != nil {
				return err
			}
		} else {
			_, lfs := j.lfs[path]
			actual, err := projection.CaptureAs(path, lfs)
			if err != nil {
				return err
			}
			if actual.Entry != want || actual.Pointer {
				return fmt.Errorf("verification input changed: %q", path)
			}
			identity = actual.Identity
		}
		if initial, ok := j.identities[path]; ok && initial != identity {
			return fmt.Errorf("verification input rewritten: %q", path)
		}
		j.identities[path] = identity
	}
	return ValidateWatched(j.repo, j.files, j.req.Recipe)
}

func (j *job) verifyLink(root *os.Root, path string, want gitstore.Entry) (string, error) {
	fi, err := root.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return "", fmt.Errorf("verification symlink changed: %q", path)
	}
	target, err := root.Readlink(path)
	if err != nil {
		return "", err
	}
	data := []byte(fmt.Sprintf("blob %d\x00%s", len(target), target))
	oid := fmt.Sprintf("%x", sha256.Sum256(data))
	if j.req.Format == "sha1" {
		oid = fmt.Sprintf("%x", sha1.Sum(data))
	}
	if oid != want.OID {
		return "", fmt.Errorf("verification symlink changed: %q", path)
	}
	if _, err := root.Stat(path); err != nil {
		return "", fmt.Errorf("escaping or broken verification symlink %q: %w", path, err)
	}
	real, err := filepath.EvalSymlinks(filepath.Join(j.repo, path))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(j.repo, real)
	if err != nil || !localPath(rel) {
		return "", fmt.Errorf("unsupported symlink %q", path)
	}
	for tracked := range j.files {
		if within(tracked, rel) {
			return version(fi), nil
		}
	}
	return "", fmt.Errorf("symlink %q target must be tracked", path)
}
