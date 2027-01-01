package gitstore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateObjectFanoutCannotRedirectWrites(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	f.write("auth", "private draft")
	c := f.capture("auth")
	dir := filepath.Join(r.Store, "objects", c.OID[:2])
	must(t, os.MkdirAll(dir, 0700))
	other := filepath.Join(f.dir, "ordinary objects")
	must(t, os.Rename(dir, other))
	must(t, os.Symlink(other, dir))
	if _, err := r.Commit(f.base, map[string]Captured{"auth": c}, "draft"); err == nil {
		t.Error("stored a draft through a redirected object directory")
	}
	if _, err := os.Stat(filepath.Join(other, c.OID[2:])); !os.IsNotExist(err) {
		t.Error("draft escaped private storage")
	}
	must(t, os.Remove(dir))
	must(t, os.Rename(other, dir))
	must(t, r.Verify(f.base))
}

func TestPrivatePinCannotBorrowExternalRef(t *testing.T) {
	for _, path := range []string{"loose", "packed-refs"} {
		t.Run(path, func(t *testing.T) {
			f := newFixture(t, "sha1")
			f.init()
			r := f.repo
			ref := filepath.Join(r.Store, pinRef(f.base))
			if path == "packed-refs" {
				run(t, r.Store, "pack-refs", "--all")
				ref = filepath.Join(r.Store, path)
				must(t, r.Verify(f.base))
			}
			other := filepath.Join(f.dir, "outside")
			must(t, os.Rename(ref, other))
			must(t, os.Symlink(other, ref))
			if r.Verify(f.base) == nil {
				t.Error("accepted borrowed retention")
			}
			if r.Pin(f.base) == nil {
				t.Error("credited redirected pin")
			}
			if r.Fsck() == nil {
				t.Error("integrity check accepted redirected pin")
			}
			if target, err := os.Readlink(ref); err != nil || target != other {
				t.Fatal("silently replaced an unexpected pin")
			}
			must(t, os.Remove(ref))
			must(t, os.Rename(other, ref))
			must(t, r.Verify(f.base))
		})
	}
}

func TestFsckRejectsMisnamedPin(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write("auth", "task")
	rev := f.checkpoint(f.base, "auth")
	r := f.repo
	run(t, r.Store, "update-ref", pinRef(rev), f.base)
	if r.Fsck() == nil {
		t.Fatal("credited a reachable commit under the wrong pin")
	}
	run(t, r.Store, "update-ref", pinRef(rev), rev)
	must(t, r.Fsck())
}
