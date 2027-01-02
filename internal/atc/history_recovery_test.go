package atc

import (
	"path/filepath"
	"testing"
)

func TestCheckpointPreviewWithUnselectedLFSRemoval(t *testing.T) {
	d := newLab(t, policy)
	d.put("art/.gitattributes", "*.bin filter=lfs -text\n")
	d.git("add", "art")
	d.git("commit", "-qm", "track assets")
	d.init()
	d.start("A", 1)
	const asset = "art/nested/new.bin"
	d.ok("--as", "A", "claim", "art/.gitattributes", asset)
	d.put("art/.gitattributes", "*.bin -filter\n")
	d.put(asset, "ordinary\n")
	// The working file appears ordinary only because of an unselected
	// rule edit. An independent save would require a Git LFS pointer.
	store := filepath.Join(d.state, "objects.git")
	before := d.git("--git-dir", store, "count-objects", "-v")
	for _, options := range [][]string{{"--preview"}, {"-m", "asset", "--request-id", "asset-only"}} {
		denied := d.expect(coordination, append([]string{"--as", "A", "checkpoint", asset}, options...)...)
		historyHint(t, denied, "Git LFS", asset, ".gitattributes")
	}
	d.assertGen(0)
	if d.git("--git-dir", store, "count-objects", "-v") != before || d.get(asset) != "ordinary\n" {
		t.Fatal("invalid selection retained candidate objects or changed the live file")
	}
	d.apply("--as", "A", "checkpoint", "art/.gitattributes", asset, "-m", "ordinary", "--request-id", "asset-only")
	d.assertGen(1)
}

func TestCheckpointPreviewChecksIntegrationTracking(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Rules", 1)
	d.start("Artist", 2)
	d.commit("Rules", ".gitattributes", "*.bin filter=lfs -text\n")
	const asset, override = "art/nested/new.bin", "art/.gitattributes"
	d.ok("--as", "Artist", "claim", override, asset)
	d.put(override, "*.bin -filter\n")
	d.put(asset, "ordinary\n")
	// The independent task would accept the file as ordinary, but the
	// integration requires LFS until the nested override is included.
	historyHint(t, d.expect(coordination, "--as", "Artist", "checkpoint", asset, "--preview"),
		"Git LFS", asset, ".gitattributes")
	command := []string{"--as", "Artist", "checkpoint", override, asset, "-m", "ordinary"}
	plan := d.ok(append(command, "--preview")...)
	d.crash("history-pinned", append(command, "--apply", plan["plan"].(string))...)
	d.put(override, "*.bin filter=lfs -text\n")
	if result := d.apply("recover"); result["aborted"] == nil || d.get(asset) != "ordinary\n" {
		t.Fatal("credited a changed override or lost the file", result)
	}
	d.assertGen(1)
	d.put(override, "*.bin -filter\n")
	d.apply(command...)
	d.assertGen(2)
}

func TestStaleSiblingDoesNotMaskInvalidLFSSelection(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Base", "Sibling", "Rules"} {
		d.start(w, i+1)
	}
	d.commit("Base", "auth", "one\n")
	d.apply("depends", "2", "1")
	d.commit("Sibling", "other", "sibling\n")
	d.commit("Base", "auth", "two\n")
	d.ok("--as", "Rules", "claim", ".gitattributes")
	d.put(".gitattributes", "shared.txt filter=lfs -text\n")
	// The preceding stack is unrelated to this rule. Classify the
	// invalid conversion exactly as on a checkout with current parents.
	historyHint(t, d.expect(coordination, "--as", "Rules", "checkpoint", "--preview"),
		"Git LFS", "shared.txt")
	d.assertGen(4)
	d.put(".gitattributes", "new.bin filter=lfs -text\n")
	d.apply("--as", "Rules", "checkpoint", "-m", "track new assets")
	d.assertGen(5)
}

func TestInterruptedIntentRequiresCompleteCheckpointReview(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "unpublished\n")
	d.crash("history-intent", "--as", "A", "checkpoint", "-m", "save", "--request-id", "draft")
	// Even without a pinned candidate the operator must be able to
	// identify the task and exact draft before retiring its request.
	d.damagedJournal("draft", map[string]string{
		"missing-task":     `intent=json_remove(intent,'$.plan.task')`,
		"missing-parent":   `intent=json_remove(intent,'$.plan.parent_tip')`,
		"missing-previous": `intent=json_remove(intent,'$.plan.current')`,
		"missing-message":  `intent=json_remove(intent,'$.message')`,
		"missing-identity": `intent=json_remove(intent,'$.plan.proposed.auth.identity')`,
		"missing-entry":    `intent=json_remove(intent,'$.plan.proposed.auth.oid')`,
		"missing-baseline": `intent=json_remove(intent,'$.plan.before.auth.oid')`,
		"unchanged":        `intent=json_set(intent,'$.plan.proposed.auth.oid',json_extract(intent,'$.plan.before.auth.oid'))`,
	})
	d.put("auth", "newer draft\n")
	if got := d.apply("recover"); got["aborted"] != "draft" || d.get("auth") != "newer draft\n" {
		t.Fatal(got)
	}
	d.assertGen(0)
	d.apply("--as", "A", "checkpoint", "-m", "reviewed again")
	d.assertGen(1)
}
