package atc

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRestackedParentWithOlderChildGuidance(t *testing.T) {
	for _, name := range []string{"edit", "revert"} {
		t.Run(name, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("Lower", 1)
			d.start("Upper", 2)
			d.start("Base", 3)
			d.commit("Lower", "auth", "first pass\n")
			d.commit("Upper", "dashboard", "exit 0\n# upper\n")
			d.commit("Base", "other", "base task change\n")
			d.apply("depends", "2", "1")
			d.apply("depends", "1", "3")
			d.ok("--as", "Lower", "claim", "auth", "separate")
			d.put("separate", "unrelated addition\n")
			// An older child alone must not block a disjoint save.
			d.apply("--as", "Lower", "checkpoint", "separate", "-m", "unrelated")
			text := "second pass\n"
			if name == "revert" {
				text = "old\n"
			}
			d.put("auth", text)
			count := func() string {
				return d.git("--git-dir", filepath.Join(d.state, "objects.git"), "count-objects", "-v")
			}
			before := count()
			index := d.get(".git/index")
			blocked := func(args ...string) {
				t.Helper()
				r := d.invoke(nil, append([]string{"--as", "Lower", "checkpoint", "auth"}, args...)...)
				if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "atc depends 2 1 --preview") {
					t.Errorf("missing actionable restack in %v: %d %v %s", args, r.code, r.err, r.output)
				}
			}
			blocked("--preview")
			if count() != before {
				t.Fatal("preview retained unapproved objects")
			}
			blocked("-m", "will not compose")
			state := d.ok("status")
			if state["pending"] != "" || state["generation"] != float64(6) || obj(state["claims"])["auth"] == nil {
				t.Fatal("lost claim or leaked intent", state)
			}
			d.apply("depends", "2", "1")
			d.apply("--as", "Lower", "checkpoint", "auth", "-m", "approved after restack")
			d.apply("depends", "2", "1")
			d.ok("check", "all", "--stack", "2", "--wait")
			d.assertGen(9)
			if index != d.get(".git/index") || d.get("auth") != text || d.get("separate") != "unrelated addition\n" {
				t.Fatal("restack changed live files")
			}
			if patch := d.ok("diff", "--task", "2")["diff"].(string); strings.Contains(patch, "auth") || !strings.Contains(patch, "dashboard") {
				t.Fatal(patch)
			}
		})
	}
}

func TestSiblingRestacksRequireOldestProjectionFirst(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"First", "Second", "Parent", "Base"} {
		d.start(w, i+1)
	}
	d.commit("First", "dashboard", "exit 0\n# first\n")
	d.commit("Second", "other", "second\n")
	d.commit("Parent", "auth", "parent before\n")
	d.commit("Base", "remove me", "base\n")
	d.apply("depends", "1", "3")
	d.apply("depends", "2", "3")
	d.apply("depends", "3", "4")
	d.apply("depends", "2", "3")
	d.commit("Parent", "auth", "parent after\n")
	d.assertGen(9)
	msg := d.expect(coordination, "depends", "2", "3", "--preview")
	if !strings.Contains(encode(msg), "atc depends 1 3 --preview") || strings.Contains(encode(msg), "atc depends 2 3 --preview") {
		t.Fatal("restack must suggest the older sibling and avoid a retry loop", msg)
	}
	d.assertGen(9)
	d.apply("depends", "1", "3")
	d.apply("depends", "2", "3")
	d.assertGen(11)
	if d.get("auth") != "parent after\n" {
		t.Fatal("lost current parent edits")
	}
	for _, id := range []string{"1", "2"} {
		d.ok("check", "all", "--stack", id, "--wait")
	}
}

func TestNestedRestackPreservesPinnedAncestors(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Middle", "Base", "Upper"} {
		d.start(w, i+1)
	}
	d.commit("Middle", "auth", "middle one\n")
	original := d.commit("Base", "other", "base one\n")
	d.commit("Upper", "dashboard", "exit 0\n# upper\n")
	d.apply("depends", "1", "2")
	d.apply("depends", "3", "1")
	middle := d.commit("Middle", "auth", "middle two\n")
	latest := d.commit("Base", "other", "base two\n")
	// The middle task can't move to its new base while Upper still
	// carries an older, different contribution from Middle.
	first := d.expect(coordination, "depends", "1", "2", "--preview")
	if !strings.Contains(encode(first), "atc depends 3 1 --preview") {
		t.Fatal(first)
	}
	d.ok("task", "add", "new")
	d.expect(coordination, "depends", "4", "1", "--preview")
	review := d.ok("depends", "3", "1", "--preview")
	p := obj(review["review"])
	if obj(p["pinned_ancestors"])["2"] != original["commit"] ||
		!strings.Contains(encode(p["follow_up"]), "atc depends 1 2 --preview") {
		t.Fatal("preview did not show actual ancestry", review)
	}
	d.ok("task", "ask", "1", "Check this stack")
	d.expect(coordination, "depends", "3", "1", "--apply", review["plan"].(string))
	d.ok("task", "answer", "1", "Ready")
	d.ok("depends", "3", "1", "--apply", review["plan"].(string))
	saved := obj(d.ok("show", "3.3", "--stat")["checkpoint"])
	if obj(saved["members"])["2"] != original["commit"] || obj(saved["members"])["1"] != middle["commit"] {
		t.Fatal("unreviewed ancestor appeared in checkpoint", saved)
	}
	old := d.ok("check", "all", "--task", "3", "--wait")
	if obj(list(old["requests"])[0])["applicable"] != false ||
		obj(obj(receiptOf(old)["input"])["members"])["2"] != original["commit"] {
		t.Fatal("older stack was given current credit", old)
	}
	d.expect(coordination, "check", "all", "--stack", "3", "--wait")
	d.expect(coordination, "--as", "Upper", "claim", "dashboard")
	d.apply("depends", "1", "2")
	d.apply("depends", "3", "1")
	results := d.ok("check", "all", "--stack", "3", "--wait")
	for _, raw := range list(results["requests"]) {
		r := obj(raw)
		if r["applicable"] != true || obj(obj(obj(r["receipt"])["input"])["members"])["2"] != latest["commit"] {
			t.Fatal(r)
		}
	}
	if encode(d.ok("show", "3.3", "--stat")["checkpoint"]) != encode(saved) {
		t.Fatal("historical record changed")
	}
	d.ok("--as", "Upper", "claim", "dashboard")
}

func TestRestackAdviceAvoidsCircularPreviews(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Root", "Middle", "Branch", "Leaf", "Sibling"} {
		d.start(w, i+1)
	}
	d.commit("Root", "auth", "root one\n")
	d.commit("Middle", "other", "middle one\n")
	d.commit("Branch", "dashboard", "exit 0\n# branch one\n")
	d.commit("Leaf", "remove me", "leaf\n")
	d.commit("Sibling", "unrelated", "sibling\n")
	d.apply("depends", "2", "1")
	d.apply("depends", "3", "2")
	d.apply("depends", "4", "3")
	d.apply("depends", "5", "1")
	d.commit("Branch", "dashboard", "exit 0\n# branch two\n")
	d.commit("Middle", "other", "middle two\n")
	d.commit("Root", "auth", "root two\n")
	d.assertGen(12)
	// Reparenting Branch cannot work until Leaf catches up. Moving
	// Middle now would itself require Branch to move first. Sibling
	// offers a valid preview but does not resolve this conflict.
	for _, ids := range [][2]string{{"3", "1"}, {"2", "1"}, {"3", "2"}} {
		m := d.expect(coordination, "depends", ids[0], ids[1], "--preview")
		text := encode(m)
		if !strings.Contains(text, "atc depends 4 3 --preview") || strings.Count(text, "atc depends") != 1 {
			t.Errorf("expected one actionable child preview for %v: %s", ids, text)
		}
	}
	d.assertGen(12)
	d.apply("depends", "4", "3")
	d.apply("depends", "3", "1")
	d.apply("depends", "4", "3")
	d.ok("check", "all", "--stack", "4", "--wait")
	d.assertGen(15)
	if d.get("dashboard") != "exit 0\n# branch two\n" || d.get("other") != "middle two\n" {
		t.Fatal("changed contributions")
	}
}

func TestRestackAdviceIncludesProposedParentsDescendant(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Base", "Candidate", "Child", "Leaf", "Parent"} {
		d.start(w, i+1)
	}
	d.commit("Base", "auth", "base\n")
	d.commit("Candidate", "other", "candidate\n")
	d.commit("Child", "dashboard", "exit 0\n# child\n")
	d.commit("Leaf", "remove me", "leaf\n")
	d.commit("Parent", "added", "parent one\n")
	d.apply("depends", "3", "5")
	d.apply("depends", "4", "3")
	d.apply("depends", "5", "1")
	d.apply("depends", "3", "5")
	d.commit("Parent", "added", "parent two\n")
	d.assertGen(10)
	m := d.expect(coordination, "depends", "2", "5", "--preview")
	if !strings.Contains(encode(m), "atc depends 4 3 --preview") {
		t.Errorf("missing actionable leaf preview %v", m)
	}
	d.apply("depends", "4", "3")
	d.apply("depends", "2", "5")
	d.ok("check", "all", "--stack", "2", "--wait")
	d.assertGen(12)
}

func TestRestackAfterWholeContributionReverted(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Parent", 1)
	d.start("Child", 2)
	d.commit("Parent", "auth", "one\n")
	d.apply("depends", "2", "1")
	d.commit("Child", "other", "temporary work\n")
	old := d.commit("Child", "other", "initial\n")
	parent := d.commit("Parent", "auth", "two\n")
	review := d.ok("depends", "2", "1", "--preview")
	result := d.ok("depends", "2", "1", "--apply", review["plan"].(string))
	if result["tree"] != parent["tree"] || result["commit"] == parent["commit"] || result["checkpoint"] != "2.3" {
		t.Fatal(result)
	}
	cp := obj(d.ok("show", "2.3", "--stat")["checkpoint"])
	if cp["source"] != old["commit"] || cp["parent_tip"] != parent["commit"] {
		t.Fatal(cp)
	}
	if patch := d.ok("diff", "--task", "2")["diff"]; patch != "" {
		t.Fatal("reintroduced reverted bytes", patch)
	}
	d.ok("check", "all", "--stack", "2", "--wait")
	d.expect(coordination, "export", "--task", "2", "--preview")
}
