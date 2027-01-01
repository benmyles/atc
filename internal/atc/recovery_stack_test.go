package atc

import (
	"path/filepath"
	"testing"
)

func TestRecoveryRequiresExactReplayIntegration(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Base", 1)
	d.start("Top", 2)
	d.commit("Base", "auth", "base\n")
	d.commit("Top", "other", "top\n")
	check := func(action string, mutations map[string]string, args ...string) {
		t.Helper()
		cmd := append([]string{action}, args...)
		plan := d.ok(append(cmd, "--preview")...)
		d.crash("history-pinned", append(cmd, "--apply", plan["plan"].(string), "--request-id", action)...)
		prepared := d.prepared()
		// Both integrations have the same complete tree. Only one includes
		// the new child checkpoint as part of the reviewed ancestry.
		store := filepath.Join(d.state, "objects.git")
		if prepared.Integration == prepared.Plan.Integration ||
			d.git("--git-dir", store, "diff", "--name-only", prepared.Plan.Integration, prepared.Integration) != "" {
			t.Fatal("fixture needs distinct commits with identical trees")
		}
		mutations["old-integration"] = `intent=json_set(intent,'$.new_integration',json_extract(intent,'$.plan.integration'))`
		before := d.git("--git-dir", store, "count-objects", "-v")
		d.damagedJournal(action, mutations)
		if got := d.apply("recover"); got["integration"] != prepared.Integration {
			t.Fatal("published the wrong integration", got)
		}
		if before != d.git("--git-dir", store, "count-objects", "-v") {
			t.Fatal("journal inspection retained new candidate objects")
		}
	}

	check("depends", map[string]string{
		"wrong-old-parent": `intent=json_set(intent,'$.plan.source',json_extract(intent,'$.new_tip'))`,
		"wrong-paths":      `intent=json_set(intent,'$.plan.paths[0]','auth','$.checkpoint.paths[0]','auth')`,
	}, "2", "1")
	d.commit("Base", "auth", "base update\n")
	check("restack", map[string]string{
		"wrong-paths": `intent=json_set(intent,'$.plan.branch[0].paths[0]','auth','$.checkpoints[0].paths[0]','auth')`,
	}, "1")
	d.assertGen(5)
}

func TestRecoveryChecksFrozenParentMembership(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Root", 1)
	d.start("Parent", 2)
	d.start("Child", 3)
	first := d.commit("Root", "auth", "one\n")
	d.apply("depends", "2", "1")
	d.commit("Parent", "other", "two\n")
	d.apply("depends", "3", "2")
	d.commit("Child", "dashboard", "three\n")
	d.commit("Parent", "other", "two changed\n")
	d.commit("Root", "auth", "one changed\n")
	plan := d.ok("depends", "3", "2", "--preview")
	d.crash("history-pinned", "depends", "3", "2", "--apply", plan["plan"].(string), "--request-id", "intermediate")
	// Even matching metadata in the plan and candidate must agree with
	// the exact parent checkpoint, whose root revision is now historical.
	d.damagedJournal("intermediate", map[string]string{
		"lost-root": `intent=json_remove(intent,'$.plan.pinned_ancestors."1"','$.checkpoint.members."1"')`,
	})
	d.apply("recover")
	cp := obj(d.ok("show", "3.2")["checkpoint"])
	if obj(cp["members"])["1"] != first["commit"] {
		t.Fatal("replayed child lost the frozen root")
	}
	d.assertGen(8)
}
