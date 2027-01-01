package runner

import (
	"bytes"
	"context"
	"crypto/sha1" // Git's sha1 object format.
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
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
	if err = j.attributes(); err != nil {
		return err
	}
	if len(j.lfs) > 0 {
		j.lfsPath, _ = executable("git-lfs", env["PATH"], j.req.Root)
	}
	if j.lfsPath != "" {
		// Skip smudging and network access. Hydration always uses the
		// retained object. A clean filter lets checks inspect Git diffs.
		if _, err = j.git(nil, "config", "--local", "core.hooksPath", "/dev/null"); err != nil {
			return err
		}
		if _, err = j.git(nil, "config", "--local", "lfs.storage", filepath.Join(j.home, "tmp", "lfs")); err != nil {
			return err
		}
		// Git interprets clean drivers as shell snippets. Quote the exact
		// executable from the sanitized PATH, including embedded quotes.
		driver := "'" + strings.ReplaceAll(j.lfsPath, "'", "'\\''") + "' clean -- %f"
		_, err = j.git(nil, "config", "--local", "filter.lfs.clean", driver)
	}
	return err
}

// A reviewed checkpoint may have added new attribute rules. Check this
// revision before checkout even when the imported base was supported.
func (j *job) attributes() error {
	if len(j.paths) == 0 {
		return nil
	}
	names := []byte(strings.Join(j.paths, "\x00") + "\x00")
	args := []string{"check-attr", "--source=" + j.req.Commit, "-z", "--stdin"}
	data, err := j.git(names, append(args, gitstore.ConversionAttributes()...)...)
	if err != nil {
		return err
	}
	tracked, err := gitstore.ParseAttributes(data, j.paths, true)
	if err != nil {
		return err
	}
	j.lfs, err = gitstore.ReadLFSPointers(j.req.Format, j.files, tracked, j.git)
	return err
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
			} else if err := root.RemoveAll(name); err != nil {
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
		if _, err = j.git(nil, "update-index", "--refresh"); err != nil {
			return fmt.Errorf("refresh Git LFS index: %w", err)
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
