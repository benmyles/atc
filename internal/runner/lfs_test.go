package runner

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Write an ordinary Git blob containing a canonical pointer, plus its
// retained media. The fixture deliberately leaves the live cache empty.
func (f *fixture) lfsFile(name, payload string) (pointer, object string) {
	f.t.Helper()
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	object = filepath.Join(f.store, "lfs", "objects", oid[:2], oid[2:4], oid)
	write(f.t, object, payload)
	pointer = fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(payload))
	f.write(name, pointer)
	return pointer, object
}

const assetRule = "*.bin filter=lfs diff=lfs merge=lfs -text\n"

func TestLFSProjectionSwitch(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format, `[prepare.art]
command=["cp", "art/test.bin", "installed"]
inputs=["art/test.bin"]
outputs=["installed"]
[checks.all]
command=["sh","-ec","git diff --exit-code; test -z \"$(git status --porcelain --untracked-files=no)\"; cat installed"]
prepare=["art"]
`)
			const payload = "image\x00bytes\n"
			pointer, _ := f.lfsFile("art/test.bin", payload)
			plain := f.pin()
			f.write("art/.gitattributes", assetRule)
			expanded := f.pin()
			for _, tc := range []struct {
				pin   Request
				want  string
				reuse bool
			}{{plain, pointer, false}, {expanded, payload, false}, {expanded, payload, true}, {plain, pointer, false}} {
				got := f.pass(tc.pin, "all")
				if got.Slot != 1 || (len(got.Reused) > 0) != tc.reuse || read(t, got.Log) != tc.want {
					t.Errorf("wrong projection or stale installation, expected reuse=%t: %+v", tc.reuse, got)
				}
			}
		})
	}
}

func TestLFSMissingMediaDuringConversion(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["cat","test.bin"]
`)
	_, object := f.lfsFile("test.bin", "before")
	f.pass(f.pin(), "all")
	f.write(".gitattributes", assetRule)
	q := f.pin()
	must(t, os.Remove(object))
	r := f.run(q, "all")
	if r.Valid || r.Outcome != "setup" || read(t, r.Log) != "" {
		t.Fatalf("missing private media still received credit: %+v", r)
	}
	write(t, object, "before")
	if retry := f.pass(q, "all"); retry.Slot == r.Slot || read(t, retry.Log) != "before" {
		t.Fatalf("wrong projection after recovery: %+v", retry)
	}
}

func TestLFSGitConfigurationFollowsCheckout(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	f := newFixture(t, "sha1", `[checks.all]
command=["sh","-ec","git config --local --list; git diff --exit-code"]
`)
	f.write(".gitattributes", "*.txt -text\n")
	plain := f.pin()
	f.write(".gitattributes", assetRule)
	f.lfsFile("test.bin", "before")
	expanded := f.pin()
	cold := f.pass(plain, "all")
	f.pass(expanded, "all")
	warm := f.pass(plain, "all")
	if cold.Slot != warm.Slot || read(t, cold.Log) != read(t, warm.Log) {
		t.Fatal("ordinary checkout inherited Git LFS settings")
	}
}

func TestLFSGitFSCKOnReuse(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	f := newFixture(t, "sha1", `[checks.all]
command=["git","lfs","fsck"]
`)
	f.write(".gitattributes", assetRule)
	rulesOnly := f.pin()
	f.write("empty.bin", "")
	empty := f.pin()
	f.lfsFile("test.bin", "before")
	f.lfsFile("duplicate.bin", "before")
	pin := f.pin()
	for _, q := range []Request{rulesOnly, empty, pin, pin, empty, rulesOnly} {
		if r := f.pass(q, "all"); r.Slot != 1 {
			t.Fatalf("slot not reused: %+v", r)
		}
	}
}

func TestLFSHelperPath(t *testing.T) {
	helper, err := exec.LookPath("git-lfs")
	if err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	f := newFixture(t, "sha1", `[checks.all]
command=["git","diff","--exit-code"]
`)
	f.write(".gitattributes", assetRule)
	f.lfsFile("test.bin", "image")
	q := f.pin()
	dir := filepath.Join(t.TempDir(), "tool's 100%full")
	must(t, os.Mkdir(dir, 0700))
	must(t, os.Symlink(helper, filepath.Join(dir, "git-lfs")))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	f.pass(q, "all")
}

func TestOptionalLFSHelperChangesRuntimeIdentity(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["git","diff","--exit-code"]
`)
	pin := f.pin()
	gitPath, err := exec.LookPath("git")
	must(t, err)
	dir := t.TempDir()
	must(t, os.Symlink(gitPath, filepath.Join(dir, "git")))
	t.Setenv("PATH", dir)
	absent := f.request(pin, "all").Recipe
	f.pass(pin, "all")

	// Keep PATH fixed while the optional tool appears, changes bytes
	// and disappears. Admission must only fingerprint the helper.
	path := filepath.Join(dir, "git-lfs")
	write(t, path, "#!/bin/sh\nexit 10\n")
	must(t, os.Chmod(path, 0755))
	if err := absent.Validate(); err == nil {
		t.Fatal("installing Git LFS left an old recipe current")
	}
	original := f.request(pin, "all").Recipe
	info, err := os.Stat(path)
	must(t, err)
	write(t, path, "#!/bin/sh\nexit 11\n")
	must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
	if err := original.Validate(); err == nil {
		t.Fatal("changed Git LFS bytes left an old recipe current")
	}
	changed := f.request(pin, "all").Recipe
	must(t, os.Remove(path))
	if err := changed.Validate(); err == nil {
		t.Fatal("removing Git LFS left an old recipe current")
	}
	must(t, absent.Validate())
}
