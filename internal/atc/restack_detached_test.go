package atc

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Removing task 1's old stack also removes the earliest occurrence of
// task 5's original commit from the task-ID ordered merge. A stale child
// on task 5's other branch can still be necessary to change that order.
func TestRestackAdviceWhenProposalDropsFormerAncestor(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i := 1; i <= 11; i++ {
		w := fmt.Sprintf("W%d", i)
		d.start(w, i)
		d.commit(w, fmt.Sprintf("file%d", i), fmt.Sprintf("first %d\n", i))
	}
	link := func(child, parent int) {
		t.Helper()
		d.apply("depends", fmt.Sprint(child), fmt.Sprint(parent))
	}
	link(3, 5)
	link(1, 3)
	link(3, 7)
	link(4, 5)
	link(6, 4)
	link(5, 8)
	link(2, 5)
	d.commit("W5", "file5", "second 5\n")
	link(4, 5)
	link(5, 11)
	link(10, 5)
	link(5, 9)
	before := d.ok("status")
	original := d.get(".git/index")
	count := func() string { return d.git("--git-dir", filepath.Join(d.state, "objects.git"), "count-objects", "-v") }
	objects := count()
	msg := d.expect(coordination, "depends", "1", "7", "--preview")
	if !strings.Contains(encode(msg), "atc depends 10 5 --preview") {
		t.Fatalf("no route through the former ancestor: %v", msg)
	}
	if count() != objects || d.ok("status")["generation"] != before["generation"] {
		t.Fatal("preview changed history")
	}
	link(10, 5)
	msg = d.expect(coordination, "depends", "1", "7", "--preview")
	if !strings.Contains(encode(msg), "atc depends 6 4 --preview") {
		t.Fatalf("missed the second affected branch: %v", msg)
	}
	link(6, 4)
	link(1, 7)
	if d.get(".git/index") != original || d.get("file5") != "second 5\n" {
		t.Fatal("disturbed the live checkout")
	}
	after := d.ok("status")
	if delta := d.git("--git-dir", filepath.Join(d.state, "objects.git"), "diff", "--name-only", before["integration"].(string), after["integration"].(string)); delta != "" {
		t.Fatal("changed integration", delta)
	}
	d.ok("check", "all", "--stack", "1", "--wait")
}

func TestRestackAdviceFollowsFormerAncestors(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Leaf", "NewBase", "Writer", "Root", "Bridge"} {
		d.start(w, i+1)
	}
	d.commit("Leaf", "dashboard", "exit 0\n# leaf\n")
	d.commit("NewBase", "other", "new base\n")
	writer := d.commit("Writer", "auth", "initial change\n")
	d.commit("Root", "remove me", "second root\n")
	d.commit("Bridge", "middle", "bridge\n")
	d.apply("depends", "5", "3")
	d.apply("depends", "1", "5")
	// Leaf still includes Writer through an old checkpoint of Bridge.
	// The current declared chain has moved to an entirely different root.
	d.apply("depends", "5", "4")
	d.apply("depends", "3", "2")
	historical := obj(d.ok("show", "1.2", "--stat")["checkpoint"])
	if obj(historical["members"])["3"] != writer["commit"] {
		t.Fatal("fixture lost old ancestry")
	}
	d.ok("--as", "Writer", "claim", "auth")
	d.put("auth", "edited change\n")
	original := d.get(".git/index")
	why := d.expect(coordination, "--as", "Writer", "checkpoint", "--preview")
	if !strings.Contains(encode(why), "atc depends 1 5 --preview") {
		t.Fatal("missing recovery for a former ancestor", why)
	}
	d.assertGen(9)
	d.apply("depends", "1", "5")
	d.apply("--as", "Writer", "checkpoint", "-m", "after refreshing leaf")
	d.assertGen(11)
	latest := obj(d.ok("show", "1.3", "--stat")["checkpoint"])
	if obj(latest["members"])["3"] != nil || obj(latest["members"])["4"] == nil ||
		encode(historical) != encode(d.ok("show", "1.2", "--stat")["checkpoint"]) || original != d.get(".git/index") ||
		d.get("auth") != "edited change\n" {
		t.Fatal("new membership, immutable history or live state changed unexpectedly")
	}
	d.ok("check", "all", "--workspace", "--final")
}
