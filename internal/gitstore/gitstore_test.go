package gitstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fixture struct {
	t               testing.TB
	root, dir, base string
	repo            *Repo
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func run(t testing.TB, dir string, args ...string) string {
	t.Helper()
	out, err := (command{dir: dir}).line(args...)
	if err != nil {
		t.Fatalf("%s: %v", args[0], err)
	}
	return out
}

func read(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	must(t, err)
	return data
}

func (f *fixture) write(path, value string) {
	f.t.Helper()
	name := filepath.Join(f.root, path)
	must(f.t, os.MkdirAll(filepath.Dir(name), 0o755))
	must(f.t, os.WriteFile(name, []byte(value), 0o644))
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	return run(f.t, f.root, args...)
}

func newFixture(t testing.TB, format string) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, dir: dir, root: filepath.Join(dir, "source project")}
	must(t, os.Mkdir(f.root, 0o700))
	f.git("init", "-q", "-b", "main", "--template=", "--object-format="+format)
	for path, value := range map[string]string{
		"auth": "old-api\n", "dashboard": "exit 0\n", "other": "untouched\n",
		"human": "original\n", ".gitignore": "cache/\n",
		"src/file": "top\n" + strings.Repeat("middle\n", 50) + "bottom\n",
	} {
		f.write(path, value)
	}
	f.git("add", ".")
	f.git("commit", "-qm", "base")
	f.discover()
	return f
}

func (f *fixture) discover() {
	f.t.Helper()
	r, err := Discover(filepath.Join(f.root, "src"))
	must(f.t, err)
	f.repo = r
	f.repo.Store = filepath.Join(f.dir, "private store.git")
	f.base, err = r.Head()
	must(f.t, err)
}

func (f *fixture) init() {
	f.t.Helper()
	must(f.t, f.repo.Init(f.base))
	must(f.t, f.repo.Verify(f.base))
}

func (f *fixture) capture(path string) Captured {
	f.t.Helper()
	c, err := f.repo.Capture(path)
	must(f.t, err)
	return c
}

func (f *fixture) checkpoint(parent string, paths ...string) string {
	f.t.Helper()
	selection := make(map[string]Captured)
	for _, path := range paths {
		selection[path] = f.capture(path)
	}
	oid, err := f.repo.Commit(parent, selection, "task change")
	must(f.t, err)
	must(f.t, f.repo.Pin(oid))
	return oid
}

func TestPrivateHistory(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.write("human", "staged\n")
			f.git("add", "--", "human")
			f.write("human", "unstaged\n")
			f.write("other", "W3 draft\n")
			f.write("cache/ignored", "generated\n")
			f.write("new file", "external\n")
			before := read(t, filepath.Join(f.repo.GitDir, "index"))
			refs := f.git("show-ref")
			index, err := f.repo.IndexDigest()
			must(t, err)
			f.init()
			r := f.repo
			if r.Format != format || r.Root != f.root {
				t.Fatalf("checkout = %#v", r)
			}
			changes, err := r.Changes()
			must(t, err)
			if !reflect.DeepEqual(changes, map[string]string{"human": "MM", "other": " M", "new file": "??"}) {
				t.Fatalf("changes = %q", changes)
			}
			if r.CheckIndex(f.base, []string{"human"}) == nil {
				t.Fatal("allowed staging over a pre-existing change")
			}
			must(t, r.CheckIndex(f.base, []string{"auth", "dashboard"}))
			must(t, r.CheckPaths([]string{"auth", "dashboard", "tests/new file"}))
			if r.CheckPaths([]string{"cache/new"}) == nil {
				t.Fatal("allowed ignored addition")
			}
			f.write("auth", "new-api\n")
			a := f.checkpoint(f.base, "auth")
			f.write("dashboard", "grep -qx new-api auth\n")
			b := f.checkpoint(f.base, "dashboard")
			both, err := r.Compose(f.base, []string{a, b})
			must(t, err)
			must(t, r.Validate(a, both, map[string]Captured{"dashboard": f.capture("dashboard")}))
			must(t, r.Pin(both))
			again, err := r.Compose(f.base, []string{a, b, a})
			must(t, err)
			if both != again {
				t.Fatalf("nondeterministic composition %s != %s", both, again)
			}
			for rev, expected := range map[string]string{f.base: "old-api", a: "new-api", b: "old-api", both: "new-api"} {
				must(t, r.Verify(rev))
				if got := run(t, r.Store, "show", rev+":auth"); got != expected {
					t.Fatalf("auth %s = %s", rev, got)
				}
				if run(t, r.Store, "show", rev+":human") != "original" || run(t, r.Store, "show", rev+":other") != "untouched" {
					t.Fatal("foreign draft leaked")
				}
			}
			upper, err := r.Replay(f.base, b, a, "dashboard on auth")
			must(t, err)
			must(t, r.Pin(upper))
			tree, err := r.Tree(upper)
			must(t, err)
			combined, err := r.Tree(both)
			must(t, err)
			if tree != combined {
				t.Fatal("restack changed the projection")
			}
			stacked, err := r.Compose(f.base, []string{a, upper})
			must(t, err)
			if stacked != upper {
				t.Fatal("redundant ancestor retained")
			}
			paths, err := r.DiffPaths(a, upper)
			must(t, err)
			if !reflect.DeepEqual(paths, []string{"dashboard"}) {
				t.Fatalf("restack changed %q", paths)
			}
			chain, err := r.FirstParentChain(f.base, upper)
			must(t, err)
			if !reflect.DeepEqual(chain, []string{a, upper}) {
				t.Fatalf("chain = %q", chain)
			}
			if _, err := r.FirstParentChain(f.base, both); err == nil {
				t.Fatal("merge accepted for delivery")
			}
			f.write("auth", "changed-api\n")
			next := f.checkpoint(a, "auth")
			replayed, err := r.Replay(a, upper, next, "reapply")
			must(t, err)
			if run(t, r.Store, "show", replayed+":auth") != "changed-api" || run(t, r.Store, "show", upper+":auth") != "new-api" {
				t.Fatal("restack lost current or previous state")
			}
			if _, err := r.Compose(f.base, []string{a, next}); err != nil {
				t.Fatal(err)
			}
			after, err := r.IndexDigest()
			must(t, err)
			if index != after || !bytes.Equal(before, read(t, filepath.Join(r.GitDir, "index"))) ||
				f.git("show-ref") != refs || f.git("rev-parse", "HEAD") != f.base ||
				f.git("show", ":human") != "staged" || string(read(t, filepath.Join(f.root, "human"))) != "unstaged\n" {
				t.Fatal("live Git or human bytes changed")
			}
			if run(t, r.Store, "remote") != "" {
				t.Fatal("private store has a remote")
			}
		})
	}
}

func TestModesNamesAndSelection(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	names := []string{"src/a space", "src/a\nnewline", "src/b\tname", "src/🏁", "-leading", ":(glob)*", "*", "src/empty"}
	for _, p := range names {
		content := "payload " + p + "\x00"
		if p == "src/empty" {
			content = ""
		}
		f.write(p, content)
	}
	must(t, r.CheckPaths(names))
	must(t, os.Chmod(filepath.Join(f.root, "auth"), 0o755))
	must(t, os.Remove(filepath.Join(f.root, "dashboard")))
	names = append(names, "auth", "dashboard")
	rev := f.checkpoint(f.base, names...)
	entries, err := r.Entries(rev, names)
	must(t, err)
	if len(entries) != len(names)-1 || entries["auth"].Mode != "100755" || entries["dashboard"] != (Entry{}) {
		t.Fatalf("entries = %v", entries)
	}
	for _, path := range names {
		c := f.capture(path)
		if entries[path] != c.Entry {
			t.Fatalf("%q: entry mismatch", path)
		}
		if c.Mode == "" {
			continue
		}
		blob, err := r.Blob(c.OID)
		must(t, err)
		if !bytes.Equal(blob, c.Data) {
			t.Fatalf("blob differs for %q", path)
		}
	}
	literal, err := r.Entries(rev, []string{"*"})
	must(t, err)
	if len(literal) != 1 || literal["*"].OID == "" {
		t.Fatal("glob expanded")
	}
	if _, err := r.Commit(rev, map[string]Captured{}, "empty"); err == nil {
		t.Fatal("empty commit")
	}
	if _, err := r.Commit(rev, map[string]Captured{"auth": f.capture("auth")}, "unchanged"); err == nil {
		t.Fatal("empty change")
	}
	f.write("auth", "new secret")
	c := f.capture("auth")
	trace, err := json.Marshal(c)
	must(t, err)
	if bytes.Contains(trace, c.Data) || bytes.Contains(trace, []byte("Data")) {
		t.Fatal("serialized bytes")
	}
	c.Data[0] ^= 1
	if _, err := r.Commit(rev, map[string]Captured{"auth": c}, "different"); err == nil {
		t.Fatal("accepted mutated frozen content")
	}
	if err := r.Validate(f.base, rev, map[string]Captured{"auth": f.capture("auth")}); err == nil {
		t.Fatal("extra paths accepted")
	}
}

func TestSameFileContaminationAndConflict(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	f.write("src/file", "A-only\n"+strings.Repeat("middle\n", 50)+"bottom\n")
	a := f.checkpoint(f.base, "src/file")
	f.write("src/file", "A-only\n"+strings.Repeat("middle\n", 50)+"B-only\n")
	wrong := f.checkpoint(f.base, "src/file")
	// Negative control. Git's clean merge alone cannot detect that B
	// inherited A's edit. The admission layer compares the three entries.
	if _, err := r.Compose(f.base, []string{a, wrong}); err != nil {
		t.Fatal(err)
	}
	task, err := r.Entries(f.base, []string{"src/file"})
	must(t, err)
	integrated, err := r.Entries(a, []string{"src/file"})
	must(t, err)
	if task["src/file"] == integrated["src/file"] {
		t.Fatal("invalid negative control")
	}
	if _, err := r.Replay(f.base, wrong, a, "copy"); !errors.Is(err, ErrConflict) {
		t.Fatalf("overlap accepted: %v", err)
	}
	good := f.checkpoint(a, "src/file")
	diff, err := r.Diff(a, good, nil)
	must(t, err)
	if !strings.Contains(diff, "+B-only") || strings.Contains(diff, "+A-only") {
		t.Fatalf("contaminated diff: %q", diff)
	}
	f.write("src/file", "conflicting version\n")
	conflict := f.checkpoint(f.base, "src/file")
	if oid, err := r.Compose(f.base, []string{a, conflict}); oid != "" || !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "src/file") {
		t.Fatalf("expected conflict, got %s %v", oid, err)
	}
	if got := string(read(t, filepath.Join(f.root, "src/file"))); got != "conflicting version\n" {
		t.Fatal("merge touched live file")
	}
}

func TestCheckDigest(t *testing.T) {
	f := newFixture(t, "sha1")
	before, err := f.repo.IndexDigest()
	must(t, err)
	f.write("auth", "edited")
	after, err := f.repo.IndexDigest()
	must(t, err)
	if before != after {
		t.Fatal("unstaged edit changed index digest")
	}
	f.git("add", "auth")
	staged, err := f.repo.IndexDigest()
	must(t, err)
	if before == staged {
		t.Fatal("staged edit did not change digest")
	}
	f.git("update-index", "--assume-unchanged", "auth")
	if _, err := f.repo.IndexDigest(); err == nil {
		t.Fatal("hidden entry accepted")
	}
}

func FuzzParseTree(f *testing.F) {
	f.Add([]byte("100644 blob " + strings.Repeat("a", 40) + "\tname\x00"))
	f.Add([]byte("100644 blob " + strings.Repeat("b", 40) + "\t.git/config\x00"))
	f.Add([]byte("160000 commit " + strings.Repeat("f", 40) + "\tsubmodule\x00"))
	f.Add([]byte("truncated"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		r := Repo{Format: "sha1"}
		entries, err := r.ParseTree(raw)
		if err != nil {
			return
		}
		for path, e := range entries {
			if err := validateName(path); err != nil || !validOID(e.OID) || len(e.OID) != 40 {
				t.Errorf("invalid entry %q %#v", path, e)
			}
			if !bytes.Contains(raw, []byte(fmt.Sprintf("%s blob %s\t%s\x00", e.Mode, e.OID, path))) {
				t.Error("accepted noncanonical entry")
			}
		}
	})
}

func TestBlobIdentity(t *testing.T) {
	want := sha256.Sum256([]byte("blob 1\x00a"))
	oid, err := blobID("sha256", []byte("a"))
	must(t, err)
	if oid != fmt.Sprintf("%x", want) {
		t.Fatal(oid)
	}
}
