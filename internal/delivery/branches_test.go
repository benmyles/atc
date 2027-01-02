package delivery

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportRejectsBranchPrefixConflictsBeforeWriting(t *testing.T) {
	p := fixture(t)
	plan := p.preview()
	gitOK(t, p.Root, "branch", "review")
	gitOK(t, p.Root, "branch", "team/topic")
	gitOK(t, p.Root, "pack-refs", "--all")

	for _, branch := range []string{"review/auth", "team"} {
		spec := p.ExportSpec
		spec.Branch = branch
		if _, err := PreviewExport(spec); err == nil || !strings.Contains(err.Error(), "--branch") {
			t.Errorf("preview accepted a conflicting branch %q: %v", branch, err)
		}
	}
	if _, err := Export(p.ExportSpec, plan.ID); err == nil || errors.Is(err, ErrExportUncertain) {
		t.Errorf("expected a refusal before the ref transaction: %v", err)
	}
	p.absent()
	p.Branch = "team/another"
	p.export()
	p.preserved()
}

func TestExportOutsideBareStores(t *testing.T) {
	p := fixture(t)
	store := filepath.Join(p.dir, "bare")
	gitOK(t, p.dir, "init", "--bare", "-q", "--template=", store)
	for _, path := range []string{filepath.Join(store, "new"), filepath.Join(store, "objects", "new")} {
		spec := p.ExportSpec
		spec.Destination = path
		if _, err := PreviewExport(spec); err == nil || !strings.Contains(err.Error(), "Git store") {
			t.Errorf("expected refusal inside a bare store: %v", err)
		}
	}
	p.absent()
	p.preserved()
}

func TestExportRejectsReservedWorktreeNames(t *testing.T) {
	p := fixture(t)
	spec := p.ExportSpec
	spec.Destination = filepath.Join(p.dir, ".git")
	if _, err := PreviewExport(spec); err == nil || !strings.Contains(err.Error(), "--dest") {
		t.Errorf("accepted .git as the checkout name: %v", err)
	}
	gitOK(t, p.Root, "worktree", "add", "--quiet", "--detach", p.Destination, p.Base)
	gitOK(t, p.Destination, "symbolic-ref", "HEAD", "refs/heads/review")
	spec.Destination = filepath.Join(p.dir, "another")
	if _, err := PreviewExport(spec); err == nil || !strings.Contains(err.Error(), "--branch") {
		t.Errorf("accepted prefix of an unborn branch: %v", err)
	}
	// Moving a worktree on disk leaves its original path registered.
	// Preserve it for the owner to inspect instead of creating a directory.
	must(t, os.Rename(p.Destination, p.Destination+"-moved"))
	p.Branch = "another"
	if _, err := PreviewExport(p.ExportSpec); err == nil || !strings.Contains(err.Error(), "--dest") {
		t.Errorf("accepted a registered worktree destination: %v", err)
	}
	p.absent()
	p.preserved()
}

func TestPublicationRejectsBranchPrefixConflictsBeforeUpload(t *testing.T) {
	p := lfsProject(t)
	remote := p.remote("origin")
	e := p.export()
	plan := publication(t, e, "team/topic")
	// Fetch only ordinary Git objects into an empty local bare repository.
	// No media should be sent for either conflicting ref name.
	gitOK(t, remote, "fetch", "--quiet", p.Root, "main:refs/heads/team", "main:refs/heads/review/item")
	for _, branch := range []string{"team/topic", "review"} {
		if _, err := PreviewPublish(e, "origin", branch); err == nil || !strings.Contains(err.Error(), "--branch") {
			t.Errorf("preview accepted a conflicting branch %q: %v", branch, err)
		}
	}
	if _, err := Publish(e, plan.Remote, plan.Branch, plan.ID); err == nil || errors.Is(err, ErrPublishUncertain) {
		t.Errorf("expected refusal before transport: %v", err)
	}
	if _, err := os.Stat(mediaPath(remote, "base media\n")); !os.IsNotExist(err) {
		t.Error("publication sent media before rejecting a conflicting ref")
	}
	// Recovery still observes the exact target even after a competing
	// parent branch appears. Sibling branches remain usable.
	if state, err := InspectPublication(e, plan); err != nil || state != "unchanged" {
		t.Errorf("inspecting absent target: %q, %v", state, err)
	}
	publication(t, e, "review/another")
	p.preserved()
}
