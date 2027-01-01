package atc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A moved, previously untracked file can vanish from Git's status entirely.
// Its initial entry must survive recovery so ATC can still identify the move.
func TestPartialImportCannotLoseUntrackedMoveOrigin(t *testing.T) {
	d := newLab(t, policy)
	d.put("personal", "existing notes\n")
	d.init()
	d.start("One", 1)
	d.ok("--as", "One", "claim", "addition")
	if err := os.Rename(filepath.Join(d.root, "personal"), filepath.Join(d.root, "addition")); err != nil {
		t.Fatal(err)
	}
	preview := []string{"--as", "One", "checkpoint", "--preview"}
	d.expect(coordination, preview...)
	db := d.receiptDB()
	var saved string
	if err := db.QueryRow("SELECT state FROM workspace").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, change string }{
		{"missing-entries", `json_remove(state,'$.project.original_entries')`},
		{"missing-protection", `json_remove(state,'$.project.preexisting.personal')`},
		{"mismatched-keys", `json_set(json_remove(state,'$.project.preexisting.personal'),'$.project.preexisting.other','??')`},
		{"missing-file", `json_set(state,'$.project.original_entries.personal',json('{}'))`},
		{"incomplete-entry", `json_remove(state,'$.project.original_entries.personal.oid')`},
		{"invalid-mode", `json_set(state,'$.project.original_entries.personal.mode','040000')`},
		{"invalid-object", `json_set(state,'$.project.original_entries.personal.oid','not a blob')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Exec("UPDATE workspace SET state=" + tc.change); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := db.Exec("UPDATE workspace SET state=?", saved); err != nil {
					t.Fatal(err)
				}
			}()
			doctor := d.invoke(nil, "doctor")
			if doctor.err != nil || doctor.code != prerequisite || !strings.Contains(encode(doctor.data["problems"]), "pre-existing") {
				t.Errorf("doctor omitted the inconsistent observation from problems")
			}
			r := d.invoke(nil, preview...)
			if r.err != nil || r.code != prerequisite || r.data["plan"] != nil || !strings.Contains(string(r.output), "pre-existing") {
				t.Fatalf("inconsistent initial observations, exit %d, plan offered %v, err %v", r.code, r.data["plan"] != nil, r.err)
			}
		})
	}
	d.expect(coordination, preview...)
	if d.get("addition") != "existing notes\n" {
		t.Fatal("touched uncheckpointed work")
	}
	d.assertGen(0)
}

// Attribute lookup can be batched within an observation. The final check
// still has to see an ignored rule that changes during the import.
func TestImportRechecksLiveLFSProjection(t *testing.T) {
	d := newLab(t, policy)
	d.put(".gitignore", "art/.gitattributes\n")
	d.git("add", ".gitignore")
	d.git("commit", "-qm", "ignore local rules")
	d.put("art/new file.bin", "untracked content\n")
	if err := os.Remove(filepath.Join(d.root, "remove me")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(d.root, "local link")); err != nil {
		t.Fatal(err)
	}
	index := d.get(".git/index")
	r := d.pausedCommand("import-ready", func() {
		d.put("art/.gitattributes", "*.bin filter=lfs -text\n")
	}, "init")
	if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "new file.bin") {
		t.Fatalf("accepted a changed LFS projection: %s", r.output)
	}
	d.expect(prerequisite, "status")
	d.init()
	d.ok("doctor")
	if d.get(".git/index") != index || d.get("art/new file.bin") != "untracked content\n" {
		t.Fatal("modified live checkout")
	}
}

func TestRepeatedImportChecksActiveLFSMediaBeforeApproval(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	d.start("One", 1)
	const body = "private content\n"
	d.commit("One", "art/data.bin", body)
	media := mediaFile(filepath.Join(d.state, "objects.git"), body)
	if err := os.Remove(media); err != nil {
		t.Fatal(err)
	}
	d.put("atc.toml", lfsPolicy+"\n# new policy\n")
	for _, args := range [][]string{{"init"}, {"init", "--trust"}} {
		r := d.invoke(nil, args...)
		if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "recover") {
			t.Errorf("%v accepted a broken private revision, exit %d", args, r.code)
		}
	}
	if err := os.WriteFile(media, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if d.ok("doctor")["trusted"] != false {
		t.Fatal("accepted a policy while a retained asset was missing")
	}
	if d.ok("init", "--trust")["trusted"] != true {
		t.Fatal("retry failed after recovery")
	}
	d.assertGen(1)
}

func TestPointerOnlyPolicyAllowsCoordinationBeforeReview(t *testing.T) {
	d := newLFSLab(t)
	d.put(".gitattributes", "atc.toml filter=lfs diff=lfs merge=lfs -text\n")
	d.git("add", ".gitattributes")
	d.git("add", "--renormalize", "atc.toml")
	d.git("commit", "-qm", "policy in LFS")
	pointer := d.git("show", "HEAD:atc.toml") + "\n"
	if !strings.Contains(pointer, "oid sha256:") {
		t.Fatal("expected Git LFS pointer")
	}
	d.put("atc.toml", pointer)
	index := d.get(".git/index")
	for _, args := range [][]string{{"doctor"}, {"init"}} {
		m := d.ok(args...)
		if m["trusted"] == true || !strings.Contains(encode(m["policy_issue"]), "Git LFS") {
			t.Fatalf("%v missing policy guidance", args)
		}
	}
	d.start("First", 1)
	d.commit("First", "auth", "work without approval\n")
	for _, args := range [][]string{{"init", "--trust"}, {"check", "all", "--task", "1"}, {"trust", "--digest", "unreviewed"}} {
		m := d.expect(prerequisite, args...)
		if !strings.Contains(encode(m["error"]), "Git LFS") {
			t.Fatalf("%v returned an unrelated error", args)
		}
	}
	if d.get("atc.toml") != pointer || d.get(".git/index") != index {
		t.Fatal("modified the checkout")
	}
	d.put("atc.toml", lfsPolicy)
	doctor := d.ok("doctor")
	if doctor["trusted"] != false {
		t.Fatal("hydration granted trust")
	}
	d.ok("trust", "--digest", doctor["config_digest"].(string))
	d.ok("check", "all", "--task", "1", "--wait")
	plain := newLab(t, pointer)
	plain.expect(prerequisite, "init")
}

// A cached media list can verify pins even if a fresh read of the
// integration's rules fails. Doctor must report that independent error.
func TestDoctorReportsUnreadableIntegrationRules(t *testing.T) {
	d := newLFSLab(t)
	d.init()
	bin := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(git, filepath.Join(bin, "real")); err != nil {
		t.Fatal(err)
	}
	const wrapper = `#!/bin/sh
case "$PWD" in
*/objects.git)
  for arg do
    if test "$arg" = check-attr; then exit 1; fi
  done
esac
exec "${0%/*}/real" "$@"
`
	if err = os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	result := d.invoke([]string{"PATH=" + bin + ":" + os.Getenv("PATH")}, "doctor")
	if result.err != nil || result.code != prerequisite || !strings.Contains(encode(result.data["problems"]), "check-attr") {
		t.Fatalf("lost integration inspection error, exit %d, problems %v", result.code, result.data["problems"])
	}
	if obj(d.ok("doctor")["git_lfs"])["integration_files"] != float64(1) {
		t.Fatal("healthy retry failed")
	}
}
