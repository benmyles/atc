package delivery

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportRechecksDestinationBeforeCreation(t *testing.T) {
	p := fixture(t)
	parent := filepath.Join(p.dir, "exports")
	must(t, os.Mkdir(parent, 0700))
	p.Destination = filepath.Join(parent, "review")
	plan := p.preview()
	replaced := false
	_, err := ExportChecked(p.ExportSpec, plan.ID, func() error {
		if replaced {
			return nil
		}
		replaced = true
		must(t, os.Rename(parent, parent+".old"))
		return os.Mkdir(parent, 0700)
	})
	if err == nil || errors.Is(err, ErrExportUncertain) {
		t.Fatal("expected refusal before checkout creation", err)
	}
	p.absent()
	if _, err := os.Stat(filepath.Join(parent+".old", "review")); !os.IsNotExist(err) {
		t.Fatal("created worktree in replaced parent")
	}
	p.preserved()
}

func TestExportRechecksDetachedCandidateBeforeAttachment(t *testing.T) {
	p := fixture(t)
	plan := p.preview()
	path := filepath.Join(p.Destination, "editable")
	_, err := ExportChecked(p.ExportSpec, plan.ID, func() error {
		if _, err := os.Stat(path); err == nil {
			write(t, path, "late edit\n", 0644)
		}
		return nil
	})
	if err == nil || errors.Is(err, ErrExportUncertain) {
		t.Error("expected refusal before branch attachment", err)
	}
	if got := gitOK(t, p.Root, "for-each-ref", "refs/heads/"+p.Branch); got != "" {
		t.Error("attached a dirty candidate")
	}
	if got := string(read(t, path)); got != "late edit\n" {
		t.Fatal("discarded edit")
	}
	p.preserved()
}

func TestExportRejectsUnbornBranchInAnotherWorktree(t *testing.T) {
	p := fixture(t)
	other := filepath.Join(p.dir, "other")
	gitOK(t, p.Root, "worktree", "add", "--quiet", "--detach", other, p.Base)
	gitOK(t, other, "symbolic-ref", "HEAD", "refs/heads/"+p.Branch)
	if _, err := PreviewExport(p.ExportSpec); err == nil {
		t.Error("accepted another worktree's unborn branch")
	}
	p.absent()
	p.preserved()
}

func TestExportChecksLinkedPolicyBeforeCheckout(t *testing.T) {
	p := lfsProject(t)
	cfg := filepath.Join(p.dir, "linked.config")
	hooks := filepath.Join(p.dir, "linked-hooks")
	for _, name := range []string{"reference-transaction", "post-index-change", "post-checkout"} {
		write(t, filepath.Join(hooks, name), "#!/bin/sh\necho "+name+" >>\"$HOME/unreviewed-hooks\"\n", 0755)
	}
	gitOK(t, p.Root, "config", "--file", cfg, "core.hooksPath", hooks)
	gitOK(t, p.Root, "config", "--file", cfg, "filter.lfs.process", "touch \"$HOME/unreviewed-filter\"")
	gitOK(t, p.Root, "config", "includeIf.gitdir:"+p.repo.CommonDir+"/worktrees/**.path", cfg)
	plan := p.preview()
	if _, err := Export(p.ExportSpec, plan.ID); err == nil || errors.Is(err, ErrExportUncertain) {
		t.Fatal("expected refusal before checking out files", err)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "unreviewed-filter")); !os.IsNotExist(err) {
		t.Error("executed a linked-worktree filter before checking the policy")
	}
	if _, err := os.Stat(filepath.Join(p.dir, "unreviewed-hooks")); !os.IsNotExist(err) {
		t.Error("executed a linked-worktree hook before checking the policy")
	}
	if got := gitOK(t, p.Root, "for-each-ref", "refs/heads/"+p.Branch); got != "" {
		t.Error("attached a branch under an unreviewed policy")
	}
	p.preserved()
}

func TestExportChecksLinkedPolicyBetweenSteps(t *testing.T) {
	p := lfsProject(t)
	write(t, filepath.Join(p.Root, "art.bin"), "another version\n", 0644)
	p.step(13, "Update media", "art.bin")
	cfg := filepath.Join(p.dir, "linked.config")
	write(t, cfg, "", 0600)
	gitOK(t, p.Root, "config", "--unset", "filter.lfs.process")
	gitOK(t, p.Root, "config", "--global", "includeIf.gitdir:"+p.repo.CommonDir+"/worktrees/**.path", cfg)
	gitOK(t, p.Root, "config", "--file", cfg+".new", "filter.lfs.process", "touch \"$HOME/unreviewed-filter\"")
	p.hook("post-commit", `cp "$HOME/linked.config.new" "$HOME/linked.config"`)
	plan := p.preview()
	if _, err := Export(p.ExportSpec, plan.ID); err == nil || errors.Is(err, ErrExportUncertain) {
		t.Fatal("expected refusal before the second step", err)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "unreviewed-filter")); !os.IsNotExist(err) {
		t.Error("executed a filter introduced by the previous hook")
	}
	p.preserved()
}

func TestExportRunsPostCheckoutOnce(t *testing.T) {
	p := fixture(t)
	p.hook("post-checkout", `echo "$1 $2 $3" >>"$HOME/checkout-log"`)
	p.export()
	got := string(read(t, filepath.Join(p.dir, "checkout-log")))
	want := strings.Repeat("0", len(p.Base)) + " " + p.Base + " 1\n"
	if got != want {
		t.Fatalf("post-checkout received %q, wanted %q", got, want)
	}
	p.preserved()
}

func TestExportPreservesEditsBeforeInitialCheckout(t *testing.T) {
	p := fixture(t)
	plan := p.preview()
	original, err := exec.LookPath("git")
	must(t, err)
	bin := filepath.Join(p.dir, "bin")
	write(t, filepath.Join(bin, "git"), fmt.Sprintf(`#!/bin/sh
prev=
for arg in "$@"; do
    if [ "$prev" = worktree ] && [ "$arg" = add ]; then
        '%[1]s' "$@" || exit 3
        echo late >'%[2]s/human'
        exit 0
    fi
    prev=$arg
done
exec '%[1]s' "$@"
`, original, p.Destination), 0755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if _, err := Export(p.ExportSpec, plan.ID); err == nil {
		t.Error("accepted an edit during checkout")
	}
	if string(read(t, filepath.Join(p.Destination, "human"))) != "late\n" {
		t.Fatal("overwrote an edit during checkout")
	}
	p.preserved()
}

func TestExportDoesNotFetchMissingMediaDuringCheckout(t *testing.T) {
	for _, phase := range []string{"base", "step"} {
		t.Run(phase, func(t *testing.T) {
			p := lfsProject(t)
			remote := p.remote("origin")
			data := "base media\n"
			if phase == "step" {
				data = "new media\n"
				write(t, filepath.Join(p.Root, "art.bin"), data, 0644)
				p.Steps = nil
				p.step(13, "New art", "art.bin")
			}
			write(t, mediaPath(remote, data), data, 0644)
			p.hook("post-checkout", "grep -qx 'base media' art.bin")
			name := mediaPath(p.repo.CommonDir, data)
			original, err := exec.LookPath("git")
			must(t, err)
			bin := filepath.Join(p.dir, "bin")
			// Remove one reviewed object after ATC's last preflight but
			// before Git's smudge filter could fetch it from the remote.
			write(t, filepath.Join(bin, "git"), fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = read-tree ] && [ "$PWD" = '%[1]s' ]; then
        phase=base
        if [ -f art.bin ]; then phase=step; fi
        if [ "$phase" = '%[2]s' ] && [ -f '%[3]s' ]; then
            mv '%[3]s' "$HOME/displaced" || exit 3
        fi
    fi
done
exec '%[4]s' "$@"
`, p.Destination, phase, name, original), 0755)
			path := os.Getenv("PATH")
			t.Setenv("PATH", bin+":"+path)
			if _, err = Export(p.ExportSpec, p.preview().ID); err == nil || errors.Is(err, ErrExportUncertain) {
				t.Errorf("expected refusal before attaching a branch: %v", err)
			}
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Error("checkout restored media from the remote")
			}
			if string(read(t, filepath.Join(p.dir, "displaced"))) != data {
				t.Fatal("missed the checkout race")
			}
			if got := gitOK(t, p.Root, "for-each-ref", "refs/heads/"+p.Branch); got != "" {
				t.Fatal("attached a branch despite missing media")
			}
			t.Setenv("PATH", path)
			p.Destination += "-fresh"
			p.export()
			p.preserved()
		})
	}
}
