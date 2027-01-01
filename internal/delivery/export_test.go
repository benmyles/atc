package delivery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/benmyles/atc/internal/gitstore"
)

// Every Git write, including test hooks and remotes, stays inside t.TempDir.
type project struct {
	t *testing.T
	ExportSpec
	dir   string
	repo  *gitstore.Repo
	index []byte
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func gitOK(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir).read(args...)
	if err != nil {
		t.Fatalf("%s %q: %v", dir, args, err)
	}
	return out
}

func write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(data), mode))
	must(t, os.Chmod(path, mode))
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return b
}

func fixture(t *testing.T) *project {
	t.Helper()
	return configuredFixture(t, "sha1", nil)
}

func configuredFixture(t *testing.T, format string, beforeBase func(string)) *project {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	root := filepath.Join(dir, "live")
	gitOK(t, dir, "init", "--quiet", "--template=", "--object-format="+format, "--initial-branch=main", root)
	gitOK(t, root, "config", "user.name", "Delivery Test")
	gitOK(t, root, "config", "user.email", "atc@example.invalid")
	for _, file := range []string{"editable", "human", "obsolete", "script"} {
		write(t, filepath.Join(root, file), "original\n", 0644)
	}
	if beforeBase != nil {
		beforeBase(root)
	}
	gitOK(t, root, "add", ".")
	gitOK(t, root, "commit", "--quiet", "-m", "Base")
	base := gitOK(t, root, "rev-parse", "HEAD")
	write(t, filepath.Join(root, "human"), "staged\n", 0644)
	gitOK(t, root, "add", "human")
	write(t, filepath.Join(root, "human"), "unstaged\n", 0644)
	write(t, filepath.Join(root, "draft"), "private draft\n", 0644)
	index := read(t, filepath.Join(root, ".git/index"))
	r, err := gitstore.Discover(root)
	must(t, err)
	r.Store = filepath.Join(dir, "state", "objects.git")
	must(t, os.Mkdir(filepath.Dir(r.Store), 0700))
	must(t, r.Init(base))
	p := &project{
		t: t, dir: dir, repo: r, index: index,
		ExportSpec: ExportSpec{Root: root, Store: r.Store, Base: base,
			Destination: filepath.Join(dir, "review checkout"), Branch: "review/auth"},
	}
	write(t, filepath.Join(root, "editable"), "one\n", 0644)
	p.step(12, "First public change", "editable")
	return p
}

func (p *project) step(task int, message string, paths ...string) {
	p.t.Helper()
	parent := p.Base
	if len(p.Steps) > 0 {
		parent = p.Steps[len(p.Steps)-1].Tip
	}
	changes := make(map[string]gitstore.Captured)
	for _, path := range paths {
		c, err := p.repo.Capture(path)
		must(p.t, err)
		changes[path] = c
	}
	tip, err := p.repo.Commit(parent, changes, "private worker metadata")
	must(p.t, err)
	must(p.t, p.repo.Pin(tip))
	p.Steps = append(p.Steps, Step{Task: task, Tip: tip, Message: message})
}

func (p *project) preview() ExportPlan {
	p.t.Helper()
	plan, err := PreviewExport(p.ExportSpec)
	must(p.t, err)
	return plan
}

func (p *project) export() Exported {
	p.t.Helper()
	e, err := Export(p.ExportSpec, p.preview().ID)
	must(p.t, err)
	return e
}

func (p *project) hook(name, body string) {
	p.t.Helper()
	write(p.t, filepath.Join(p.repo.CommonDir, "hooks", name), "#!/bin/sh\nset -eu\n"+body+"\n", 0755)
}

func (p *project) preserved() {
	p.t.Helper()
	if gitOK(p.t, p.Root, "rev-parse", "HEAD") != p.Base ||
		!bytes.Equal(p.index, read(p.t, filepath.Join(p.Root, ".git/index"))) ||
		string(read(p.t, filepath.Join(p.Root, "human"))) != "unstaged\n" ||
		string(read(p.t, filepath.Join(p.Root, "draft"))) != "private draft\n" {
		p.t.Fatal("live checkout changed")
	}
}

func (p *project) absent() {
	p.t.Helper()
	if _, err := os.Lstat(p.Destination); !errors.Is(err, os.ErrNotExist) {
		p.t.Fatal("unexpected export checkout")
	}
	if out := gitOK(p.t, p.Root, "for-each-ref", "refs/heads/"+p.Branch); out != "" {
		p.t.Fatal("unexpected export branch")
	}
}

func TestReviewedStackAndPin(t *testing.T) {
	p := fixture(t)
	odd := "folder/new\tfile\n雪"
	write(t, filepath.Join(p.Root, odd), "binary\x00data", 0644)
	write(t, filepath.Join(p.Root, "editable"), "two\n", 0644)
	write(t, filepath.Join(p.Root, "script"), "original\n", 0755)
	must(t, os.Remove(filepath.Join(p.Root, "obsolete")))
	p.step(13, "Second public change\n\nReviewed body", "editable", odd, "obsolete", "script")
	t.Setenv("GIT_DIR", p.Store)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(p.Root, "draft"))
	t.Setenv("GIT_WORK_TREE", p.Root)
	plan := p.preview()
	if !reflect.DeepEqual(plan, p.preview()) || len(plan.Changes) != 2 ||
		!slices.Equal(plan.Changes[1].Paths, []string{"editable", odd, "obsolete", "script"}) {
		t.Fatalf("unstable or incomplete preview %+v", plan)
	}
	if _, err := Export(p.ExportSpec, "incorrect"); err == nil {
		t.Fatal("unapproved export")
	}
	p.preserved()
	p.absent()
	e, err := Export(p.ExportSpec, plan.ID)
	must(t, err)
	must(t, InspectExport(e))
	if len(e.Commits) != 2 || gitOK(t, p.Root, "rev-parse", p.Branch) != e.Commit ||
		gitOK(t, p.Destination, "show", "HEAD~1:editable") != "one" ||
		gitOK(t, p.Destination, "show", "HEAD:editable") != "two" ||
		gitOK(t, p.Destination, "show", "HEAD:human") != "original" ||
		string(read(t, filepath.Join(p.Destination, odd))) != "binary\x00data" {
		t.Fatal("incorrect exported stack")
	}
	for _, path := range []string{"obsolete", "draft"} {
		if _, err := os.Lstat(filepath.Join(p.Destination, path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("excluded path leaked to delivery", path)
		}
	}
	for i, step := range p.Steps {
		if _, err := git(p.Root).read("cat-file", "-e", step.Tip); err == nil {
			t.Fatal("private commit leaked into ordinary Git")
		}
		if got := gitOK(t, p.Root, "rev-parse", e.Commits[i]+"^{tree}"); got != plan.Changes[i].Tree {
			t.Fatal("tree mismatch", got)
		}
	}
	must(t, PinExport(e, p.Store))
	must(t, p.repo.Verify(e.Commit))
	if gitOK(t, p.Store, "remote") != "" || gitOK(t, p.Root, "for-each-ref", "refs/atc") != "" {
		t.Fatal("unexpected remote or private refs")
	}
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Fatal("replayed export")
	}
	p.preserved()
}

func TestRejectInvalidOrStaleExport(t *testing.T) {
	p := fixture(t)
	plan := p.preview()
	for _, path := range []string{p.Root + "/nested", p.Store + "/nested", p.dir, "../bad", p.dir + "/missing/work"} {
		spec := p.ExportSpec
		spec.Destination = path
		if _, err := PreviewExport(spec); err == nil {
			t.Errorf("accepted destination %q", path)
		}
	}
	for _, branch := range []string{"--all", "refs/heads/wrong", "main", "@{-1}", "foo\ncreate refs/heads/bad", ""} {
		spec := p.ExportSpec
		spec.Branch = branch
		if _, err := PreviewExport(spec); err == nil {
			t.Errorf("accepted branch %q", branch)
		}
	}
	p.Steps[0].Message = "A different message"
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Fatal("accepted stale message")
	}
	plan = p.preview()
	p.hook("pre-commit", "exit 0")
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Fatal("accepted changed hook policy")
	}
	p.absent()
	p.preserved()
	plan = p.preview()
	gitOK(t, p.Root, "add", "human")
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Fatal("accepted changed index")
	}
	p.absent()
}

func TestHookAndSigningFailures(t *testing.T) {
	for _, tc := range []struct{ name, hook, body, expected string }{
		{"reject", "pre-commit", "echo sensitive-output >&2; exit 1", "ordinary commit failed"},
		{"stage", "pre-commit", "echo changed >editable; git add editable", "committed tree"},
		{"extra", "pre-commit", "echo changed >human; git add human", "committed tree"},
		{"unstaged", "pre-commit", "echo changed >human", "unexpected edits"},
		{"after", "post-commit", "echo changed >editable", "unexpected edits"},
		{"message", "commit-msg", "echo replacement >\"$1\"", "committed message"},
		{"moved", "pre-commit", "other=$(git commit-tree HEAD^{tree} -p HEAD -m moved); git update-ref refs/heads/main \"$other\" HEAD", "live base changed"},
		{"unsigned", "", "", "ordinary commit failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture(t)
			if tc.hook != "" {
				p.hook(tc.hook, tc.body)
			} else {
				gitOK(t, p.Root, "config", "commit.gpgSign", "true")
				gitOK(t, p.Root, "config", "gpg.format", "ssh")
				gitOK(t, p.Root, "config", "user.signingKey", filepath.Join(p.dir, "missing"))
			}
			plan := p.preview()
			if tc.hook != "" && !slices.Contains(plan.Policy.Hooks, tc.hook) {
				t.Fatal("preview did not identify hook")
			}
			if _, err := Export(p.ExportSpec, plan.ID); err == nil || !strings.Contains(err.Error(), tc.expected) ||
				strings.Contains(err.Error(), "sensitive-output") {
				t.Fatalf("expected %q, got %v", tc.expected, err)
			}
			if gitOK(t, p.Root, "for-each-ref", "refs/heads/"+p.Branch) != "" {
				t.Fatal("failed candidate published locally")
			}
			if tc.name != "moved" {
				p.preserved()
			}
		})
	}
}

func TestOrdinarySSHSigning(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen unavailable")
	}
	p := fixture(t)
	key := filepath.Join(p.dir, "test-key")
	must(t, exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).Run())
	allowed := filepath.Join(p.dir, "allowed")
	write(t, allowed, "atc@example.invalid "+string(read(t, key+".pub")), 0600)
	for k, v := range map[string]string{
		"gpg.format": "ssh", "user.signingKey": key, "commit.gpgSign": "true",
		"gpg.ssh.allowedSignersFile": allowed,
	} {
		gitOK(t, p.Root, "config", k, v)
	}
	if !p.preview().Policy.Signing {
		t.Fatal("signing not in approval")
	}
	e := p.export()
	gitOK(t, p.Root, "verify-commit", e.Commit)
	p.preserved()
}

func TestConcurrentExportOnlyOneWins(t *testing.T) {
	p := fixture(t)
	plan := p.preview()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, err := Export(p.ExportSpec, plan.ID)
			results <- err
		})
	}
	wg.Wait()
	close(results)
	var failures []string
	for err := range results {
		if err != nil {
			failures = append(failures, fmt.Sprint(err))
		}
	}
	if len(failures) != 1 {
		t.Fatalf("expected one loss, got %v", failures)
	}
	p.preserved()
}

func TestRelativeHookProjection(t *testing.T) {
	t.Run("missing from base", func(t *testing.T) {
		p := fixture(t)
		gitOK(t, p.Root, "config", "core.hooksPath", ".project/hooks")
		write(t, filepath.Join(p.Root, ".project/hooks/pre-commit"), "#!/bin/sh\nexit 0\n", 0755)
		if _, err := PreviewExport(p.ExportSpec); err == nil || !strings.Contains(err.Error(), "hook") {
			t.Fatalf("relative hook could be silently skipped: %v", err)
		}
		p.absent()
	})
	t.Run("tracked and unchanged", func(t *testing.T) {
		p := configuredFixture(t, "sha256", func(root string) {
			write(t, filepath.Join(root, ".project/hooks/pre-commit"), "#!/bin/sh\nexit 1\n", 0755)
		})
		gitOK(t, p.Root, "config", "core.hooksPath", ".project/hooks")
		if _, err := Export(p.ExportSpec, p.preview().ID); err == nil || !strings.Contains(err.Error(), "ordinary commit failed") {
			t.Fatalf("tracked hook did not reject the commit: %v", err)
		}
		p.preserved()
	})
}

func TestExportRejectsConcealedModeChange(t *testing.T) {
	p := fixture(t)
	gitOK(t, p.Root, "config", "core.fileMode", "false")
	p.hook("pre-commit", "chmod +x human")
	if _, err := Export(p.ExportSpec, p.preview().ID); err == nil || !strings.Contains(err.Error(), "mode change") {
		t.Fatalf("missed an executable edit concealed by core.fileMode: %v", err)
	}
	p.preserved()
}

func TestExportRejectsIntegration(t *testing.T) {
	p := fixture(t)
	write(t, filepath.Join(p.Root, "independent"), "other task", 0644)
	c, err := p.repo.Capture("independent")
	must(t, err)
	other, err := p.repo.Commit(p.Base, map[string]gitstore.Captured{"independent": c}, "Other task")
	must(t, err)
	must(t, p.repo.Pin(other))
	merged, err := p.repo.Compose(p.Base, []string{p.Steps[0].Tip, other})
	must(t, err)
	must(t, p.repo.Pin(merged))
	p.Steps[0].Tip = merged
	if _, err = PreviewExport(p.ExportSpec); err == nil {
		t.Fatal("offered to deliver an integration commit")
	}
	p.absent()
	p.preserved()
}

func TestReviewBranchRaceDoesNotOverwrite(t *testing.T) {
	p := fixture(t)
	p.hook("pre-commit", "git update-ref refs/heads/review/auth HEAD")
	plan := p.preview()
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Fatal("review branch should have been reserved by the competing writer")
	}
	if got := gitOK(t, p.Root, "rev-parse", p.Branch); got != p.Base {
		t.Fatal("concurrent branch was overwritten", got)
	}
	if _, err := InspectPlannedExport(plan); err == nil {
		t.Fatal("accepted a detached partial export")
	}
	p.preserved()
}

func TestReviewBranchCannotWriteThroughAlias(t *testing.T) {
	p := fixture(t)
	plan := p.preview()
	gitOK(t, p.Root, "symbolic-ref", "refs/heads/"+p.Branch, "refs/heads/other")
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Fatal("accepted a dangling review branch alias")
	}
	if _, err := git(p.Root).read("show-ref", "--exists", "refs/heads/other"); err == nil {
		t.Fatal("created an unrelated branch")
	}
	p.preserved()
}

func TestExportFromLinkedCheckout(t *testing.T) {
	for _, mode := range []string{"branch", "detached"} {
		t.Run(mode, func(t *testing.T) {
			p := fixture(t)
			source := filepath.Join(p.dir, "linked")
			flags := []string{"worktree", "add", "--quiet"}
			if mode == "detached" {
				flags = append(flags, "--detach")
			} else {
				flags = append(flags, "-b", "linked")
			}
			gitOK(t, p.Root, append(flags, source, p.Base)...)
			write(t, filepath.Join(source, "human"), "linked draft", 0644)
			gitOK(t, source, "add", "human")
			linked, err := gitstore.Discover(source)
			must(t, err)
			index := filepath.Join(linked.GitDir, "index")
			before := read(t, index)
			spec := p.ExportSpec
			spec.Root = source
			plan, err := PreviewExport(spec)
			must(t, err)
			e, err := Export(spec, plan.ID)
			must(t, err)
			must(t, InspectExport(e))
			if !bytes.Equal(before, read(t, index)) ||
				gitOK(t, source, "rev-parse", "HEAD") != p.Base ||
				gitOK(t, source, "show", ":human") != "linked draft" ||
				gitOK(t, e.Destination, "show", "HEAD:human") != "original" {
				t.Fatal("linked checkout or staged edit contaminated the candidate")
			}
			p.preserved()
		})
	}
}

func TestInspectAfterLostLocalReply(t *testing.T) {
	p := configuredFixture(t, "sha256", func(root string) {
		must(t, os.Symlink("editable", filepath.Join(root, "unchanged-link")))
	})
	plan := p.preview()
	original, err := exec.LookPath("git")
	must(t, err)
	bin := filepath.Join(p.dir, "bin")
	write(t, filepath.Join(bin, "git"), fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = update-ref ] && [ "$PWD" = '%[2]s' ]; then
        '%[1]s' "$@" || exit 3
        exit 2
    fi
done
exec '%[1]s' "$@"
`, original, p.Destination), 0755)
	path := os.Getenv("PATH")
	t.Setenv("PATH", bin+":"+path)
	if _, err := Export(p.ExportSpec, plan.ID); !errors.Is(err, ErrExportUncertain) || !strings.Contains(err.Error(), "attach review branch") {
		t.Fatalf("expected a lost update-ref reply, got %v", err)
	}
	t.Setenv("PATH", path)
	before := gitOK(t, p.Root, "show-ref")
	wire, err := json.Marshal(plan)
	must(t, err)
	var journal ExportPlan
	must(t, json.Unmarshal(wire, &journal))
	e, err := InspectPlannedExport(journal)
	must(t, err)
	if len(e.Commit) != 64 || e.Commit != gitOK(t, p.Root, "rev-parse", p.Branch) ||
		before != gitOK(t, p.Root, "show-ref") {
		t.Fatal("incorrect recovery candidate or unexpected Git write")
	}
	must(t, PinExport(e, p.Store))
	if err := PinExport(e, p.Root); err == nil {
		t.Fatal("copied an export pin into another repository")
	}
	journal.Steps[0].Message = "Something else"
	if _, err := InspectPlannedExport(journal); err == nil {
		t.Fatal("accepted an altered intent")
	}
	write(t, filepath.Join(p.Destination, "other"), "human", 0644)
	if _, err := InspectPlannedExport(plan); err == nil {
		t.Fatal("accepted an unrelated edit after interruption")
	}
	p.preserved()
}
