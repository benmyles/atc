package atc

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const lfsPolicy = `[checks.all]
command=["sh","-ec","git diff --exit-code && cat art/data.bin"]
[checks.mutate]
command=["sh","-ec","echo rewritten >art/data.bin"]
`

func newLFSLab(t *testing.T) *lab {
	t.Helper()
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	d := newLab(t, lfsPolicy)
	d.git("lfs", "install", "--local")
	d.put("art/.gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	d.put("art/data.bin", "base payload\n")
	d.put("art/empty.bin", "")
	d.git("add", "art")
	d.git("commit", "-qm", "LFS base")
	return d
}

func mediaFile(dir, data string) string {
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	return filepath.Join(dir, "lfs", "objects", oid[:2], oid[2:4], oid)
}

func TestLFSHistory(t *testing.T) {
	d := newLFSLab(t)
	const path = "art/data.bin"
	const first = "one\x00\xff\n"
	d.put("human", "staged\n")
	d.git("add", "human")
	d.put("human", "unrelated\n")
	index, head := d.get(".git/index"), d.git("rev-parse", "HEAD")
	if changes := obj(d.ok("doctor")["git_changes"]); len(changes) != 1 || changes["human"] != "MM" {
		t.Fatal(changes)
	}
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", path)
	d.put(path, first)
	if err := os.Chmod(filepath.Join(d.root, path), 0755); err != nil {
		t.Fatal(err)
	}
	diff := d.ok("--as", "A", "diff", "--mine")["diff"].(string)
	if !strings.Contains(diff, fmt.Sprintf("+oid sha256:%x", sha256.Sum256([]byte(first)))) || strings.Contains(diff, "base payload") {
		t.Fatal(diff)
	}
	plan := d.ok("--as", "A", "checkpoint", "--preview")
	store := filepath.Join(d.state, "objects.git")
	if _, err := os.Stat(mediaFile(store, first)); !os.IsNotExist(err) {
		t.Fatal("preview retained draft")
	}
	d.put(path, "later\n")
	d.expect(coordination, "--as", "A", "checkpoint", "--apply", plan["plan"].(string), "-m", "stale")
	d.put(path, first)
	d.crash("history-pinned", "--as", "A", "checkpoint", "-m", "first")
	d.apply("recover")
	cp := d.ok("show", "1.1")
	if !strings.Contains(encode(cp), "oid sha256:") {
		t.Fatal(cp)
	}
	if _, err := os.Stat(mediaFile(filepath.Join(d.root, ".git"), first)); !os.IsNotExist(err) {
		t.Fatal("private checkpoint wrote live media")
	}
	if err := os.RemoveAll(filepath.Join(d.root, ".git", "lfs", "objects")); err != nil {
		t.Fatal(err)
	}
	d.commit("A", path, "second\n")
	plan = d.ok("restore", "1.1", "--preview")
	d.crash("restore-after-write", "restore", "1.1", "--apply", plan["plan"].(string))
	d.apply("recover")
	if got := d.get(path); got != first {
		t.Fatalf("restored %q", got)
	}
	if index != d.get(".git/index") || head != d.git("rev-parse", "HEAD") {
		t.Fatal("live Git changed")
	}
	d.assertGen(3)
	for range 2 {
		d.ok("check", "all", "--task", "1", "--wait")
		if got, err := os.ReadFile(filepath.Join(d.state, "verification", "1", path)); err != nil || string(got) != first {
			t.Fatal(got, err)
		}
	}
	if r := d.invoke(nil, "check", "mutate", "--task", "1", "--wait"); r.code == 0 || !strings.Contains(string(r.output), "verification input changed") {
		t.Fatal(string(r.output))
	}
	if err := os.WriteFile(mediaFile(store, first), []byte("123456"), 0600); err != nil {
		t.Fatal(err)
	}
	d.expect(prerequisite, "doctor")
	if r := d.invoke(nil, "check", "all", "--task", "1", "--wait"); r.code == 0 {
		t.Fatal("corrupt payload received credit")
	}
}

func TestLFSLivePointer(t *testing.T) {
	d := newLFSLab(t)
	pointer := d.git("show", "HEAD:art/data.bin") + "\n"
	d.put("art/data.bin", pointer)
	d.init()
	d.ok("check", "all", "--workspace", "--wait")
	d.start("A", 1)
	if got := d.ok("--as", "A", "read", "art/data.bin"); got["pointer"] != true || got["content"] != pointer {
		t.Fatal(got)
	}
	d.put("art/data.bin", "base payload\n")
	if got := d.ok("--as", "A", "read", "art/data.bin"); got["content"] != "base payload\n" {
		t.Fatal(got)
	}
	d.commit("A", "art/data.bin", "changed\n")
	d.ok("--as", "A", "done")
	d.ok("check", "all", "--workspace", "--final", "--wait")
}

func TestLFSDelivery(t *testing.T) {
	t.Run("stock", func(t *testing.T) { testLFSDelivery(t, false) })
	t.Run("skip-smudge-no-hook", func(t *testing.T) { testLFSDelivery(t, true) })
}
func testLFSDelivery(t *testing.T, skip bool) {
	d := newLFSLab(t)
	upstream, dest := filepath.Join(d.base, "remote.git"), filepath.Join(d.base, "review")
	d.git("init", "--bare", "-q", upstream)
	d.git("remote", "add", "origin", upstream)
	if skip {
		d.git("lfs", "install", "--local", "--skip-smudge", "--force")
	}
	d.git("config", "user.name", "Test Owner")
	d.git("config", "user.email", "owner@example.invalid")
	d.init()
	d.start("W", 1)
	d.commit("W", "art/data.bin", "private only\n")
	d.commit("W", "art/data.bin", "public\n")
	index := d.get(".git/index")
	ordinary := filepath.Join(d.root, ".git")
	export := []string{"export", "--task", "1", "--dest", dest, "--branch", "review/lfs"}
	preview := d.ok(append(export, "--preview")...)
	if _, err := os.Stat(mediaFile(ordinary, "public\n")); !os.IsNotExist(err) {
		t.Fatal("preview leaked private media")
	}
	ex := d.ok(append(export, "--apply", preview["plan"].(string))...)
	if content, err := os.ReadFile(filepath.Join(dest, "art/data.bin")); err != nil || string(content) != "public\n" {
		t.Fatal(content, err)
	}
	if !strings.Contains(d.git("show", "review/lfs:art/data.bin"), "oid sha256:") {
		t.Fatal("raw data committed")
	}
	d.git("-C", dest, "lfs", "fsck")
	id := ex["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	// Exercise explicitly scoped uploads even without an installed hook.
	if skip {
		if err := os.Remove(filepath.Join(ordinary, "hooks", "pre-push")); err != nil {
			t.Fatal(err)
		}
	}
	pub := []string{"publish", "--export", id, "--remote", "origin", "--branch", "review/lfs"}
	preview = d.ok(append(pub, "--preview")...)
	if _, err := os.Stat(mediaFile(upstream, "public\n")); !os.IsNotExist(err) {
		t.Fatal("preview uploaded media")
	}
	d.ok(append(pub, "--apply", preview["plan"].(string))...)
	for _, dir := range []string{ordinary, upstream} {
		if _, err := os.Stat(mediaFile(dir, "private only\n")); !os.IsNotExist(err) {
			t.Fatal("leaked private version")
		}
		for _, data := range []string{"public\n", "base payload\n"} {
			if got, err := os.ReadFile(mediaFile(dir, data)); err != nil || string(got) != data {
				t.Fatal(dir, err)
			}
		}
	}
	if index != d.get(".git/index") {
		t.Fatal("changed live index")
	}
	// Check interoperability using Git LFS itself in a fresh checkout.
	clone := filepath.Join(d.base, "clone")
	d.git("clone", "-q", "-b", "review/lfs", upstream, clone)
	d.git("-C", clone, "lfs", "install", "--local")
	d.git("-C", clone, "lfs", "pull")
	if got, err := os.ReadFile(filepath.Join(clone, "art/data.bin")); err != nil || string(got) != "public\n" {
		t.Fatal("clone failed", err)
	}
	d.root = clone
	d.init()
}

func TestLFSTrackingTransition(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "test.bin", "ordinary\n")
	d.ok("--as", "W", "claim", ".gitattributes", "test.bin")
	d.put(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	d.expect(coordination, "--as", "W", "checkpoint", ".gitattributes", "--preview")
	d.expect(coordination, "--as", "W", "checkpoint", "test.bin", "--preview")
	d.ok("--as", "W", "checkpoint", "-m", "track")
	d.apply("restore", "1.1")
	if d.get("test.bin") != "ordinary\n" {
		t.Fatal("raw restore failed")
	}
	d.apply("restore", "1.2")
	if d.get("test.bin") != "ordinary\n" {
		t.Fatal("hydrated restore failed")
	}
	d.ok("--as", "W", "claim", "test.bin", "plain")
	if err := os.Rename(filepath.Join(d.root, "test.bin"), filepath.Join(d.root, "plain")); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "--as", "W", "checkpoint", "plain", "--preview")
	d.ok("--as", "W", "checkpoint", "-m", "rename")
	d.assertGen(5)
}

func TestLFSUnselectedDraft(t *testing.T) {
	for _, paths := range [][2]string{{"art/new.bin", "plain"}, {"plain", "art/new.bin"}} {
		d := newLFSLab(t)
		d.init()
		d.start("A", 1)
		d.start("B", 2)
		d.ok("--as", "A", "claim", paths[0])
		d.put(paths[0], "draft\n")
		d.ok("--as", "A", "read", paths[0])
		d.ok("--as", "B", "claim", paths[1])
		if err := os.Rename(filepath.Join(d.root, paths[0]), filepath.Join(d.root, paths[1])); err != nil {
			t.Fatal(err)
		}
		d.expect(coordination, "--as", "B", "checkpoint", "--preview")
		d.assertGen(0)
	}
}
