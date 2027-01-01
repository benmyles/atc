package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestackBranchResolvesMutuallyBlockedChildren(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Target", "First", "Second", "Parent", "Leaf", "Base"} {
		d.start(w, i+1)
	}
	d.commit("Target", "one", "target\n")
	d.commit("First", "two", "first\n")
	d.commit("Second", "three", "second\n")
	d.commit("Parent", "auth", "parent one\n")
	d.commit("Leaf", "five", "leaf\n")
	d.commit("Base", "six", "base\n")
	d.apply("depends", "3", "4")
	d.apply("depends", "5", "3")
	d.commit("Parent", "auth", "parent two\n")
	d.apply("depends", "2", "4")
	d.apply("depends", "4", "6")
	d.apply("depends", "3", "4")
	d.commit("Parent", "auth", "parent three\n")
	d.assertGen(13)
	// Each single replay leaves incompatible older histories. No
	// individual candidate, including an intermediate one, is safe.
	for _, args := range [][]string{{"2", "1"}, {"2", "4"}, {"3", "4"}, {"5", "3"}, {"2", "4", "--via", "4.3"}} {
		reply := d.expect(coordination, append(append([]string{"depends"}, args...), "--preview")...)
		if !strings.Contains(encode(reply), "atc restack 4 --preview") {
			t.Errorf("no branch guidance %v: %s", args, encode(reply))
		}
	}
	d.ok("--as", "Parent", "claim", "draft")
	d.put("draft", "not part of a restack\n")
	root := filepath.Join(d.state, "objects.git")
	objects := func() string { return d.git("--git-dir", root, "count-objects", "-v") }
	refs := d.git("show-ref")
	index := d.get(".git/index")
	count := objects()
	before := d.ok("status")
	preview := d.ok("restack", "4", "--preview")
	if count != objects() {
		t.Fatal("retained preview objects")
	}
	p := obj(preview["review"])
	if encode(p["affected"]) != "[2,3,5]" || len(list(p["branch"])) != 3 {
		t.Fatal("wrong scope", p)
	}
	old := obj(before["membership"])
	for _, v := range list(p["branch"]) {
		item := obj(v)
		id := fmt.Sprint(item["task"])
		if item["source"] != old[id] || item["tree"] == "" || len(list(item["paths"])) != 1 {
			t.Fatal("unclear contribution", item)
		}
	}
	apply := []string{"restack", "4", "--apply", preview["plan"].(string), "--request-id", "restack-branch"}
	d.expect(coordination, "restack", "6", "--apply", preview["plan"].(string))
	stopped := d.pausedCommand("history-before-transaction", func() { d.ok("task", "ask", "5", "Hold for review") }, apply...)
	if stopped.err != nil || stopped.code != coordination || !strings.Contains(string(stopped.output), "Hold for review") {
		t.Fatal("ignored question", string(stopped.output))
	}
	if got := d.ok("status"); got["pending"] != "" || encode(old) != encode(got["membership"]) {
		t.Fatal("partial publication", got)
	}
	d.ok("task", "answer", "5", "Good")
	apply[len(apply)-1] = "approved-branch"
	d.crash("history-pinned", apply...)
	if got := d.ok("status"); got["pending"] != "approved-branch" || encode(old) != encode(got["membership"]) {
		t.Fatal("partial publication", got)
	}
	result := d.apply("recover")
	if encode(result) != encode(d.ok(apply...)) {
		t.Fatal("lost original response")
	}
	if len(list(result["checkpoints"])) != 3 {
		t.Fatal(result)
	}
	after := d.ok("status")
	d.assertGen(14)
	if changed := d.git("--git-dir", root, "diff", "--name-only", before["integration"].(string), after["integration"].(string)); changed != "" {
		t.Fatal("projection changed", changed)
	}
	cur := obj(after["membership"])
	for _, id := range []string{"1", "4", "6"} {
		if cur[id] != old[id] {
			t.Fatal("unselected task changed", id)
		}
	}
	for _, raw := range list(result["checkpoints"]) {
		cp := obj(raw)
		id := fmt.Sprint(cp["task"])
		parent := fmt.Sprint(cp["parent_task"])
		if cp["commit"] != cur[id] || cp["source"] != old[id] || cur[id] == old[id] || cp["parent_tip"] != cur[parent] || obj(cp["members"])["4"] != cur["4"] {
			t.Fatal(cp)
		}
		label := fmt.Sprintf("%v.%v", cp["task"], cp["number"])
		if saved := d.ok("show", label, "--stat"); encode(saved["checkpoint"]) != encode(cp) {
			t.Fatal("checkpoint differs from result", label)
		}
	}
	if d.get(".git/index") != index || d.git("show-ref") != refs || d.get("auth") != "parent three\n" || d.get("draft") != "not part of a restack\n" || obj(after["claims"])["draft"] == nil {
		t.Fatal("changed live state")
	}
	d.ok("check", "all", "--stack", "5", "--wait")
	d.apply("depends", "2", "1")
	d.ok("check", "all", "--stack", "2", "--wait")
	d.assertGen(15)
}

// These two branches used to share task 5. Even the two single-branch
// replays fail on disjoint files because different grandchildren retain
// different earlier versions of that task and task 6.
func TestRestackTwoSeparatedBranches(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i := 1; i <= 9; i++ {
		w := fmt.Sprintf("W%d", i)
		d.start(w, i)
		d.commit(w, fmt.Sprintf("file%d", i), fmt.Sprintf("start %d\n", i))
	}
	link := func(i, j int) { t.Helper(); d.apply("depends", fmt.Sprint(i), fmt.Sprint(j)) }
	link(1, 5)
	link(2, 5)
	link(3, 2)
	link(8, 3)
	link(5, 6)
	link(2, 5)
	link(3, 2)
	d.commit("W5", "file5", "update 5\n")
	link(4, 5)
	d.commit("W6", "file6", "update 6\n")
	link(5, 6)
	link(6, 7)
	link(2, 9)
	d.ok("--as", "W6", "claim", "file6")
	d.put("file6", "another 6\n")
	index, refs := d.get(".git/index"), d.git("show-ref")
	before := d.ok("status")
	reply := d.expect(coordination, "--as", "W6", "checkpoint", "--preview")
	if !strings.Contains(encode(reply), "atc restack 2 6 --preview") {
		t.Fatal("no joint review", reply)
	}
	d.expect(usage, "restack", "--preview")
	d.expect(usage, "restack", "2", "six", "--preview")
	for _, args := range [][]string{{"2"}, {"6"}, {"2", "2"}, {"2", "6", "7"}, {"2", "6", "9"}} {
		d.expect(coordination, append(append([]string{"restack"}, args...), "--preview")...)
	}
	plan := d.ok("restack", "6", "2", "--preview")
	p := obj(plan["review"])
	if encode(p["anchors"]) != "[2,6]" || encode(p["affected"]) != "[5,1,3,4,8]" || encode(plan) != encode(d.ok("restack", "2", "6", "--preview")) {
		t.Fatal(p)
	}
	token := plan["plan"].(string)
	d.expect(coordination, "restack", "2", "7", "--apply", token)
	args := []string{"restack", "2", "6", "--apply", token, "--request-id", "both-branches"}
	d.crash("restack-member-in-transaction", args...)
	if got := d.ok("status"); got["generation"] != before["generation"] || encode(got["membership"]) != encode(before["membership"]) {
		t.Fatal("partial history", got)
	}
	result := d.apply("recover")
	if len(list(result["checkpoints"])) != 5 || encode(result) != encode(d.ok(args...)) {
		t.Fatal("lost response", result)
	}
	after := d.ok("status")
	if after["generation"] != before["generation"].(float64)+1 || d.git("--git-dir", filepath.Join(d.state, "objects.git"), "diff", "--name-only", before["integration"].(string), after["integration"].(string)) != "" {
		t.Fatal("combined tree or generation changed unexpectedly")
	}
	cur := obj(after["membership"])
	for _, id := range []string{"2", "6", "7", "9"} {
		if cur[id] != obj(before["membership"])[id] {
			t.Fatal("moved input", id)
		}
	}
	for _, raw := range list(result["checkpoints"]) {
		cp := obj(raw)
		for id, tip := range obj(cp["members"]) {
			if cur[id] != tip {
				t.Fatal("stale ancestor", id, cp)
			}
		}
	}
	if index != d.get(".git/index") || refs != d.git("show-ref") || d.get("file6") != "another 6\n" || obj(after["claims"])["file6"] == nil {
		t.Fatal("lost live state")
	}
	d.apply("--as", "W6", "checkpoint", "-m", "after joint review")
	d.ok("check", "all", "--stack", "6", "--wait")
	d.ok("check", "all", "--workspace", "--wait")
}

func TestRestackRefusesMissingMemberDuringRecovery(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Base", "Mid", "Top"} {
		d.start(w, i+1)
	}
	d.commit("Base", "auth", "parent\n")
	d.commit("Mid", "other", "mid\n")
	d.commit("Top", "leaf", "top\n")
	d.apply("depends", "2", "1")
	d.apply("depends", "3", "2")
	d.commit("Base", "auth", "updated\n")
	plan := d.ok("restack", "1", "--preview")
	d.crash("history-pinned", "restack", "1", "--apply", plan["plan"].(string))
	resume := d.ok("recover", "--preview")
	cp := obj(list(obj(resume["review"])["checkpoints"])[0])
	path := filepath.Join(d.state, "objects.git", "refs", "atc", "pins", cp["commit"].(string))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "recover", "--apply", resume["plan"].(string))
	retired := d.apply("recover")
	if retired["aborted"] == nil {
		t.Fatal(retired)
	}
	d.assertGen(6)
	d.expect(usage, "show", "2.3")
	d.apply("restack", "1")
	d.assertGen(7)
}

func TestRestackGenerationIsAtomic(t *testing.T) {
	for _, point := range []string{"restack-member-pinned", "restack-member-in-transaction", "history-committed"} {
		t.Run(point, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			for i, w := range []string{"Base", "Mid", "Top"} {
				d.start(w, i+1)
			}
			d.commit("Base", "auth", "base one\n")
			d.commit("Mid", "other", "mid\n")
			d.commit("Top", "leaf", "top\n")
			d.apply("depends", "2", "1")
			d.apply("depends", "3", "2")
			d.commit("Base", "auth", "base two\n")
			before := d.ok("status")
			original := obj(before["membership"])
			preview := d.invoke(nil, "restack", "1", "--preview")
			if preview.err != nil || preview.code != 0 {
				t.Fatal(string(preview.output))
			}
			cmd := []string{"restack", "1", "--apply", savePreview(t, preview.output), "--request-id", "one-operation"}
			d.crash(point, cmd...)
			if point != "history-committed" {
				got := d.ok("status")
				if encode(got["membership"]) != encode(original) || got["generation"] != before["generation"] {
					t.Fatal("partial generation", got)
				}
				d.expect(usage, "show", "2.3")
				d.expect(usage, "show", "3.3")
				d.expect(coordination, cmd...)
				result := d.apply("recover")
				if point == "restack-member-pinned" {
					if result["aborted"] != "one-operation" {
						t.Fatal(result)
					}
					d.assertGen(6)
					cmd[len(cmd)-1] = "new-operation"
				} else if result["generation"] != float64(7) {
					t.Fatal(result)
				}
			}
			one := d.ok(cmd...)
			if again := d.ok(cmd...); encode(one) != encode(again) {
				t.Fatal("lost idempotent response")
			}
			d.assertGen(7)
			now := obj(d.ok("status")["membership"])
			if now["1"] != original["1"] || now["2"] == original["2"] || now["3"] == original["3"] {
				t.Fatal(now)
			}
			if got := obj(d.ok("show", "3.3", "--stat")["checkpoint"]); encode(got["members"]) != encode(now) {
				t.Fatal("missing intermediate parent", got)
			}
			d.expect(coordination, "restack", "1", "--preview")
		})
	}
}
