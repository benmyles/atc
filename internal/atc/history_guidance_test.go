package atc

import (
	"strings"
	"testing"
)

func historyHint(t *testing.T, result M, parts ...string) {
	t.Helper()
	text := encode(result)
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q in %s", part, text)
		}
	}
}

func TestCheckpointApprovalGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth", "other")
	d.put("auth", "draft\n")
	d.put("other", "leave this claimed\n")
	command := []string{"--as", "A", "checkpoint", "auth", "-m", "save"}
	review := d.invoke(nil, append(command, "--preview")...)
	if review.err != nil || review.code != 0 {
		t.Fatal(review.err, string(review.output))
	}
	file := savePreview(t, review.output)
	id := review.data["plan"].(string)
	partial := d.expect(usage, append(command, "--apply", id[:61])...)
	historyHint(t, partial, "61", "64", "--apply @FILE", "--preview --json")
	historyHint(t, d.expect(usage, append(command, "--apply", file[1:])...), "@ before the path")
	historyHint(t, d.expect(usage, "--as", "A", "checkpoint", "auth", "--apply", file), "-m", "--apply")
	// A saved preview never supplies a missing path argument.
	historyHint(t, d.expect(coordination, "--as", "A", "checkpoint", "-m", "save", "--apply", file),
		"same paths", "atc --as A diff --mine", "--preview --json")
	d.put("auth", "revised\n")
	for _, value := range []string{file, id} {
		historyHint(t, d.expect(coordination, append(command, "--apply", value)...),
			"stale checkpoint preview", "atc --as A diff --mine", "--preview --json")
	}
	d.assertGen(0)
	d.ok("--as", "A", "diff", "--mine")
	fresh := d.invoke(nil, append(command, "--preview")...)
	result := d.ok(append(command, "--apply", savePreview(t, fresh.output))...)
	if encode(result["released"]) != `["auth"]` || encode(result["remaining_claims"]) != `["other"]` {
		t.Fatal(result)
	}
	d.assertGen(1)
}

func TestDependencyOrderAndEmptyChildGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Parent", 1)
	d.start("Child", 2)
	d.commit("Parent", "auth", "one\n")
	historyHint(t, d.expect(prerequisite, "depends", "1", "2", "--preview"),
		"task 2 has no checkpoint", "atc depends UPPER LOWER", "atc diff --task 2 --live")
	d.ok("diff", "--task", "2", "--live")
	d.apply("depends", "2", "1")
	historyHint(t, d.expect(coordination, "depends", "1", "2", "--preview"),
		"cycle", "task 2", "task 1", "atc explain 2")
	historyHint(t, d.expect(coordination, "depends", "2", "1", "--preview"),
		"already current", "atc explain 2")
	d.ok("explain", "2")
	d.commit("Parent", "auth", "two\n")
	d.expect(coordination, "--as", "Child", "claim", "other")
	historyHint(t, d.expect(coordination, "restack", "1", "--preview"),
		"no outdated checkpointed descendants", "atc depends 2 1 --preview")
	d.assertGen(3)
	d.apply("depends", "2", "1")
	d.commit("Child", "other", "ready\n")
	d.ok("check", "all", "--stack", "2", "--wait")
	d.assertGen(5)
}

func TestFirstCheckpointIdentifiesContributingParent(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Unrelated", 1)
	d.start("Base", 2)
	d.start("Child", 3)
	d.commit("Unrelated", "other", "unrelated\n")
	d.commit("Base", "auth", "base\n")
	d.ok("--as", "Child", "claim", "auth", "new", "other")
	d.put("auth", "base\nchild\n")
	d.put("new", "child only\n")
	d.put("other", "unrelated\nchild too\n")
	// Neither of the two independent tips explains the whole selection.
	both := d.expect(coordination, "--as", "Child", "checkpoint", "--preview")
	if strings.Contains(encode(both), "atc depends") {
		t.Fatal("proposed an insufficient parent", both)
	}
	d.put("other", "unrelated\n")
	d.ok("--as", "Child", "release", "other")
	blocked := d.expect(coordination, "--as", "Child", "checkpoint", "--preview")
	historyHint(t, blocked, "different task baseline", "atc --as Child diff --mine",
		"atc diff --task 2", "atc depends 3 2 --preview")
	d.assertGen(2)
	d.ok("--as", "Child", "diff", "--mine")
	d.ok("diff", "--task", "2")
	d.apply("depends", "3", "2")
	d.apply("--as", "Child", "checkpoint", "-m", "child")
	d.assertGen(4)
	if patch := d.ok("diff", "--task", "3")["diff"].(string); strings.Contains(patch, "+base") || !strings.Contains(patch, "+child") {
		t.Fatal("parent contribution leaked into child diff", patch)
	}
}

func TestInterruptedCheckpointReviewGuidance(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "draft\n")
	save := []string{"--as", "A", "checkpoint", "auth", "-m", "save", "--request-id", "save-once"}
	d.crash("history-pinned", save...)
	review := d.invoke(nil, "recover", "--preview")
	if review.err != nil || review.code != 0 || obj(review.data["review"])["decision"] != "finish pinned generation" {
		t.Fatal(review.err, string(review.output))
	}
	d.put("auth", "later change\n")
	historyHint(t, d.expect(coordination, "recover", "--apply", savePreview(t, review.output)),
		"recovery plan changed", "atc recover --preview --json")
	fresh := d.invoke(nil, "recover", "--preview")
	if decision := obj(fresh.data["review"]); decision["decision"] != "abandon stale candidate" {
		t.Fatal(decision)
	}
	retired := d.ok("recover", "--apply", savePreview(t, fresh.output))
	historyHint(t, retired, "save-once", "atc --as A status --mine", "atc --as A diff --mine", "new request ID")
	historyHint(t, d.expect(coordination, save...), "retired", "new request ID")
	d.assertGen(0)
	if d.get("auth") != "later change\n" || obj(d.ok("--as", "A", "status", "--mine")["claims"])["auth"] == nil {
		t.Fatal("retiring the stale candidate lost a claim or live edit")
	}
	d.ok("--as", "A", "diff", "--mine")
	d.apply("--as", "A", "checkpoint", "auth", "-m", "save", "--request-id", "save-revised")
	d.assertGen(1)
}
