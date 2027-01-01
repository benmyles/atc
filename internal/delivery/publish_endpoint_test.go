package delivery

import (
	"errors"
	"os"
	"path/filepath"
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
