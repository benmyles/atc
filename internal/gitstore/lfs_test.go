package gitstore

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func payload(data string) LFSObject {
	return LFSObject{fmt.Sprintf("%x", sha256.Sum256([]byte(data))), int64(len(data))}
}

func TestLFSExactPointers(t *testing.T) {
	o := payload("asset")
	p := string(o.pointer())
	for _, bad := range []string{strings.TrimSuffix(p, "\n"), p + "\n", strings.Replace(p, "size 5", "size 05", 1), strings.Replace(p, "size 5", "size -1", 1), strings.ToUpper(p), strings.Replace(p, o.OID, strings.Repeat(".", 64), 1), strings.Replace(p, "oid ", "ext-0-sample sha256:"+o.OID+"\noid ", 1)} {
		if _, err := parsePointer([]byte(bad)); err == nil {
			t.Fatal("accepted noncanonical pointer")
		}
	}
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.write("sub/.gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
			f.write("sub/ordinary", p)
			f.write("sub/a b\n.bin", p)
			f.write("sub/empty.bin", "")
			f.git("add", "sub")
			f.git("commit", "-qm", "pointers")
			f.discover()
			r := f.repo
			if err := r.Init(f.base); !errors.Is(err, ErrUnsupportedCheckout) || !strings.Contains(err.Error(), o.OID) {
				t.Fatalf("missing pointer: %v", err)
			}
			cache := filepath.Join(f.dir, "cache")
			f.git("config", "lfs.storage", cache)
			name := o.path(cache)
			must(t, os.MkdirAll(filepath.Dir(name), 0700))
			must(t, os.WriteFile(name, []byte("wrong"), 0600))
			if err := r.Init(f.base); !errors.Is(err, ErrUnsupportedCheckout) {
				t.Fatalf("corrupt pointer: %v", err)
			}
			must(t, os.WriteFile(name, []byte("asset"), 0600))
			f.init()
			must(t, os.Remove(name))
			objects, err := r.LFSObjects(f.base)
			must(t, err)
			if len(objects) != 1 || objects["sub/a b\n.bin"] != o {
				t.Fatal(objects)
			}
			if got := string(read(t, o.path(r.media()))); got != "asset" {
				t.Fatal(got)
			}
			f.write("sub/a b\n.bin", "asset")
			c := f.capture("sub/a b\n.bin")
			if c.Pointer || c.LFS == nil || *c.LFS != o || string(c.Data) != p {
				t.Fatal(c.Entry)
			}
			if changes, err := r.Changes(); err != nil || len(changes) != 0 {
				t.Fatal(changes, err)
			}
			must(t, os.Remove(o.path(r.media())))
			if r.Verify(f.base) == nil || r.Pin(f.base) == nil || r.Fsck() == nil {
				t.Fatal("credited missing payload")
			}
		})
	}
}

func TestLFSStreamingAndRaces(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	file, err := os.Create(filepath.Join(f.root, "large.bin"))
	must(t, err)
	must(t, file.Truncate(maxFile+5))
	must(t, file.Close())
	r := f.repo
	c, err := r.ReadCapture("large.bin")
	must(t, err)
	if c.Content != nil || len(c.Data) > pointerLimit || c.LFS == nil || c.LFS.Size != maxFile+5 {
		t.Fatal("expected bounded pointer capture")
	}
	files := map[string]Captured{"large.bin": c, ".gitattributes": f.capture(".gitattributes")}
	if _, err = r.Commit(f.base, map[string]Captured{"large.bin": c}, "missing rule"); err == nil {
		t.Fatal("accepted an unselected rule")
	}
	rev, err := r.Commit(f.base, files, "large")
	must(t, err)
	must(t, r.Pin(rev))
	f.write("new.bin", "edited")
	stale := f.capture("new.bin")
	f.write("new.bin", "change")
	if _, err := r.Commit(rev, map[string]Captured{"new.bin": stale}, "race"); err == nil {
		t.Fatal("accepted stale LFS payload")
	}
	if _, err := os.Stat(stale.LFS.path(r.media())); !os.IsNotExist(err) {
		t.Fatal("retained wrong payload")
	}
	f.write(".gitattributes", "")
	if _, err = r.Commit(rev, map[string]Captured{".gitattributes": f.capture(".gitattributes")}, "drop rule"); err == nil {
		t.Fatal("removed tracking without owning content")
	}
}

func TestLFSNoDriverExecution(t *testing.T) {
	f := newFixture(t, "sha1")
	f.git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	f.git("config", "filter.lfs.process", "git-lfs filter-process")
	f.git("config", "filter.lfs.required", "true")
	f.write(".gitattributes", "auth filter=lfs\n")
	trap := filepath.Join(f.dir, "called")
	must(t, os.WriteFile(filepath.Join(f.dir, "git-lfs"), []byte("#!/bin/sh\ntouch '"+trap+"'\nexit 1\n"), 0700))
	t.Setenv("PATH", f.dir+":"+os.Getenv("PATH"))
	f.init()
	f.write("auth", "new draft")
	_, err := f.repo.ReportedChanges()
	must(t, err)
	_, err = f.repo.Changes()
	must(t, err)
	if _, err = os.Stat(trap); !os.IsNotExist(err) {
		t.Fatal("ran external driver")
	}
	f.git("config", "filter.lfs.process", "git-lfs filter-process; exit 1")
	if _, err = f.repo.Changes(); !errors.Is(err, ErrUnsupportedCheckout) {
		t.Fatal(err)
	}
}

func TestLFSListCacheCannotHideDamage(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("example.bin", "sample")
	rev := f.checkpoint(f.base, ".gitattributes", "example.bin")
	r := f.repo
	list := r.mediaListPath(rev)
	if objects, ok := r.cachedMediaList(rev); !ok || objects["example.bin"] != payload("sample") {
		t.Fatal("cache missed")
	}
	must(t, os.Remove(payload("sample").path(r.media())))
	for _, data := range [][]byte{read(t, r.mediaListPath(f.base)), []byte("truncated"), nil} {
		if data == nil {
			must(t, os.Remove(list))
		} else {
			must(t, os.WriteFile(list, data, 0600))
		}
		if r.Verify(rev) == nil {
			t.Fatal("cache hid missing media")
		}
	}
}

// Several revisions share one large payload. Both paths must detect media
// corruption. Isolate manifest discovery from fixture creation.
func BenchmarkLFSAudit(b *testing.B) {
	f := newFixture(b, "sha1")
	f.init()
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	const size = 8 << 20
	f.write("asset.bin", strings.Repeat("x", size))
	ids := []string{f.checkpoint(f.base, ".gitattributes", "asset.bin")}
	for i := 0; i < 7; i++ {
		f.write("other", fmt.Sprint(i))
		ids = append(ids, f.checkpoint(ids[len(ids)-1], "other"))
	}
	for _, cached := range []bool{true, false} {
		if !cached {
			for _, id := range ids {
				must(b, os.Remove(f.repo.mediaListPath(id)))
			}
		}
		b.Run(fmt.Sprintf("cached=%v", cached), func(b *testing.B) {
			b.SetBytes(size)
			for b.Loop() {
				broken, err := f.repo.AuditPins(ids)
				must(b, err)
				if len(broken) > 0 {
					b.Fatal("lost pin")
				}
			}
		})
	}
}
