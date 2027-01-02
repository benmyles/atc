package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func (p *project) remote(name string) string {
	p.t.Helper()
	dir := filepath.Join(p.dir, name+".git")
	gitOK(p.t, p.dir, "init", "--bare", "--template=", "-q", dir)
	gitOK(p.t, p.Root, "remote", "add", name, dir)
	return dir
}

func publication(t *testing.T, e Exported, branch string) PublishPlan {
	t.Helper()
	plan, err := PreviewPublish(e, "origin", branch)
	must(t, err)
	return plan
}

func TestPublishProtectsLocalRefs(t *testing.T) {
	for _, mapping := range []string{"+refs/heads/review:refs/heads/main", "+refs/*:refs/*", "symbolic"} {
		t.Run(mapping, func(t *testing.T) {
			p := fixture(t)
			origin := p.remote("origin")
			e := p.export()
			plan := publication(t, e, "review")
			tracking := "refs/remotes/origin/review"
			if mapping == "symbolic" {
				gitOK(t, p.Root, "symbolic-ref", tracking, "refs/heads/main")
			} else {
				gitOK(t, p.Root, "config", "remote.origin.fetch", mapping)
			}
			if _, err := PreviewPublish(e, "origin", "review"); err == nil || !strings.Contains(err.Error(), "tracking") {
				t.Error("offered a push that can move the live branch", err)
			}
			if _, err := Publish(e, plan.Remote, plan.Branch, plan.ID); err == nil || errors.Is(err, ErrPublishUncertain) {
				t.Error("expected refusal before transport", err)
			}
			if got := gitOK(t, origin, "for-each-ref"); got != "" {
				t.Error("unexpected push", got)
			}
			p.preserved()
			if mapping == "symbolic" {
				gitOK(t, p.Root, "symbolic-ref", "--delete", tracking)
			}
			gitOK(t, p.Root, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
			gitOK(t, p.Root, "config", "--add", "remote.origin.fetch", "refs/heads/unrelated:refs/heads/main")
			fresh := publication(t, e, "review")
			_, err := Publish(e, fresh.Remote, fresh.Branch, fresh.ID)
			must(t, err)
			if got := gitOK(t, p.Root, "rev-parse", tracking); got != e.Commit {
				t.Fatal("wrong tracking ref", got)
			}
			p.preserved()
		})
	}
}

func TestPublishRejectsRemoteBranchAliases(t *testing.T) {
	for _, unborn := range []bool{false, true} {
		t.Run(fmt.Sprintf("unborn=%t", unborn), func(t *testing.T) {
			p := lfsProject(t)
			origin := p.remote("origin")
			e := p.export()
			if !unborn {
				gitOK(t, origin, "fetch", "--quiet", p.Root, "main:refs/heads/other")
			}
			before := gitOK(t, origin, "for-each-ref")
			plan := publication(t, e, "review")
			alias := func() {
				gitOK(t, origin, "symbolic-ref", "refs/heads/review", "refs/heads/other")
			}
			_, err := PublishChecked(e, plan.Remote, plan.Branch, plan.ID, func() error {
				alias()
				return nil
			})
			if err == nil || errors.Is(err, ErrPublishUncertain) {
				t.Error("expected refusal before transport", err)
			}
			if _, err := PreviewPublish(e, "origin", "review"); err == nil {
				t.Error("offered to publish through an alias")
			}
			if _, err := InspectPublication(e, plan); err == nil {
				t.Error("interpreted an alias as a confirmed target")
			}
			if _, err := os.Stat(mediaPath(origin, "base media\n")); !os.IsNotExist(err) {
				t.Error("sent media before rejecting a remote alias")
			}
			gitOK(t, origin, "symbolic-ref", "--delete", "refs/heads/review")
			if got := gitOK(t, origin, "for-each-ref"); got != before {
				t.Error("updated another branch", got)
			}
			p.preserved()
		})
	}
}

func TestPublishExactCandidateOnly(t *testing.T) {
	p := fixture(t)
	remote := p.remote("origin")
	gitOK(t, p.Root, "config", "push.followTags", "true")
	gitOK(t, p.Root, "config", "remote.origin.push", "refs/heads/*:refs/heads/*")
	e := p.export()
	gitOK(t, p.Root, "tag", "-a", "excluded-tag", "-m", "excluded", e.Commit)
	marker := filepath.Join(p.dir, "push-marker")
	p.hook("pre-push", fmt.Sprintf("echo started >>'%s'", marker))
	plan := publication(t, e, "public/approved")
	if plan.Commit != e.Commit || plan.Expected != "" || plan.ID == "" || plan.ID == e.PlanID {
		t.Fatalf("wrong publication plan %+v", plan)
	}
	if state, err := InspectPublication(e, plan); err != nil || state != "unchanged" {
		t.Fatalf("unexpected remote state %q %v", state, err)
	}
	if _, err := Publish(e, "origin", plan.Branch, e.PlanID); err == nil {
		t.Fatal("export approval authorized publication")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) || gitOK(t, remote, "for-each-ref") != "" {
		t.Fatal("preview or mismatched approval ran a push")
	}
	result, err := Publish(e, "origin", plan.Branch, plan.ID)
	must(t, err)
	if result.Commit != e.Commit || gitOK(t, remote, "for-each-ref", "--format=%(refname) %(objectname)") !=
		"refs/heads/public/approved "+e.Commit {
		t.Fatal("unexpected remote refs")
	}
	if _, err = git(remote).read("cat-file", "-e", p.Steps[0].Tip); err == nil {
		t.Fatal("private task commit appeared in remote")
	}
	if state, err := InspectPublication(e, plan); err != nil || state != "applied" {
		t.Fatalf("unexpected remote state %q %v", state, err)
	}
	if _, err = Publish(e, "origin", plan.Branch, plan.ID); err == nil {
		t.Fatal("replayed publication")
	}
	if string(read(t, marker)) != "started\n" {
		t.Fatal("pre-push hook did not run exactly once")
	}
	// A known ancestor can be updated through a separate exact lease.
	gitOK(t, remote, "update-ref", "refs/heads/landing", p.Base)
	landing := publication(t, e, "landing")
	if landing.Expected != p.Base {
		t.Fatal("missing pinned target")
	}
	_, err = Publish(e, "origin", "landing", landing.ID)
	must(t, err)
	if gitOK(t, remote, "rev-parse", "refs/heads/landing") != e.Commit {
		t.Fatal("did not advance landing")
	}
	p.preserved()
}

func TestPublishRejectsChangedTargetOrSource(t *testing.T) {
	p := fixture(t)
	remote := p.remote("origin")
	other := p.remote("other")
	gitOK(t, p.Root, "push", "--quiet", "origin", p.Base+":refs/heads/seed")
	e := p.export()
	plan := publication(t, e, "review")
	refuse := func(why string) {
		t.Helper()
		if _, err := Publish(e, plan.Remote, plan.Branch, plan.ID); err == nil || errors.Is(err, ErrPublishUncertain) {
			t.Fatalf("should have rejected %s before sending anything: %v", why, err)
		}
	}
	gitOK(t, p.Root, "remote", "set-url", "origin", other)
	refuse("different endpoint")
	if gitOK(t, other, "for-each-ref") != "" {
		t.Fatal("pushed to replacement endpoint")
	}
	gitOK(t, p.Root, "remote", "set-url", "origin", remote)
	gitOK(t, remote, "update-ref", "refs/heads/review", p.Base)
	refuse("changed remote branch")
	if state, err := InspectPublication(e, plan); err != nil || state != "diverged" {
		t.Fatalf("expected diverged remote %q %v", state, err)
	}
	plan = publication(t, e, "review")
	write(t, filepath.Join(p.Destination, "editable"), "external change", 0644)
	refuse("dirty review checkout")
	write(t, filepath.Join(p.Destination, "editable"), "one\n", 0644)
	gitOK(t, p.Destination, "commit", "--quiet", "--allow-empty", "-m", "Other public candidate")
	refuse("moved review branch")
	if gitOK(t, remote, "rev-parse", "review") != p.Base {
		t.Fatal("remote target changed")
	}
	p.preserved()
}

func TestPublishRejectsNonFastForward(t *testing.T) {
	p := fixture(t)
	remote := p.remote("origin")
	sibling := gitOK(t, p.Root, "commit-tree", "HEAD^{tree}", "-p", p.Base, "-m", "Parallel")
	gitOK(t, p.Root, "push", "--quiet", "origin", sibling+":refs/heads/main")
	e := p.export()
	if _, err := PreviewPublish(e, "origin", "main"); err == nil {
		t.Fatal("offered to replace unrelated history")
	}
	if gitOK(t, remote, "rev-parse", "main") != sibling {
		t.Fatal("remote commit changed")
	}
	p.preserved()
}

func TestPrePushRaceFailsClosed(t *testing.T) {
	p := fixture(t)
	remote := p.remote("origin")
	gitOK(t, p.Root, "push", "--quiet", "origin", p.Base+":refs/heads/seed")
	e := p.export()
	// Git has already advertised an absent branch. A competing writer creates it
	// between the advertisement and the server's ref transaction.
	p.hook("pre-push", fmt.Sprintf("git --git-dir='%s' update-ref refs/heads/review %s", remote, p.Base))
	plan := publication(t, e, "review")
	if _, err := Publish(e, "origin", plan.Branch, plan.ID); !errors.Is(err, ErrPublishUncertain) {
		t.Fatalf("expected an ambiguous transport error, got %v", err)
	}
	if got := gitOK(t, remote, "rev-parse", "refs/heads/review"); got != p.Base {
		t.Fatalf("competing update was lost %q", got)
	}
	p.preserved()
}

func TestLostPushReplyIsNeverRetried(t *testing.T) {
	p := fixture(t)
	remote := p.remote("origin")
	e := p.export()
	plan := publication(t, e, "review")
	original, err := exec.LookPath("git")
	must(t, err)
	bin := filepath.Join(p.dir, "bin")
	marker := filepath.Join(p.dir, "attempts")
	write(t, filepath.Join(bin, "git"), fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = push ]; then
        echo push >>'%[1]s'
        '%[2]s' "$@" || exit 3
        exit 2
    fi
done
exec '%[2]s' "$@"
`, marker, original), 0755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if _, err = Publish(e, "origin", "review", plan.ID); !errors.Is(err, ErrPublishUncertain) {
		t.Fatalf("expected lost reply, got %v", err)
	}
	if tip := gitOK(t, remote, "rev-parse", "refs/heads/review"); tip != e.Commit {
		t.Fatal("lost reply should follow server acceptance")
	}
	if state, err := InspectPublication(e, plan); err != nil || state != "applied" {
		t.Fatalf("cannot reconcile lost reply %q %v", state, err)
	}
	if string(read(t, marker)) != "push\n" {
		t.Fatal("unexpected retry")
	}
	p.preserved()
}

func TestAmbiguousRemoteAndSecretRedaction(t *testing.T) {
	p := fixture(t)
	origin := p.remote("origin")
	other := p.remote("other")
	e := p.export()
	for _, name := range []string{"--mirror", other, "https://invalid.example/secret", "missing", "."} {
		if _, err := PreviewPublish(e, name, "safe"); err == nil {
			t.Fatalf("accepted raw or missing remote %q", name)
		}
	}
	const secret = "private-config-marker"
	gitOK(t, p.Root, "config", "atctest.marker", secret)
	plan := publication(t, e, "safe")
	raw, err := json.Marshal(plan)
	must(t, err)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), origin) {
		t.Fatal("published raw Git config in preview")
	}
	gitOK(t, p.Root, "config", "push.pushOption", "open-a-merge-request")
	if _, err = PreviewPublish(e, "origin", "safe"); err == nil {
		t.Fatal("accepted an extra server action")
	}
	gitOK(t, p.Root, "config", "--unset", "push.pushOption")
	gitOK(t, p.Root, "config", "remote.origin.mirror", "true")
	if _, err = PreviewPublish(e, "origin", "safe"); err == nil {
		t.Fatal("accepted mirroring remote")
	}
	gitOK(t, p.Root, "config", "--unset", "remote.origin.mirror")
	gitOK(t, p.Root, "remote", "set-url", "--push", "--add", "origin", other)
	if _, err = PreviewPublish(e, "origin", "safe"); err == nil {
		t.Fatal("accepted different push target")
	}
}

func TestPublishRejectsReplacedBareDirectory(t *testing.T) {
	p := fixture(t)
	origin := p.remote("origin")
	e := p.export()
	plan := publication(t, e, "review")
	must(t, os.Rename(origin, origin+".original"))
	gitOK(t, p.dir, "init", "--bare", "-q", origin)
	if _, err := Publish(e, "origin", "review", plan.ID); err == nil || errors.Is(err, ErrPublishUncertain) {
		t.Fatalf("expected a refusal before transport, got %v", err)
	}
	if gitOK(t, origin, "for-each-ref") != "" {
		t.Fatal("sent a commit to a replacement remote")
	}
}

func TestRemotePolicyStillRuns(t *testing.T) {
	p := fixture(t)
	origin := p.remote("origin")
	write(t, filepath.Join(origin, "hooks/pre-receive"), "#!/bin/sh\necho sensitive-server-output >&2\nexit 1\n", 0755)
	e := p.export()
	plan := publication(t, e, "review")
	_, err := Publish(e, "origin", "review", plan.ID)
	if !errors.Is(err, ErrPublishUncertain) || strings.Contains(err.Error(), "sensitive-server-output") {
		t.Fatalf("expected a sanitized transport error, got %v", err)
	}
	if state, err := InspectPublication(e, plan); err != nil || state != "unchanged" {
		t.Fatalf("server rejection lost: %s %v", state, err)
	}
	if gitOK(t, origin, "for-each-ref") != "" {
		t.Fatal("unexpected ref after server rejection")
	}
	p.preserved()
}
