package gitstore

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// After pruning the ordinary cache, a shared payload may only be expanded
// at one path. The other paths can still be pointers or have unrelated edits.
func TestLFSImportSharedPayload(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			o := payload("original")
			f.write(".gitattributes", "*.bin filter=lfs -text\n")
			for _, path := range []string{"a.bin", "b.bin", "c.bin", "d.bin"} {
				f.write(path, string(o.pointer()))
			}
			f.git("add", ".")
			f.git("commit", "-qm", "shared pointers")
			f.discover()
			r := f.repo
			f.write("a.bin", "modified") // Same size, different content.
			must(t, os.Remove(filepath.Join(f.root, "b.bin")))
			if err := r.Init(f.base); !errors.Is(err, ErrUnsupportedCheckout) {
				t.Fatalf("accepted unavailable media: %v", err)
			}
			f.write("c.bin", "original")
			objects, err := r.InspectCheckout(f.base)
			must(t, err)
			if len(objects) != 4 {
				t.Fatal("inspection lost duplicate paths")
			}
			f.init()
			if got := string(read(t, o.path(r.media()))); got != "original" {
				t.Fatal("wrong bytes retained")
			}
			if _, err := os.Stat(o.path(filepath.Join(r.CommonDir, "lfs"))); !os.IsNotExist(err) {
				t.Fatal("ordinary media cache changed")
			}
			if got := string(read(t, filepath.Join(f.root, "a.bin"))); got != "modified" {
				t.Fatal("live edit changed")
			}
			must(t, os.Remove(filepath.Join(f.root, "c.bin")))
			must(t, r.CheckCheckout(f.base))
			must(t, r.Verify(f.base))
		})
	}
}

func TestLFSImportRejectsPrivateStorageAlias(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("asset.bin", string(payload("data").pointer()))
	f.git("add", ".")
	f.git("commit", "-qm", "pointer")
	rev, err := r.Head()
	must(t, err)
	f.write("asset.bin", "data")
	f.git("config", "lfs.storage", r.media())
	if err := r.Import(f.root, rev); err == nil {
		t.Fatal("import accepted an ordinary cache inside private storage")
	}
	if r.Verify(rev) == nil {
		t.Fatal("installed a pin with overlapping storage")
	}
	f.git("config", "--unset", "lfs.storage")
	must(t, r.Import(f.root, rev))
	must(t, r.Verify(rev))
}

func TestLFSImportDistinguishesMissingAndDamagedCache(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			o := payload("original")
			f.write(".gitattributes", "*.bin filter=lfs -text\n")
			f.write("asset.bin", string(o.pointer()))
			f.git("add", ".")
			f.git("commit", "-qm", "pointer")
			f.discover()
			r := f.repo
			storage, err := r.LFSStorage()
			must(t, err)
			file := o.path(storage)
			check := func(want string, missing bool) {
				t.Helper()
				objects, err := r.InspectCheckout(f.base)
				if objects["asset.bin"] != o || !errors.Is(err, ErrUnsupportedCheckout) ||
					!strings.Contains(err.Error(), o.OID) || !strings.Contains(err.Error(), "asset.bin") ||
					!strings.Contains(err.Error(), want) || strings.Contains(strings.ToLower(err.Error()), "fetch") != missing {
					t.Errorf("expected %q for missing=%v, got %v", want, missing, err)
				}
			}
			check("missing", true)
			f.git("config", "lfs.storage", r.media())
			if objects, err := r.InspectCheckout(f.base); objects["asset.bin"] != o || !errors.Is(err, ErrUnsupportedCheckout) {
				t.Fatalf("lost media count or accepted overlapping storage: %v", err)
			}
			f.git("config", "--unset", "lfs.storage")
			must(t, os.MkdirAll(filepath.Dir(file), 0700))
			must(t, os.WriteFile(file, []byte("bad"), 0600))
			check("size", false)
			must(t, os.WriteFile(file, []byte("modified"), 0600))
			check("SHA-256", false)
			if err := r.Init(f.base); err == nil || !strings.Contains(err.Error(), "SHA-256") {
				t.Fatalf("init lost the cache diagnosis: %v", err)
			}
			must(t, os.WriteFile(file, []byte("original"), 0600))
			f.init()
			must(t, os.Remove(file))
			must(t, r.CheckCheckout(f.base))
			must(t, os.WriteFile(o.path(r.media()), []byte("modified"), 0600))
			check("private Git LFS", false)
		})
	}
}

func TestResolveLFSStorage(t *testing.T) {
	f := newFixture(t, "sha1")
	r := f.repo
	outside := filepath.Join(f.dir, "external cache")
	for setting, want := range map[string]string{
		"":              filepath.Join(r.CommonDir, "lfs"),
		"alternate":     filepath.Join(r.CommonDir, "alternate"),
		outside:         outside,
		outside + "/":   outside,
		outside + "/./": outside,
	} {
		if got, err := r.ResolveLFSStorage(setting); err != nil || got != want {
			t.Errorf("resolve %q: got %q, %v, want %q", setting, got, err, want)
		}
	}
	for _, bad := range []string{
		"../live", r.media(), r.Store, f.dir, "bad\nname", "bad\x00name", "bad\n/../cache",
		r.Store + " ", r.media() + "/", ".", "objects/media", "refs/cache",
	} {
		if _, err := r.ResolveLFSStorage(bad); err == nil {
			t.Errorf("accepted storage %q", bad)
		}
	}
}

func TestLFSStorageImportWithTrailingSlash(t *testing.T) {
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("Git LFS interoperability needs git-lfs")
	}
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			const content = "asset in custom storage\n"
			o := payload(content)
			cache := filepath.Join(f.dir, "shared cache")
			f.git("config", "lfs.storage", cache+"/")
			pointer, err := (command{dir: f.root, input: []byte(content)}).run("lfs", "clean", "--", "asset.bin")
			must(t, err)
			if string(pointer) != string(o.pointer()) || string(read(t, o.path(cache))) != content {
				t.Fatal("unexpected Git LFS clean output or cache location")
			}
			f.write(".gitattributes", "*.bin filter=lfs -text\n")
			f.write("asset.bin", string(pointer))
			f.git("add", ".")
			f.git("commit", "-qm", "pointer with custom storage")
			f.discover()
			f.init()
			must(t, os.Remove(o.path(cache)))
			must(t, f.repo.Verify(f.base))
			if string(read(t, filepath.Join(f.root, "asset.bin"))) != string(pointer) {
				t.Fatal("import replaced the live pointer")
			}
		})
	}
}

func TestLFSStorageObjectDirectoryCannotOverlapCheckout(t *testing.T) {
	dir := t.TempDir()
	r := &Repo{Root: filepath.Join(dir, "objects")}
	r.CommonDir = filepath.Join(r.Root, ".git")
	// The storage setting is outside the checkout, but Git LFS appends
	// "objects" before selecting the two payload subdirectories.
	if _, err := r.ResolveLFSStorage(dir); err == nil {
		t.Fatal("ordinary media could be written into the live checkout")
	}
	if _, err := r.ResolveLFSStorage(""); err != nil {
		t.Fatal(err)
	}
}

func TestLFSRejectsNoncanonicalWorkingPointers(t *testing.T) {
	f := newFixture(t, "sha1")
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	pointer := string(payload("sample").pointer())
	for _, data := range []string{
		string(payload("").pointer()),
		" \n" + pointer,
		strings.Replace(pointer, "git-lfs.github.com", "hawser.github.com", 1),
	} {
		f.write("data.bin", data)
		if _, err := f.repo.Capture("data.bin"); !errors.Is(err, ErrUnsupportedCheckout) {
			t.Error("noncanonical pointer accepted or wrapped as another payload")
		}
	}
	f.write("data.bin", "")
	if c := f.capture("data.bin"); c.LFS != nil || c.OID == "" {
		t.Fatal("ordinary empty blob lost")
	}
	f.write("data.bin", pointer)
	if c := f.capture("data.bin"); c.LFS == nil || !c.Pointer {
		t.Fatal("canonical pointer lost")
	}
}

func TestLFSRejectsNestedPointerMedia(t *testing.T) {
	f := newFixture(t, "sha1")
	inner := string(payload("original").pointer())
	o := payload(inner)
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("data.bin", string(o.pointer()))
	f.git("add", ".")
	f.git("commit", "-qm", "pointer to another pointer")
	f.discover()
	cache, err := f.repo.LFSStorage()
	must(t, err)
	name := o.path(cache)
	must(t, os.MkdirAll(filepath.Dir(name), 0700))
	must(t, os.WriteFile(name, []byte(inner), 0600))
	if err := f.repo.Init(f.base); !errors.Is(err, ErrUnsupportedCheckout) {
		t.Fatalf("accepted media that cannot round trip through a checkout: %v", err)
	}
}

type moveMediaOnWrite func()

func (move moveMediaOnWrite) Write(p []byte) (int, error) {
	move()
	return len(p), nil
}

func TestLFSDetectsMediaDirectoryReplacement(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("data.bin", "original")
	rev := f.checkpoint(f.base, ".gitattributes", "data.bin")
	r := f.repo
	o := payload("original")
	dir := filepath.Dir(o.path(r.media()))
	// Renaming a parent preserves the payload descriptor and its timestamps.
	// The retained path must still refer to the same object after reading.
	move := moveMediaOnWrite(func() {
		must(t, os.Rename(dir, dir+".saved"))
		must(t, os.Mkdir(dir, 0700))
		must(t, os.WriteFile(o.path(r.media()), []byte("modified"), 0600))
	})
	if err := r.WriteLFS(o, move); err == nil {
		t.Error("verified a displaced object")
	}
	must(t, os.Remove(o.path(r.media())))
	must(t, os.Remove(dir))
	must(t, os.Rename(dir+".saved", dir))
	must(t, r.Verify(rev))
}

func TestLFSPrivateMediaRequiresIndependentFile(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("a.bin", "sample")
	rev := f.checkpoint(f.base, ".gitattributes", "a.bin")
	r := f.repo
	o := payload("sample")
	alias := filepath.Join(f.dir, "alias")
	ordinary := filepath.Join(f.dir, "ordinary")
	must(t, os.Link(o.path(r.media()), alias))
	if r.Verify(rev) == nil {
		t.Error("verified a shared private payload")
	}
	if err := r.ExportLFS(ordinary, o); err == nil {
		t.Error("exported a shared private payload")
	}
	must(t, os.MkdirAll(filepath.Dir(o.path(ordinary)), 0700))
	must(t, os.Link(o.path(r.media()), o.path(ordinary)))
	if err := r.ExportLFS(ordinary, o); err == nil {
		t.Error("accepted ordinary cache linked to private payload")
	}
	must(t, os.Remove(o.path(ordinary)))
	f.write("b.bin", "sample")
	if _, err := r.Commit(rev, map[string]Captured{"b.bin": f.capture("b.bin")}, "reuse"); err == nil {
		t.Error("reused a shared private payload")
	}
	must(t, os.Remove(alias))
	must(t, r.Verify(rev))
	must(t, r.ExportLFS(ordinary, o))
	// Git LFS local transfers may hard-link two ordinary caches.
	must(t, os.Link(o.path(ordinary), alias))
	must(t, o.WriteTo(ordinary, io.Discard))
	must(t, r.ExportLFS(ordinary, o))
	must(t, r.Verify(rev))
}

func TestLFSAuditSharesFailuresOnlyWithinBatch(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write(".gitattributes", "*.bin filter=lfs -text\n")
	f.write("a.bin", "original")
	rev := f.checkpoint(f.base, ".gitattributes", "a.bin")
	r := f.repo
	o := payload("original")
	name := o.path(r.media())
	must(t, os.WriteFile(name, []byte("modified"), 0600))
	checked := mediaAudit{}
	if err := r.verifyMedia(rev, checked); !errors.Is(err, errMissingMedia) {
		t.Fatal("missed corrupt media", err)
	}
	must(t, os.WriteFile(name, []byte("original"), 0600))
	if err := r.verifyObjects(map[string]LFSObject{"b.bin": o}, checked); !errors.Is(err, errMissingMedia) || !strings.Contains(err.Error(), "b.bin") {
		t.Error("re-read corrupt shared media within the same batch or lost path context", err)
	}
	must(t, r.Verify(rev))
}

// A pointer preview must distinguish missing media from a malformed
// cache entry or an invalid storage setting. Only absence calls for a fetch.
func TestLFSPointerPreviewExplainsOrdinaryCacheFailures(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.init()
			r := f.repo
			o := payload("cobalt\n")
			storage, err := r.LFSStorage()
			must(t, err)
			file := o.path(storage)
			check := func(want string, missing bool) {
				t.Helper()
				_, move := r.PointerMoveOID(o)
				for _, err := range []error{r.CheckLFSPointer("color.bin", o), move} {
					if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(strings.ToLower(err.Error()), "fetch") != missing {
						t.Fatalf("expected %q (missing %t), got %v", want, missing, err)
					}
				}
			}
			check(o.OID, true)
			f.git("config", "lfs.storage", r.media())
			check("overlap", false)
			f.git("config", "--unset", "lfs.storage")
			must(t, os.MkdirAll(filepath.Dir(file), 0700))
			must(t, os.WriteFile(file, []byte("short"), 0600))
			check("size", false)
			must(t, os.WriteFile(file, []byte("silver\n"), 0600))
			check("SHA-256", false)
			must(t, os.WriteFile(file, []byte("cobalt\n"), 0600))
			must(t, r.CheckLFSPointer("color.bin", o))
			got, err := r.PointerMoveOID(o)
			must(t, err)
			want, err := blobID(format, []byte("cobalt\n"))
			must(t, err)
			if got != want {
				t.Fatalf("wrong move blob ID %s", got)
			}
			if _, err := os.Stat(o.path(r.media())); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preview populated private media: %v", err)
			}
			// A healthy ordinary object cannot mask corruption in private history.
			private := o.path(r.media())
			must(t, os.MkdirAll(filepath.Dir(private), 0700))
			must(t, os.WriteFile(private, []byte("silver\n"), 0600))
			check("private Git LFS", false)
			must(t, os.WriteFile(private, []byte("cobalt\n"), 0600))
			must(t, os.Remove(file))
			must(t, r.CheckLFSPointer("color.bin", o))
			_, err = r.PointerMoveOID(o)
			must(t, err)
		})
	}
}
