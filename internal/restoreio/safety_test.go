package restoreio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

func TestInspectionCoversDeletedFilesAndHoldsJournal(t *testing.T) {
	for _, tc := range []string{"file", "directory"} {
		t.Run(tc, func(t *testing.T) {
			f := newFixture(t)
			name := "dir/deleted"
			f.write(name, original)
			c := f.change(name)
			c.After = gitstore.Entry{}
			g := []Change{c}
			must(t, Apply(f.r, op, g))
			verified, err := InspectForCommit(f.r, op, g)
			must(t, err)
			if verified == nil {
				t.Fatal("no completed inspection")
			}
			defer verified.Close()
			must(t, verified.Recheck())
			if err := Finish(f.r, op); err == nil {
				t.Fatal("lost lock on the journal")
			}
			if tc == "directory" {
				must(t, os.Rename(f.path("dir"), f.path("previous")))
				must(t, os.Mkdir(f.path("dir"), 0700))
			} else {
				f.write(name, "late save\n")
			}
			if err := verified.Recheck(); err == nil {
				t.Fatal("confirmed changed deletion")
			}
			verified.Close()
			if err := verified.Recheck(); err == nil {
				t.Fatal("closed inspection remained usable")
			}
			if _, err := Inspect(f.r, op, g); err == nil {
				t.Fatal("lost evidence of changed deletion")
			}
		})
	}
}

func TestPreflightChecksWholeGroup(t *testing.T) {
	f := newFixture(t)
	g := f.group("files")
	first := g[0].Before
	// Replacing the last path with identical content is still a new file.
	f.write("replacement", reviewed)
	must(t, os.Rename(f.path("replacement"), f.path(g[3].Path)))
	if Apply(f.r, op, g) == nil {
		t.Fatal("accepted new inode")
	}
	f.pending(false)
	got, err := f.r.Capture(g[0].Path)
	must(t, err)
	if !exact(got, first) {
		t.Fatal("partial write on failed preflight")
	}
	if _, err = os.Stat(f.path("files/c")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created directories before preflight completed")
	}
	g[3] = f.change(g[3].Path)
	g[3].After = gitstore.Entry{Mode: "100644", OID: strings.Repeat("0", 40)}
	if Apply(f.r, "second", g) == nil {
		t.Fatal("accepted missing blob")
	}
	got, err = f.r.Capture(g[0].Path)
	must(t, err)
	if !exact(got, first) {
		t.Fatal("partial restore on missing blob")
	}
}

func TestPathAndStateGuards(t *testing.T) {
	f := newFixture(t)
	change := f.change("new")
	for _, path := range []string{"", "..", "../other", "log/../outside", "x//y", ".git/config", "a/.GiT/file", "/absolute", "payload/child"} {
		c := change
		c.Path = path
		if Apply(f.r, op, []Change{c}) == nil {
			t.Errorf("allowed path %q", path)
		}
	}
	if Apply(f.r, op, []Change{change, change}) == nil {
		t.Fatal("duplicate")
	}
	if Apply(f.r, op, []Change{change, f.change("new/child")}) == nil {
		t.Fatal("overlapping group")
	}
	if Apply(f.r, "../../escape", []Change{change}) == nil {
		t.Fatal("invalid operation ID")
	}
	if Apply(f.r, op, nil) == nil {
		t.Fatal("empty restore")
	}
	outside := t.TempDir()
	must(t, os.Symlink(outside, f.path("external")))
	c := change
	c.Path = "external/target"
	if Apply(f.r, op, []Change{c}) == nil {
		t.Fatal("symlink traversal")
	}
	f.write("nested/.git/config", "")
	c.Path = "nested/add"
	if Apply(f.r, op, []Change{c}) == nil {
		t.Fatal("nested repository")
	}
	f.write("regular", original)
	c = f.change("regular")
	must(t, os.Link(f.path("regular"), filepath.Join(outside, "link")))
	if Apply(f.r, op, []Change{c}) == nil {
		t.Fatal("hardlink accepted")
	}
	expectFile(t, filepath.Join(outside, "link"), original)
	if _, err := os.Stat(filepath.Join(outside, "target")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("outside write")
	}
	must(t, os.Symlink(outside, filepath.Join(f.state, "restore", "other")))
	if Apply(f.r, "other", []Change{change}) == nil {
		t.Fatal("opened symlinked journal")
	}
	if _, err := os.Stat(filepath.Join(outside, "plan.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("symlinked journal write")
	}
	must(t, os.Chmod(f.state, 0755))
	if Apply(f.r, op, []Change{change}) == nil {
		t.Fatal("loose state permissions")
	}
}

func TestCrossMountRefusal(t *testing.T) {
	f := newFixture(t)
	f.write("file", original)
	g := []Change{f.change("file")}
	root, err := openDir(f.r.Root)
	must(t, err)
	defer unix.Close(root)
	live, err := identify(root)
	must(t, err)
	for _, base := range []string{"/var/tmp", "/tmp", "/dev/shm"} {
		fd, err := openDir(base)
		if err != nil {
			continue
		}
		other, err := identify(fd)
		unix.Close(fd)
		if err != nil || other.Mount == live.Mount {
			continue
		}
		dir, err := os.MkdirTemp(base, "atc-restore-cross-mount-")
		if err != nil {
			continue
		}
		defer os.RemoveAll(dir)
		r := *f.r
		r.Store = filepath.Join(dir, "objects.git")
		if err = Preflight(&r, g); !errors.Is(err, errMount) {
			t.Fatalf("expected read-only preview refusal, got %v", err)
		}
		if _, err = os.Stat(filepath.Join(dir, "restore")); !os.IsNotExist(err) {
			t.Fatal("mount preview wrote a restore journal")
		}
		err = Apply(&r, op, g)
		if err == nil || !strings.Contains(err.Error(), "one mount") {
			t.Fatalf("expected early mount refusal, got %v", err)
		}
		pending, err := Pending(&r, op)
		must(t, err)
		if pending {
			t.Fatal("cross-mount preflight reserved live changes")
		}
		expectFile(t, f.path("file"), original)
		return
	}
	t.Skip("no separate writable temporary mount")
}

func TestPreSwapExternalEditAndLateCreate(t *testing.T) {
	f := newFixture(t)
	f.write("file", original)
	changes := []Change{f.change("file")}
	err := apply(f.r, op, changes, func(when string, _ int) error {
		if when == "before-check" {
			f.write("file", "changed by user")
		}
		return nil
	})
	if err == nil {
		t.Fatal("accepted changed input")
	}
	expectFile(t, f.path("file"), "changed by user")
	f.pending(true)
	if Apply(f.r, op, changes) == nil {
		t.Fatal("retried changed input")
	}
	expectFile(t, f.path("file"), "changed by user")

	add := []Change{f.change("absent")}
	err = apply(f.r, "other", add, func(when string, _ int) error {
		if when == "before-swap" {
			f.write("absent", "new human file")
		}
		return nil
	})
	if !errors.Is(err, unix.EEXIST) {
		t.Fatalf("expected atomic no-replace: %v", err)
	}
	expectFile(t, f.path("absent"), "new human file")
	if Apply(f.r, "other", add) == nil {
		t.Fatal("resumed over later file")
	}
	expectFile(t, f.path("absent"), "new human file")
}

func TestWriterHoldingOriginal(t *testing.T) {
	f := newFixture(t)
	f.write("file", original)
	changes := []Change{f.change("file")}
	editor, err := os.OpenFile(f.path("file"), os.O_WRONLY|os.O_APPEND, 0)
	must(t, err)
	defer editor.Close()
	err = apply(f.r, op, changes, func(when string, _ int) error {
		if when == "after-swap" {
			_, e := editor.WriteString("late editor save")
			return e
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), f.backup(0)) {
		t.Fatalf("missing recovery path: %v", err)
	}
	expectFile(t, f.backup(0), original+"late editor save")
	expectFile(t, f.path("file"), reviewed)
	f.pending(true)
	if Apply(f.r, op, changes) == nil {
		t.Fatal("overlooked displaced external edit")
	}
	if Finish(f.r, op) == nil {
		t.Fatal("finished conflicting operation")
	}
	expectFile(t, f.backup(0), original+"late editor save")
}

func TestLastMomentReplacement(t *testing.T) {
	f := newFixture(t)
	f.write("folder/file", original)
	change := f.change("folder/file")
	err := apply(f.r, op, []Change{change}, func(when string, _ int) error {
		if when == "before-swap" {
			f.write("other", "late save")
			return os.Rename(f.path("other"), f.path(change.Path))
		}
		return nil
	})
	if err == nil {
		t.Fatal("late save replaced")
	}
	expectFile(t, f.path(change.Path), "late save")
	expectFile(t, f.backup(0), reviewed)
	// This operation could have reached a swap. A damaged journal must
	// never be mistaken for a safe-to-abandon preflight failure.
	must(t, os.Remove(f.journal("pending.json")))
	if _, err := Pending(f.r, op); err == nil {
		t.Fatal("damaged operation reported safe to abandon")
	}
}

func TestLastMomentDirectorySwap(t *testing.T) {
	f := newFixture(t)
	f.write("folder/file", original)
	change := f.change("folder/file")
	err := apply(f.r, op, []Change{change}, func(when string, _ int) error {
		if when == "before-swap" {
			must(t, os.Rename(f.path("folder"), f.path("moved")))
			return os.Symlink(f.path("moved"), f.path("folder"))
		}
		return nil
	})
	if err == nil {
		t.Fatal("followed new symlink or stale parent descriptor")
	}
	expectFile(t, f.path("moved/file"), original)
	expectFile(t, f.backup(0), reviewed)
}

func TestPostCrashHumanChangeStopsRemainingFiles(t *testing.T) {
	f := newFixture(t)
	g := f.group("files")
	err := apply(f.r, op, g, func(when string, i int) error {
		if when == "after-swap" && i == 0 {
			return unix.EIO
		}
		return nil
	})
	if !errors.Is(err, unix.EIO) {
		t.Fatalf("expected injected crash: %v", err)
	}
	f.write(g[0].Path, "human save after interruption")
	if completed, err := Inspect(f.r, op, g); err == nil || completed {
		t.Fatal("recovery preview accepted an intervening human edit")
	}
	expectFile(t, f.path(g[1].Path), "remove\n")
	if Apply(f.r, op, g) == nil {
		t.Fatal("silently retried")
	}
	expectFile(t, f.path(g[0].Path), "human save after interruption")
	expectFile(t, f.path(g[1].Path), "remove\n")
	expectFile(t, f.backup(0), original)
}

func TestParentReplacementAfterJournal(t *testing.T) {
	f := newFixture(t)
	f.write("folder/target", original)
	g := []Change{f.change("folder/target")}
	err := apply(f.r, op, g, func(when string, i int) error {
		if when == "before-swap" {
			return unix.EIO
		}
		return nil
	})
	if !errors.Is(err, unix.EIO) {
		t.Fatalf("expected injected crash: %v", err)
	}
	must(t, os.Rename(f.path("folder"), f.path("moved")))
	must(t, os.Symlink(f.path("moved"), f.path("folder")))
	if Apply(f.r, op, g) == nil {
		t.Fatal("followed replaced parent")
	}
	expectFile(t, f.path("moved/target"), original)
	must(t, os.Remove(f.path("folder")))
	f.write("folder/target", original)
	if Apply(f.r, op, g) == nil {
		t.Fatal("accepted new directory")
	}
	expectFile(t, f.path("folder/target"), original)
}

func TestJournalLockAndTampering(t *testing.T) {
	f := newFixture(t)
	g := f.group("files")
	j, err := openJournal(f.r, op, true)
	must(t, err)
	if !errors.Is(Apply(f.r, op, g), unix.EWOULDBLOCK) {
		t.Fatal("concurrent restore")
	}
	j.close()
	err = apply(f.r, op, g, func(when string, i int) error {
		if when == "before-swap" {
			return unix.EIO
		}
		return nil
	})
	if !errors.Is(err, unix.EIO) {
		t.Fatalf("expected injected crash: %v", err)
	}
	must(t, os.WriteFile(f.backup(0), []byte("diverged"), 0600))
	if Apply(f.r, op, g) == nil {
		t.Fatal("applied wrong staged bytes")
	}
	expectFile(t, f.path(g[0].Path), original)
	must(t, os.WriteFile(f.journal("plan.json"), []byte("{"), 0600))
	if Apply(f.r, op, g) == nil {
		t.Fatal("accepted partial journal record")
	}
	expectFile(t, f.path(g[0].Path), original)
}
