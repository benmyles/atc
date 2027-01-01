package atc

import (
	"strings"
	"testing"
)

func TestPendingParentReviewAllowsChildEdits(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Parent", 1)
	d.start("Child", 2)
	d.commit("Parent", "auth", "first\n")
	d.commit("Child", "other", "work\n")
	d.apply("depends", "2", "1")
	advice := func() string {
		t.Helper()
		view := obj(list(d.ok("--as", "Child", "status", "--mine")["tasks"])[0])
		if view["ready_for_review"] != false {
			t.Fatal("child advertised as ready before parent review", view)
		}
		return view["next"].(string)
	}
	hint := advice()
	for _, phrase := range []string{"atc --as Child explain 1", "claim", "edit", "checkpoint"} {
		if !strings.Contains(hint, phrase) {
			t.Errorf("pending parent review did not explain %q: %s", phrase, hint)
		}
	}
	d.commit("Child", "other", "more work\n")
	d.commit("Parent", "auth", "newer\n")
	if hint := advice(); !strings.Contains(hint, "atc depends 2 1 --preview") || strings.Contains(hint, "claim") {
		t.Fatal("advanced parent must block editing", hint)
	}
	d.expect(coordination, "--as", "Child", "claim", "other")
	d.apply("depends", "2", "1")
	d.commit("Child", "other", "after restack\n")
}
