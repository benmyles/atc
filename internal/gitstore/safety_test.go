package gitstore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDiscoveryAndRedirectedEnvironment(t *testing.T) {
	f := newFixture(t, "sha1")
	work := filepath.Join(f.dir, "linked")
	f.git("worktree", "add", "--quiet", "--detach", work, f.base)
	for key, value := range map[string]string{
		"GIT_DIR": filepath.Join(f.root, ".git"), "GIT_COMMON_DIR": filepath.Join(f.root, ".git"),
		"GIT_WORK_TREE": f.root, "GIT_INDEX_FILE": filepath.Join(f.dir, "other-index"),
		"GIT_OBJECT_DIRECTORY":             filepath.Join(f.dir, "missing"),
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": filepath.Join(f.dir, "missing"),
		"GIT_CONFIG_COUNT":                 "1", "GIT_CONFIG_KEY_0": "core.worktree", "GIT_CONFIG_VALUE_0": f.root,
		"GIT_TRACE": filepath.Join(f.dir, "trace"), "GIT_NAMESPACE": "other",
		"GIT_AUTHOR_NAME": "untrusted", "GIT_COMMITTER_DATE": "malformed",
	} {
		t.Setenv(key, value)
	}
	r, err := Discover(work)
	must(t, err)
	if r.Root != work || r.CommonDir != f.repo.CommonDir || r.GitDir == f.repo.GitDir || r.Identity == f.repo.Identity {
		t.Fatalf("worktree identities %#v %#v", r, f.repo)
	}
	r.Store = filepath.Join(f.dir, "linked-private.git")
	before := read(t, filepath.Join(r.GitDir, "index"))
	mainBefore := read(t, filepath.Join(f.repo.GitDir, "index"))
	must(t, r.Init(f.base))
	must(t, r.Pin(f.base))
	if !bytes.Equal(before, read(t, filepath.Join(r.GitDir, "index"))) ||
		!bytes.Equal(mainBefore, read(t, filepath.Join(f.repo.GitDir, "index"))) {
		t.Fatal("import changed an index")
	}
	for _, p := range []string{"trace", "other-index"} {
		if _, err := os.Stat(filepath.Join(f.dir, p)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("inherited %q redirect", p)
		}
	}
	t.Setenv("PATH", f.dir)
	if _, err := Version(); err == nil {
		t.Fatal("reported Git available with empty PATH")
	}
	if _, err := Discover(work); err == nil {
		t.Fatal("discovery succeeded without Git")
	}
}

func TestDiscoveryRejectsReusedDirectory(t *testing.T) {
	f := newFixture(t, "sha1")
	before := f.repo
	must(t, os.Rename(f.root, filepath.Join(f.dir, "original")))
	must(t, os.Mkdir(f.root, 0o700))
	f.git("init", "-q", "-b", "main")
	after, err := Discover(f.root)
	must(t, err)
	if before.Identity == after.Identity {
		t.Fatal("new checkout inherited original identity")
	}
	if _, err := before.Capture("auth"); err == nil {
		t.Fatal("stale reference read replacement checkout")
	}
	if _, err := after.Head(); err == nil {
		t.Fatal("unborn HEAD accepted")
	}
}

func TestUnsafePathsAndIdentity(t *testing.T) {
	f := newFixture(t, "sha1")
	r := f.repo
	must(t, os.Symlink("auth", filepath.Join(f.root, "link")))
	must(t, os.Symlink("src", filepath.Join(f.root, "alias")))
	must(t, os.Symlink(f.dir, filepath.Join(f.root, "external")))
	must(t, os.Link(filepath.Join(f.root, "human"), filepath.Join(f.root, "hard")))
	must(t, unix.Mkfifo(filepath.Join(f.root, "pipe"), 0o600))
	must(t, os.MkdirAll(filepath.Join(f.root, "nested", ".git"), 0o700))
	must(t, os.MkdirAll(filepath.Join(f.root, "ordinary", ".git"), 0o700))
	must(t, os.Chmod(filepath.Join(f.root, "ordinary", ".git"), 0o555))
	if _, e := r.Capture("ordinary/test"); e == nil {
		t.Fatal("read-only directory without a mount accepted")
	}
	for _, path := range []string{"", ".", "..", "../other", "/.git", "a/../b", "c//d", ".git", "x/.GIT/foo", "git~1/foo",
		"link", "alias/file", "external/absent", "nested/file", "hard", "human", "pipe", "auth/child", "src",
		"bad\x00name", "\xff"} {
		if _, err := r.Capture(path); err == nil {
			t.Errorf("unsafe capture %q accepted", path)
		}
	}
	for _, path := range []string{"src/../auth", "alias/../auth", "../../outside", "../outside", "src/", ".git/index", "/tmp/outside", "alias/file"} {
		if _, err := r.Path(f.root, path); err == nil {
			t.Errorf("unsafe path %q accepted", path)
		}
	}
	for name, want := range map[string]string{"../auth": "auth", "./file": "src/file", "new": "src/new", filepath.Join(f.root, "new path"): "new path"} {
		got, err := r.Path(filepath.Join(f.root, "src"), name)
		must(t, err)
		if got != want {
			t.Errorf("%q canonicalized to %q", name, got)
		}
	}
	f.write("before", "data")
	first := f.capture("before")
	must(t, os.Rename(filepath.Join(f.root, "before"), filepath.Join(f.root, "after")))
	after := f.capture("after")
	if !first.SameAfterRename(after) {
		t.Fatal("rename changed non-ctime identity")
	}
	f.write("before", "data")
	replaced := f.capture("before")
	if first.SameAfterRename(replaced) || first.Identity == replaced.Identity || first.Entry != replaced.Entry {
		t.Fatal("replacement confused with rename")
	}
	if (Captured{}).SameAfterRename(Captured{}) {
		t.Fatal("absent files compared as same inode")
	}
	large, err := os.Create(filepath.Join(f.root, "too-large"))
	must(t, err)
	must(t, large.Truncate(maxFile+1))
	must(t, large.Close())
	if _, err := r.Capture("too-large"); err == nil {
		t.Fatal("oversized file accepted")
	}
}

func TestLocalCodeNeverRunsOnImport(t *testing.T) {
	f := newFixture(t, "sha1")
	trap := filepath.Join(f.dir, "triggered")
	script := filepath.Join(f.dir, "helper")
	must(t, os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+trap+"'\nexit 1\n"), 0o700))
	f.git("config", "core.fsmonitor", script)
	f.git("config", "core.hooksPath", f.dir)
	must(t, os.Symlink(script, filepath.Join(f.dir, "post-index-change")))
	must(t, os.Symlink(script, filepath.Join(f.dir, "reference-transaction")))
	f.write("auth", "modified")
	_, err := f.repo.Changes()
	must(t, err)
	f.init()
	f.git("config", "filter.unreviewed.clean", script)
	f.write(".gitattributes", "auth filter=unreviewed\n")
	if _, err := f.repo.Changes(); err == nil {
		t.Fatal("executing status with untrusted local filter")
	}
	if err := f.repo.CheckPaths([]string{"auth"}); err == nil {
		t.Fatal("untrusted filter accepted")
	}
	if _, err := os.Stat(trap); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("project code was executed")
	}
}

func TestUnsupportedHistoryAndAmbiguousImport(t *testing.T) {
	for _, attr := range []string{"filter=lfs", "ident", "working-tree-encoding=UTF-16", "eol=crlf"} {
		t.Run(attr, func(t *testing.T) {
			f := newFixture(t, "sha1")
			f.write(".gitattributes", "auth "+attr+"\n")
			f.git("add", ".gitattributes")
			f.git("commit", "-qm", "unsupported")
			f.discover()
			if err := f.repo.Init(f.base); err == nil {
				t.Fatal("unsupported transformation accepted")
			}
			if _, err := os.Stat(f.repo.Store); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("failed import installed a store")
			}
		})
	}
	t.Run("gitlink", func(t *testing.T) {
		f := newFixture(t, "sha1")
		f.git("update-index", "--add", "--cacheinfo", "160000", f.base, "module")
		f.git("commit", "-qm", "submodule")
		f.discover()
		if err := f.repo.Init(f.base); err == nil {
			t.Fatal("gitlink accepted")
		}
	})
	t.Run("symlink-outside-selection", func(t *testing.T) {
		f := newFixture(t, "sha1")
		must(t, os.Symlink("auth", filepath.Join(f.root, "unrelated")))
		f.git("add", "unrelated")
		f.git("commit", "-qm", "symlink")
		f.discover()
		f.init()
		if err := f.repo.CheckPaths([]string{"unrelated"}); err == nil {
			t.Fatal("symlink claim allowed")
		}
		f.write("auth", "safe")
		f.checkpoint(f.base, "auth")
	})
	t.Run("conflict", func(t *testing.T) {
		f := newFixture(t, "sha1")
		f.git("checkout", "-qb", "other")
		f.write("auth", "other\n")
		f.git("commit", "-qam", "other")
		f.git("checkout", "-q", "main")
		f.write("auth", "main\n")
		f.git("commit", "-qam", "main")
		if _, err := (command{dir: f.root}).run("merge", "other"); !exited(err, 1) {
			t.Fatalf("missing conflict: %v", err)
		}
		f.discover()
		if err := f.repo.Init(f.base); err == nil {
			t.Fatal("conflict accepted")
		}
	})
	t.Run("existing", func(t *testing.T) {
		f := newFixture(t, "sha1")
		must(t, os.Mkdir(f.repo.Store, 0o700))
		marker := filepath.Join(f.repo.Store, "keep")
		must(t, os.WriteFile(marker, []byte("do not delete"), 0o600))
		if err := f.repo.Init(f.base); err == nil {
			t.Fatal("overwrote existing target")
		}
		if string(read(t, marker)) != "do not delete" {
			t.Fatal("existing target changed")
		}
		f.repo.Store = filepath.Join(f.root, "private.git")
		if err := f.repo.Init(f.base); err == nil {
			t.Fatal("created state inside checkout")
		}
	})
}

func TestMissingObjectsAndImmutablePins(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write("auth", "later")
	later := f.checkpoint(f.base, "auth")
	r := f.repo
	must(t, r.Pin(later))
	run(t, r.Store, "update-ref", pinRef(later), f.base)
	if r.Verify(later) == nil || r.Pin(later) == nil {
		t.Fatal("existing mismatched pin accepted")
	}
	if got := run(t, r.Store, "rev-parse", pinRef(later)); got != f.base {
		t.Fatal("wrong pin overwritten")
	}
	run(t, r.Store, "update-ref", "-d", pinRef(later))
	if r.Verify(later) == nil {
		t.Fatal("unpinned object accepted")
	}
	must(t, r.Pin(later))
	blob := f.capture("auth").OID
	loose := filepath.Join(r.Store, "objects", blob[:2], blob[2:])
	must(t, os.Rename(loose, loose+".missing"))
	if r.Verify(later) == nil {
		t.Fatal("pin with missing blob accepted")
	}
	if _, err := r.Blob(blob); err == nil {
		t.Fatal("missing blob returned")
	}
	must(t, r.Verify(f.base))
}

func TestConcurrentCandidatesAndPins(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	f.write("auth", "one")
	f.write("dashboard", "two")
	candidates := map[string]Captured{"auth": f.capture("auth"), "dashboard": f.capture("dashboard")}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		path := []string{"auth", "dashboard"}[i%2]
		wg.Add(1)
		go func() {
			defer wg.Done()
			sel := map[string]Captured{path: candidates[path]}
			oid, err := r.Commit(f.base, sel, "same candidate")
			if err == nil {
				err = r.Pin(oid)
			}
			if err == nil {
				err = r.Validate(f.base, oid, sel)
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		must(t, err)
	}
	remaining, err := filepath.Glob(filepath.Join(r.Store, ".atc-index-*"))
	must(t, err)
	if len(remaining) != 0 {
		t.Fatalf("leaked temp indexes %q", remaining)
	}
}

func TestBadArguments(t *testing.T) {
	f := newFixture(t, "sha256")
	f.init()
	for _, bad := range []string{"HEAD", "main", "--help", "1", strings.Repeat("f", 40), strings.Repeat("A", 64), f.base + "~"} {
		if _, err := f.repo.Tree(bad); err == nil {
			t.Errorf("resolved non-full hash %q", bad)
		}
		if _, err := f.repo.Entries(bad, nil); err == nil {
			t.Errorf("listed non-full hash %q", bad)
		}
		if err := f.repo.Pin(bad); err == nil {
			t.Errorf("pinned non-full hash %q", bad)
		}
	}
}

func TestImportFailureLeavesNoPrivatePointers(t *testing.T) {
	f := newFixture(t, "sha1")
	git, err := exec.LookPath("git")
	must(t, err)
	// Interrupt after creating the bare temporary sibling, before object
	// transport. The ordinary caller is free to retry the complete import.
	bin := filepath.Join(f.dir, "bin")
	must(t, os.Mkdir(bin, 0o700))
	wrapper := fmt.Sprintf("#!/bin/sh\nfor arg in \"$@\"; do if test \"$arg\" = fetch; then exit 71; fi; done\nexec '%s' \"$@\"\n", strings.ReplaceAll(git, "'", "'\\''"))
	must(t, os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o700))
	old := os.Getenv("PATH")
	t.Setenv("PATH", bin+":"+old)
	if err := f.repo.Init(f.base); !exited(err, 71) {
		t.Fatalf("expected injected failure, got %v", err)
	}
	if _, err := os.Stat(f.repo.Store); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("interrupted store exposed")
	}
	t.Setenv("PATH", old)
	f.init()
}

func TestLiveDiffLeavesDraftsOutOfStore(t *testing.T) {
	f := newFixture(t, "sha256")
	must(t, os.Symlink("auth", filepath.Join(f.root, "pointer")))
	f.git("add", "pointer")
	f.git("commit", "-qm", "link")
	f.discover()
	f.init()
	r := f.repo
	link, err := r.LiveEntry("pointer")
	must(t, err)
	entries, err := r.Entries(f.base, []string{"pointer"})
	must(t, err)
	if link.Mode != "120000" || link != entries["pointer"] {
		t.Fatal("link target text did not match Git entry")
	}
	if _, err := r.Capture("pointer"); err == nil {
		t.Fatal("allowed symlink ownership")
	}
	must(t, os.Remove(filepath.Join(f.root, "pointer")))
	must(t, os.Symlink("../private store.git", filepath.Join(f.root, "pointer")))
	if _, err := r.LiveEntry("pointer/HEAD"); err == nil {
		t.Fatal("LiveEntry traversed a linked directory")
	}
	f.write("draft file", "new-only-in-draft\n")
	f.write("other", "excluded human content\n")
	must(t, os.Remove(filepath.Join(f.root, "auth")))
	must(t, os.Chmod(filepath.Join(f.root, "dashboard"), 0755))
	before := read(t, filepath.Join(r.GitDir, "index"))
	refs := run(t, r.Store, "show-ref")
	patch, err := r.LiveDiff(f.base, []string{"auth", "dashboard", "draft file", "pointer"})
	must(t, err)
	for _, line := range []string{"-old-api", "new mode 100755", "+new-only-in-draft", "+../private store.git"} {
		if !strings.Contains(patch, line) {
			t.Errorf("missing %q from live patch", line)
		}
	}
	if strings.Contains(patch, "excluded human content") {
		t.Fatal("unrequested path included")
	}
	summary, err := r.LiveStat(f.base, []string{"auth", "dashboard", "draft file", "pointer"})
	must(t, err)
	if len(summary.Files) != 4 || summary.Files[1].Path != "dashboard" || summary.Files[1].Binary ||
		*summary.Files[1].Additions != 0 || *summary.Files[1].Deletions != 0 {
		t.Fatalf("missing mode-only file or widened scope: %#v", summary)
	}
	if refs != run(t, r.Store, "show-ref") || !bytes.Equal(before, read(t, filepath.Join(r.GitDir, "index"))) {
		t.Fatal("patch wrote refs or index")
	}
	if _, err := r.Blob(f.capture("draft file").OID); err == nil {
		t.Fatal("draft blob retained in private store")
	}
	for _, paths := range [][]string{nil, {}, {"human"}} {
		summary, err := r.LiveStat(f.base, paths)
		must(t, err)
		if len(summary.Files) != 0 {
			t.Fatal("empty summary leaked other paths")
		}
		out, err := r.LiveDiff(f.base, paths)
		must(t, err)
		if out != "" {
			t.Fatal("empty patch leaked changes")
		}
	}
	if _, err := r.LiveDiff(f.base, []string{"src"}); err == nil {
		t.Fatal("accepted implicit recursive diff")
	}
}

func TestPrivateStoreCannotRedirectWrites(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	before := f.git("show-ref")
	must(t, os.Rename(r.Store, r.Store+".original"))
	must(t, os.Symlink(r.GitDir, r.Store))
	if err := r.Pin(f.base); err == nil {
		t.Fatal("pinned through redirected private repository")
	}
	if f.git("show-ref") != before {
		t.Fatal("private operation changed live refs")
	}
	must(t, os.Remove(r.Store))
	must(t, os.Rename(r.Store+".original", r.Store))
	must(t, os.WriteFile(filepath.Join(r.Store, "objects/info/alternates"), []byte(filepath.Join(r.GitDir, "objects")+"\n"), 0600))
	if err := r.Verify(f.base); err == nil {
		t.Fatal("accepted non-independent store borrowing live objects")
	}
}

func TestBoundedGitOutput(t *testing.T) {
	// Hide Reader.WriteTo to exercise the same io.Copy fallback os/exec uses
	// with pipes. Embedding bytes.Buffer would silently promote ReadFrom.
	source := struct{ io.Reader }{strings.NewReader("too long")}
	out := boundedBuffer{limit: 4}
	_, err := io.Copy(&out, source)
	must(t, err)
	if !out.overflow || out.data.Len() > out.limit {
		t.Fatal("capture bypassed output budget")
	}
}

func TestReconciliationReadsNewHeadWithoutImport(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write("auth", "landed")
	f.git("commit", "-qam", "landed")
	landed, err := f.repo.Head()
	must(t, err)
	tree, err := f.repo.LiveTree(landed)
	must(t, err)
	if tree != f.git("rev-parse", "HEAD^{tree}") {
		t.Fatal("wrong live projection")
	}
	if _, err := f.repo.Tree(landed); err == nil {
		t.Fatal("reading live tree imported it")
	}
	must(t, f.repo.Import(f.root, landed))
	must(t, f.repo.Verify(landed))
}

func TestCannotHideTransformWithLocalOverride(t *testing.T) {
	f := newFixture(t, "sha1")
	f.write(".gitattributes", "auth filter=lfs\n")
	f.git("add", ".gitattributes")
	f.git("commit", "-qm", "unsupported projection")
	must(t, os.MkdirAll(filepath.Join(f.repo.GitDir, "info"), 0700))
	must(t, os.WriteFile(filepath.Join(f.repo.GitDir, "info/attributes"), []byte("auth -filter\n"), 0600))
	f.discover()
	if err := f.repo.Init(f.base); err == nil {
		t.Fatal("live-only attribute override masked a required projection filter")
	}
}

func TestCrossTaskAttributeActivation(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write("new", "draft")
	content := f.checkpoint(f.base, "new")
	// The new rule is inactive in the second task's own tree. It becomes
	// active only when merged with another task's addition.
	f.write(".gitattributes", "new filter=lfs\n")
	rule := f.checkpoint(f.base, ".gitattributes")
	combined, err := f.repo.Compose(f.base, []string{content, rule})
	must(t, err)
	if err := f.repo.Validate(content, combined, map[string]Captured{".gitattributes": f.capture(".gitattributes")}); err == nil {
		t.Fatal("composition introduced a required source transformation")
	}
}

func TestIndexPathTypeConflict(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	must(t, os.Remove(filepath.Join(f.root, "auth")))
	must(t, os.Remove(filepath.Join(f.root, "src/file")))
	must(t, os.Remove(filepath.Join(f.root, "src")))
	for _, path := range []string{"auth/file", "src"} {
		if err := f.repo.CheckIndex(f.base, []string{path}); err == nil {
			t.Errorf("file/directory replacement missed for %q", path)
		}
	}
}

func TestDeliveryCapabilities(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	must(t, DeliveryCapabilities())
	left, err := os.ReadDir(dir)
	must(t, err)
	if len(left) != 0 {
		t.Fatal("retained an export capability probe")
	}
}

func TestDanglingSymbolicPin(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	ref := pinRef(f.base)
	run(t, r.Store, "symbolic-ref", ref, "refs/heads/absent")
	if r.Verify(f.base) == nil || r.Pin(f.base) == nil {
		t.Fatal("accepted a dangling symbolic pin")
	}
	if run(t, r.Store, "symbolic-ref", ref) != "refs/heads/absent" {
		t.Fatal("silently replaced a symbolic pin")
	}
}

func TestPrivateObjectIntegrity(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	f.write("auth", "private data")
	f.checkpoint(f.base, "auth")
	must(t, f.repo.Fsck())
	blob := f.capture("auth").OID
	path := filepath.Join(f.repo.Store, "objects", blob[:2], blob[2:])
	must(t, os.Chmod(path, 0600))
	must(t, os.WriteFile(path, []byte("corrupt"), 0600))
	if err := f.repo.Fsck(); err == nil {
		t.Fatal("corrupted private object passed full integrity check")
	}
	if _, err := f.repo.Blob(blob); err == nil {
		t.Fatal("returned bytes of malformed private object")
	}
	if f.git("show", "HEAD:auth") != "old-api" {
		t.Fatal("fault affected live Git")
	}
}

func TestConcurrentParentReplacementDoesNotRedirectCapture(t *testing.T) {
	f := newFixture(t, "sha1")
	must(t, os.WriteFile(filepath.Join(f.dir, "file"), []byte("outside"), 0600))
	source, swap := filepath.Join(f.root, "src"), filepath.Join(f.root, "other-source")
	must(t, os.Symlink(f.dir, swap))
	expected := f.capture("src/file")
	results := make(chan error, 1)
	go func() {
		for i := 0; i < 300; i++ {
			if err := unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, swap, unix.RENAME_EXCHANGE); err != nil {
				results <- err
				return
			}
		}
		results <- nil
	}()
	for i := 0; i < 300; i++ {
		got, err := f.repo.Capture("src/file")
		if err == nil && (got.Entry != expected.Entry || !bytes.Equal(got.Data, expected.Data)) {
			t.Error("capture escaped its opened parent")
			break
		}
	}
	must(t, <-results)
	if f.capture("src/file").Entry != expected.Entry {
		t.Fatal("parent swap fixture not restored")
	}
}
