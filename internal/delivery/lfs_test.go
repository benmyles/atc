package delivery

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func lfsProject(t *testing.T) *project {
	t.Helper()
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	return configuredFixture(t, "sha1", func(root string) {
		gitOK(t, root, "lfs", "install", "--local")
		write(t, filepath.Join(root, ".gitignore"), ".lfsconfig\n", 0644)
		write(t, filepath.Join(root, ".gitattributes"), "*.bin filter=lfs diff=lfs merge=lfs -text\n", 0644)
		write(t, filepath.Join(root, "art.bin"), "base media\n", 0644)
	})
}

func mediaPath(gitDir, data string) string {
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	return filepath.Join(gitDir, "lfs", "objects", oid[:2], oid[2:4], oid)
}

func TestRelativeHookRequiresActualReviewedBytes(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	p := configuredFixture(t, "sha1", func(root string) {
		gitOK(t, root, "lfs", "install", "--local", "--skip-smudge")
		write(t, filepath.Join(root, ".gitattributes"), ".hooks/post-checkout filter=lfs -text\n", 0644)
		write(t, filepath.Join(root, ".hooks/post-checkout"), "#!/bin/sh\nexit 0\n", 0755)
	})
	gitOK(t, p.Root, "config", "core.hooksPath", ".hooks")
	if _, err := PreviewExport(p.ExportSpec); err == nil {
		t.Fatal("accepted a pointer blob instead of the reviewed executable hook")
	}
	pointer := gitOK(t, p.Root, "show", "HEAD:.hooks/post-checkout") + "\n"
	write(t, filepath.Join(p.Root, ".hooks/post-checkout"), pointer, 0755)
	if _, err := PreviewExport(p.ExportSpec); err == nil {
		t.Fatal("accepted a live hook pointer that could expand during checkout")
	}
	p.absent()
	p.preserved()
}

func TestLFSMixedStack(t *testing.T) {
	for _, skip := range []bool{false, true} {
		t.Run(fmt.Sprintf("skip-smudge=%t", skip), func(t *testing.T) {
			p := lfsProject(t)
			if skip {
				gitOK(t, p.Root, "lfs", "install", "--local", "--skip-smudge", "--force")
			}
			remote := p.remote("origin")
			gitOK(t, p.Root, "config", "lfs.storage", "alternate")
			data := []string{"base media\n", "middle media\n", "last media\n"}
			for i, content := range data[1:] {
				write(t, filepath.Join(p.Root, "art.bin"), content, 0644)
				p.step(13+i, "Update media", "art.bin")
			}
			must(t, os.Remove(filepath.Join(p.Root, "art.bin")))
			p.step(15, "Remove media", "art.bin")
			plan := p.preview()
			if len(plan.LFS) != len(data) {
				t.Fatal("incomplete stack export manifest")
			}
			e, err := Export(p.ExportSpec, plan.ID)
			must(t, err)
			pub := publication(t, e, "stack")
			if pub.PrePushMayUploadHistory {
				t.Error("warned about public history before a root base")
			}
			if len(pub.LFS) != len(data) {
				t.Fatal("incomplete stack publication manifest")
			}
			_, err = Publish(e, pub.Remote, pub.Branch, pub.ID)
			must(t, err)
			for _, content := range data {
				if string(read(t, mediaPath(remote, content))) != content {
					t.Fatal("missing media")
				}
			}
			p.preserved()
		})
	}
}

func TestLFSDeliveryUsesEffectiveStorage(t *testing.T) {
	p := lfsProject(t)
	remote := p.remote("origin")
	// The local bare server shares this fixture's HOME. Give it its own
	// cache so the client's global setting cannot mask a missing upload.
	gitOK(t, remote, "config", "lfs.storage", "lfs")
	alt := filepath.Join(p.dir, "global-storage")
	gitOK(t, p.Root, "config", "--global", "lfs.storage", alt)
	const data = "new media\n"
	write(t, filepath.Join(p.Root, "art.bin"), data, 0644)
	p.step(13, "Update media", "art.bin")
	plan := p.preview()
	if _, err := os.Stat(alt); !os.IsNotExist(err) {
		t.Fatal("preview populated alternate storage")
	}
	e, err := Export(p.ExportSpec, plan.ID)
	must(t, err)
	if _, err := os.Stat(mediaPath(p.repo.CommonDir, data)); !os.IsNotExist(err) {
		t.Fatal("export wrote to the wrong cache")
	}
	pub := publication(t, e, "review")
	_, err = Publish(e, pub.Remote, pub.Branch, pub.ID)
	must(t, err)
	for _, content := range []string{"base media\n", data} {
		if string(read(t, mediaPath(remote, content))) != content {
			t.Fatal("missing media")
		}
	}
	p.preserved()
}

func TestLFSDeliveryRejectsStorageDrift(t *testing.T) {
	p := lfsProject(t)
	gitOK(t, p.Root, "config", "--global", "lfs.storage", filepath.Join(p.Root, "media"))
	if _, err := PreviewExport(p.ExportSpec); err == nil {
		t.Error("accepted a cache in the live checkout")
	}
	gitOK(t, p.Root, "config", "--global", "--unset", "lfs.storage")
	plan := p.preview()
	alt := filepath.Join(p.dir, "unreviewed")
	_, err := ExportChecked(p.ExportSpec, plan.ID, func() error {
		gitOK(t, p.Root, "config", "lfs.storage", alt)
		return nil
	})
	if err == nil {
		t.Fatal("accepted a late storage change")
	}
	if _, err := os.Stat(alt); !os.IsNotExist(err) {
		t.Fatal("copied media to unreviewed storage")
	}
	p.absent()
	p.preserved()
}

func TestLFSDeliveryRejectsEffectiveTransforms(t *testing.T) {
	p := lfsProject(t)
	p.remote("origin")
	e := p.export()
	p.Branch = "review/other"
	p.Destination = filepath.Join(p.dir, "other")
	for _, key := range []string{"filter.lfs.process", "filter.lfs.clean", "filter.lfs.smudge",
		"lfs.extension.demo.clean", "lfs.extension.demo.smudge"} {
		t.Run(key, func(t *testing.T) {
			gitOK(t, p.Root, "config", "--global", key, "touch \"$HOME/unsupported\"")
			defer gitOK(t, p.Root, "config", "--global", "--unset", key)
			if strings.HasPrefix(key, "filter.") {
				// A valid local override is still the effective setting.
				p.preview()
				stock := gitOK(t, p.Root, "config", "--local", "--get", key)
				gitOK(t, p.Root, "config", "--local", "--unset", key)
				defer gitOK(t, p.Root, "config", "--local", key, stock)
			}
			if _, err := PreviewExport(p.ExportSpec); err == nil {
				t.Error("offered to export with an unsupported global transform")
			}
			if _, err := PreviewPublish(e, "origin", "review"); err == nil {
				t.Error("offered to publish with an unsupported global transform")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(p.dir, "unsupported")); !os.IsNotExist(err) {
		t.Fatal("preview invoked a custom filter")
	}
	p.absent()
	p.preserved()
}

func TestLFSDeliveryChecksEmptyFileFilters(t *testing.T) {
	p := configuredFixture(t, "sha1", func(root string) {
		write(t, filepath.Join(root, ".gitattributes"), "*.bin filter=lfs -text\n", 0644)
		write(t, filepath.Join(root, "empty.bin"), "", 0644)
	})
	gitOK(t, p.Root, "config", "--global", "filter.lfs.process", "touch \"$HOME/unsupported\"")
	if plan, err := PreviewExport(p.ExportSpec); err == nil {
		_, err := Export(p.ExportSpec, plan.ID)
		t.Error("accepted a custom LFS process for an empty blob", err)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "unsupported")); !os.IsNotExist(err) {
		t.Fatal("ran a custom filter")
	}
	p.absent()
	p.preserved()
}

func TestLFSCheckBeforePublicationWrites(t *testing.T) {
	for _, tc := range []struct {
		name        string
		corrupt     bool
		afterUpload bool
	}{
		{name: "ignored config"},
		{name: "corrupt media", corrupt: true},
		{name: "ignored config after upload", afterUpload: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := lfsProject(t)
			remote := p.remote("origin")
			other := p.remote("other")
			e := p.export()
			plan := publication(t, e, "review")
			checked := false
			_, err := PublishChecked(e, plan.Remote, plan.Branch, plan.ID, func() error {
				if checked == tc.afterUpload {
					if tc.corrupt {
						write(t, mediaPath(p.repo.CommonDir, "base media\n"), "bad! media\n", 0644)
					} else {
						write(t, filepath.Join(e.Destination, ".lfsconfig"), "[lfs]\nurl = file://"+other+"\n", 0644)
					}
				}
				checked = true
				return nil
			})
			if err == nil || errors.Is(err, ErrPublishUncertain) != tc.afterUpload {
				t.Errorf("unexpected publication outcome: %v", err)
			}
			for _, dir := range []string{remote, other} {
				if gitOK(t, dir, "for-each-ref") != "" {
					t.Error("sent an unapproved ref")
				}
				wantMedia := dir == remote && tc.afterUpload
				_, err := os.Stat(mediaPath(dir, "base media\n"))
				if wantMedia && err != nil || !wantMedia && !os.IsNotExist(err) {
					t.Errorf("unexpected media at %s: %v", filepath.Base(dir), err)
				}
			}
			p.preserved()
		})
	}
}

func TestLFSConfigCheckedForHistoricalHookUploads(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	const content = "historical media\n"
	p := configuredFixture(t, "sha1", func(root string) {
		gitOK(t, root, "lfs", "install", "--local")
		write(t, filepath.Join(root, ".gitignore"), ".lfsconfig\n", 0644)
		write(t, filepath.Join(root, ".gitattributes"), "*.bin filter=lfs -text\n", 0644)
		write(t, filepath.Join(root, "old.bin"), content, 0644)
		gitOK(t, root, "add", ".gitattributes", "old.bin")
		gitOK(t, root, "commit", "--quiet", "-m", "Before the imported base")
		must(t, os.Remove(filepath.Join(root, "old.bin")))
	})
	remote := p.remote("origin")
	other := p.remote("other")
	e := p.export()
	plan := publication(t, e, "review")
	if len(plan.LFS) != 0 {
		t.Fatal("expected no objects in the imported base or approved steps")
	}
	if !plan.PrePushMayUploadHistory {
		t.Fatal("missing warning about possible pre-push uploads from older history")
	}
	changed := plan
	changed.PrePushMayUploadHistory = false
	if changed.Identifies(e) {
		t.Fatal("approval did not bind the warning")
	}
	_, err := PublishChecked(e, plan.Remote, plan.Branch, plan.ID, func() error {
		write(t, filepath.Join(e.Destination, ".lfsconfig"), "[lfs]\nurl = file://"+other+"\n", 0644)
		return nil
	})
	if err == nil || errors.Is(err, ErrPublishUncertain) {
		t.Error("expected refusal before the pre-push hook", err)
	}
	if _, err := PreviewPublish(e, "origin", "another"); err == nil {
		t.Error("preview accepted an ignored .lfsconfig")
	}
	if _, err := os.Stat(mediaPath(other, content)); !os.IsNotExist(err) {
		t.Error("the pre-push hook sent historical media to the unreviewed endpoint")
	}
	if gitOK(t, remote, "for-each-ref") != "" {
		t.Error("sent an unapproved ref")
	}
	p.preserved()
}

func TestLFSExportChecksOrdinaryMedia(t *testing.T) {
	for _, phase := range []string{"before checkout", "post-checkout", "post-checkout-base", "post-commit", "reference-transaction", "recovery"} {
		t.Run(phase, func(t *testing.T) {
			p := lfsProject(t)
			remote := p.remote("origin")
			const update = "new media\n"
			write(t, filepath.Join(p.Root, "art.bin"), update, 0644)
			p.step(13, "Update media", "art.bin")
			data := "base media\n"
			if phase == "post-checkout" {
				data = update
			}
			if phase == "post-checkout" || phase == "before checkout" {
				// A local export must not silently fetch an object
				// removed by a hook even when a server could supply it.
				write(t, mediaPath(remote, data), data, 0644)
			}
			name := mediaPath(p.repo.CommonDir, data)
			switch phase {
			case "reference-transaction":
				p.hook(phase, fmt.Sprintf("if test \"$1\" = committed && grep -q 'refs/heads/review/auth'; then rm -f '%s'; fi", name))
			case "post-checkout-base":
				p.hook("post-checkout", fmt.Sprintf("rm -f '%s'", name))
			case "post-checkout", "post-commit":
				p.hook(phase, fmt.Sprintf("rm -f '%s'", name))
			}
			plan := p.preview()
			checks := 0
			e, err := ExportChecked(p.ExportSpec, plan.ID, func() error {
				checks++
				if phase == "before checkout" && checks == 2 {
					return os.Remove(name)
				}
				return nil
			})
			switch phase {
			case "recovery":
				must(t, err)
				must(t, PinExport(e, p.Store))
				must(t, os.Remove(name))
				must(t, InspectExport(e))
				must(t, p.repo.Verify(e.Commit))
			case "reference-transaction":
				if !errors.Is(err, ErrExportUncertain) {
					t.Fatal("expected an unconfirmed branch after the ref transaction", err)
				}
			default:
				if err == nil || errors.Is(err, ErrExportUncertain) {
					t.Error("expected refusal before branch attachment", err)
				}
				if got := gitOK(t, p.Root, "for-each-ref", "refs/heads/"+p.Branch); got != "" {
					t.Error("attached a branch with missing media")
				}
			}
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Error("unexpectedly restored a removed object")
			}
			if phase == "recovery" || phase == "reference-transaction" {
				if _, err := InspectPlannedExport(plan); err == nil {
					t.Error("offered to adopt a branch missing reviewed media")
				}
				write(t, name, data, 0600)
				adopt, err := InspectPlannedExport(plan)
				must(t, err)
				if adopt.Commit != e.Commit {
					t.Fatal("incorrect adoption after media restoration")
				}
			}
			p.preserved()
		})
	}
}
