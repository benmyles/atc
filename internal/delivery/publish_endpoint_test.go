package delivery

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalPublicationBindsActualDirectory(t *testing.T) {
	p := fixture(t)
	origin := p.remote("origin")
	e := p.export()
	nested := filepath.Join(p.dir, "nested")
	must(t, os.MkdirAll(filepath.Join(nested, "child"), 0700))
	link := filepath.Join(p.dir, "link")
	must(t, os.Symlink(filepath.Join(nested, "child"), link))
	// Git opens each spelling as a local path. Lexical cleaning or
	// dropping the URL query or fragment would identify origin instead.
	for _, path := range []string{filepath.Join(nested, "origin.git"), origin + "?other", origin + "#other"} {
		gitOK(t, p.dir, "init", "--bare", "--template=", "-q", path)
		gitOK(t, path, "fetch", "--quiet", p.Root, p.Base+":refs/heads/marker")
	}
	for _, endpoint := range []string{
		link + "/../origin.git",
		"file://" + link + "/../origin.git",
		"file://" + origin + "?other",
		"file://" + origin + "#other",
	} {
		gitOK(t, p.Root, "remote", "set-url", "origin", endpoint)
		if got := gitOK(t, e.Destination, "ls-remote", "--refs", "origin", "refs/heads/marker"); got != p.Base+"\trefs/heads/marker" {
			t.Errorf("fixture did not reach the alternate directory at %q", endpoint)
		}
		if _, err := PreviewPublish(e, "origin", "review"); err == nil {
			t.Errorf("accepted ambiguous local endpoint %q", endpoint)
		}
	}
	gitOK(t, p.Root, "remote", "set-url", "origin", "file://"+origin)
	plan := publication(t, e, "review")
	_, err := Publish(e, plan.Remote, plan.Branch, plan.ID)
	must(t, err)
	if got := gitOK(t, origin, "rev-parse", "review"); got != e.Commit {
		t.Fatal("canonical local URL did not reach the intended directory")
	}
	p.preserved()
}

func TestLocalPublicationRejectsReplacedMetadata(t *testing.T) {
	p := fixture(t)
	remote := filepath.Join(p.dir, "server")
	init := func() {
		gitOK(t, p.dir, "init", "--template=", "--quiet", "--initial-branch=main", remote)
	}
	init()
	gitOK(t, p.Root, "remote", "add", "origin", remote)
	e := p.export()
	plan := publication(t, e, "review")
	if plan.RemoteWorktreeIdentity == "" {
		t.Fatal("non-bare remote identity is missing")
	}
	legacy := plan
	legacy.ID, legacy.RemoteWorktreeIdentity = "", ""
	legacy.ID = fingerprint(legacy)
	if got, err := InspectPublication(e, legacy); err != nil || got != "unchanged" {
		t.Fatal("could not inspect earlier publication journal", got, err)
	}
	must(t, os.Rename(filepath.Join(remote, ".git"), filepath.Join(p.dir, "original.git")))
	init()
	if _, err := InspectPublication(e, plan); err == nil {
		t.Error("recovery inspected a replacement remote")
	}
	if _, err := Publish(e, "origin", plan.Branch, plan.ID); err == nil || errors.Is(err, ErrPublishUncertain) {
		t.Error("expected refusal before transport", err)
	}
	if got := gitOK(t, remote, "for-each-ref"); got != "" {
		t.Fatal("sent a commit to a replacement remote")
	}
	fresh := publication(t, e, plan.Branch)
	_, err := Publish(e, fresh.Remote, fresh.Branch, fresh.ID)
	must(t, err)
	if got := gitOK(t, remote, "rev-parse", fresh.Branch); got != e.Commit {
		t.Fatal("fresh approval failed to reach the new repository")
	}
	p.preserved()
}

func TestLocalPublicationRejectsImplicitSuffix(t *testing.T) {
	p := fixture(t)
	p.remote("origin")
	path := filepath.Join(p.dir, "origin")
	must(t, os.Mkdir(path, 0700))
	gitOK(t, p.Root, "remote", "set-url", "origin", path)
	e := p.export()
	if _, err := PreviewPublish(e, "origin", "review"); err == nil {
		t.Fatal("accepted a non-repository that Git resolves to another directory")
	}
	p.preserved()
}

func TestPublishRejectsReplacedLocalLFSEndpoint(t *testing.T) {
	p := lfsProject(t)
	origin := p.remote("origin")
	media := p.remote("media")
	gitOK(t, p.Root, "config", "lfs.pushurl", "file://"+media)
	gitOK(t, p.Root, "config", "lfs.url", "file://"+origin)
	e := p.export()
	plan := publication(t, e, "review")
	must(t, os.Rename(media, media+".original"))
	gitOK(t, p.dir, "init", "--bare", "-q", "--template=", media)
	if _, err := Publish(e, "origin", plan.Branch, plan.ID); err == nil || errors.Is(err, ErrPublishUncertain) {
		t.Error("expected a refusal before transport", err)
	}
	if _, err := os.Stat(mediaPath(media, "base media\n")); !os.IsNotExist(err) {
		t.Error("sent a payload to a replacement LFS endpoint")
	}
	if got := gitOK(t, origin, "for-each-ref"); got != "" {
		t.Error("sent a commit after LFS endpoint replacement", got)
	}
	fresh := publication(t, e, "review")
	if fresh.LocalLFSEndpointDigest == "" || fresh.LocalLFSEndpointDigest == plan.LocalLFSEndpointDigest {
		t.Fatal("approval did not identify the replacement")
	}
	data, err := json.Marshal(fresh)
	must(t, err)
	if strings.Contains(string(data), p.dir) {
		t.Fatal("exposed a local endpoint")
	}
	_, err = Publish(e, fresh.Remote, fresh.Branch, fresh.ID)
	must(t, err)
	if string(read(t, mediaPath(media, "base media\n"))) != "base media\n" {
		t.Fatal("fresh approval did not reach the reviewed LFS server")
	}
	p.preserved()
}

func TestPublishChecksVersionedLFSEndpointBeforeEachWrite(t *testing.T) {
	for _, when := range []string{"before", "after"} {
		t.Run(when, func(t *testing.T) {
			p := lfsProject(t)
			origin := p.remote("origin")
			media := p.remote("media")
			write(t, filepath.Join(p.Root, ".lfsconfig"), "[remote \"origin\"]\n lfsurl = file://"+media+"\n", 0644)
			p.step(13, "Configure LFS endpoint", ".lfsconfig")
			e := p.export()
			plan := publication(t, e, "review")
			after := when == "after"
			checked := false
			_, err := PublishChecked(e, plan.Remote, plan.Branch, plan.ID, func() error {
				if checked == after {
					must(t, os.Rename(media, media+".old"))
					gitOK(t, p.dir, "init", "--bare", "-q", "--template=", media)
				}
				checked = true
				return nil
			})
			if err == nil || errors.Is(err, ErrPublishUncertain) != after {
				t.Error("unexpected publication outcome", err)
			}
			if got := gitOK(t, origin, "for-each-ref"); got != "" {
				t.Fatal("updated the remote after LFS endpoint drift", got)
			}
			for _, dir := range []string{origin, media, media + ".old"} {
				_, err := os.Stat(mediaPath(dir, "base media\n"))
				want := after && dir == media+".old"
				if want && err != nil || !want && !os.IsNotExist(err) {
					t.Error("unexpected media at", dir, err)
				}
			}
			p.preserved()
		})
	}
}

func TestPublishRequiresUnambiguousLocalLFSPaths(t *testing.T) {
	p := lfsProject(t)
	origin := p.remote("origin")
	e := p.export()
	for _, suffix := range []string{"#other", "?other", "%23other"} {
		path := origin + suffix
		gitOK(t, p.dir, "init", "--bare", "-q", "--template=", path)
		gitOK(t, p.Root, "remote", "set-url", "origin", path)
		if _, err := PreviewPublish(e, "origin", "review"); err == nil || !strings.Contains(err.Error(), "file://") {
			t.Error("approved a raw path that Git LFS interprets as a URL", err)
		}
	}
	dest := url.URL{Scheme: "file", Path: origin + "#other"}
	gitOK(t, p.Root, "remote", "set-url", "origin", dest.String())
	plan := publication(t, e, "review")
	_, err := Publish(e, plan.Remote, plan.Branch, plan.ID)
	must(t, err)
	if gitOK(t, dest.Path, "rev-parse", "review") != e.Commit || string(read(t, mediaPath(dest.Path, "base media\n"))) != "base media\n" {
		t.Fatal("Git and Git LFS did not agree on the escaped path")
	}
	if _, err := os.Stat(mediaPath(origin, "base media\n")); !os.IsNotExist(err) {
		t.Fatal("uploaded to the wrong directory")
	}
	p.preserved()
}
