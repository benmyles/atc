package atc

import (
	"strings"
	"testing"
)

func TestDependsPreservesLFSProjection(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, worker := range []string{"Rules", "Parent", "Asset", "Other"} {
		d.start(worker, i+1)
	}
	d.commit("Rules", "art/.gitattributes", "*.bin -filter\n")
	d.apply("depends", "2", "1")
	d.commit("Parent", "auth", "prior parent\n")
	d.apply("depends", "3", "2")
	d.commit("Asset", "art/new.bin", "ordinary content\n")
	d.commit("Other", ".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")

	// The integration keeps the nested override via task 1, hiding the
	// invalid LFS content in task 3 if its new ancestry drops that rule.
	refuse := func(args ...string) {
		t.Helper()
		err := d.expect(coordination, append(args, "--preview")...)
		if !strings.Contains(encode(err), "art/new.bin") || !strings.Contains(encode(err), "LFS") {
			t.Fatal(err)
		}
	}
	refuse("depends", "3", "4")
	d.apply("depends", "2", "4")
	refuse("depends", "3", "2")
	refuse("restack", "2")
	d.assertGen(7)

	// Restacking on a parent which does include the rule is safe.
	d.apply("depends", "3", "1")
	d.assertGen(8)
	if d.get("art/new.bin") != "ordinary content\n" {
		t.Fatal("restack modified the live asset")
	}
}
