package atc

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRestackThroughSiblingCheckpoint(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Older", "Leaf", "Newer", "Parent", "Base"} {
		d.start(w, i+1)
	}
	d.commit("Older", "dashboard", "exit 0\n# older\n")
	d.commit("Leaf", "remove me", "leaf\n")
	d.commit("Newer", "other", "newer\n")
	d.commit("Parent", "auth", "one\n")
	d.commit("Base", "added", "base\n")
	d.apply("depends", "1", "4")
	d.apply("depends", "2", "1")
	step := d.commit("Parent", "auth", "two\n")
	d.apply("depends", "3", "4")
	current := d.apply("depends", "4", "5")
	d.assertGen(10)
	d.ok("--as", "Parent", "claim", "auth")
	d.put("auth", "three\n")
	const advice = "atc depends 1 4 --via 4.2 --preview"
	count := func() string { return d.git("--git-dir", filepath.Join(d.state, "objects.git"), "count-objects", "-v") }
	before, index := count(), d.get(".git/index")
	for _, args := range [][]string{{"--as", "Parent", "checkpoint", "--preview"}, {"depends", "1", "4", "--preview"}, {"depends", "3", "4", "--preview"}} {
		msg := d.expect(coordination, args...)
		if !strings.Contains(encode(msg), advice) {
			t.Errorf("no verified intermediate step for %v: %v", args, msg)
		}
	}
	if count() != before {
		t.Fatal("diagnostic retained candidate objects")
	}
	for _, label := range []string{"4.1", "4.3", "5.1"} {
		d.expect(coordination, "depends", "1", "4", "--via", label, "--preview")
	}
	d.expect(coordination, "depends", "5", "4", "--via", "4.2", "--preview")
	plan := d.ok("depends", "1", "4", "--via", "4.2", "--preview")
	p := obj(plan["review"])
	if p["via"] != "4.2" || p["parent_tip"] != step["commit"] || p["current_parent_tip"] != current["commit"] ||
		obj(p["pinned_ancestors"])["4"] != step["commit"] || !strings.Contains(encode(p["follow_up"]), "atc depends 1 4 --preview") {
		t.Fatal("incomplete review", p)
	}
	d.expect(coordination, "depends", "1", "4", "--apply", plan["plan"].(string))
	d.crash("history-pinned", "depends", "1", "4", "--via", "4.2", "--apply", plan["plan"].(string))
	d.apply("recover")
	d.assertGen(11)
	saved := obj(d.ok("show", "1.3", "--stat")["checkpoint"])
	if obj(saved["members"])["4"] != step["commit"] || obj(saved["members"])["5"] != nil || saved["parent_tip"] != step["commit"] {
		t.Fatal(saved)
	}
	old := d.ok("check", "all", "--task", "1", "--wait")
	if obj(list(old["requests"])[0])["applicable"] != false {
		t.Fatal(old)
	}
	d.expect(coordination, "check", "all", "--stack", "1", "--wait")
	d.expect(coordination, "--as", "Older", "claim", "dashboard")
	d.apply("depends", "2", "1")
	d.apply("depends", "1", "4")
	d.apply("depends", "2", "1")
	d.apply("depends", "3", "4")
	d.apply("--as", "Parent", "checkpoint", "-m", "three")
	d.apply("depends", "1", "4")
	d.apply("depends", "2", "1")
	d.apply("depends", "3", "4")
	d.ok("check", "all", "--stack", "2", "--wait")
	d.ok("check", "all", "--workspace", "--final")
	if d.get("auth") != "three\n" || d.get(".git/index") != index {
		t.Fatal("lost live edit or changed index")
	}
	d.assertGen(19)
}
