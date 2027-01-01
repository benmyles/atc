package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Go leaves its unpacked module directories read-only. Other package
// managers do the same in the checkout and in preparation outputs.
func TestReadOnlyCacheLifecycle(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.deps]
command=["sh","-ec",'mkdir -p out/pkg; cp lock out/pkg/lock; chmod 0555 out/pkg']
inputs=["lock"]
outputs=["out"]
[checks.all]
prepare=["deps"]
command=["sh","-ec", """
  cmp lock out/pkg/lock
  test ! -e scratch
  mkdir -p scratch/data
  touch scratch/data/item
  chmod 0555 scratch/data
  dir="$HOME/go/pkg/mod/example.org/test@v1"
  if test -e "$dir"; then echo warm; else
    mkdir -p "$dir"
    touch "$dir/module.go"
    chmod 0444 "$dir/module.go"
    chmod 0555 "$dir"
    echo cold
  fi
"""]
`)
	f.write("lock", "one")
	a := f.pin()
	f.write("lock", "two")
	b := f.pin()
	run := func(q Request, want string) {
		t.Helper()
		r := f.pass(q, "all")
		if log := read(t, r.Log); !strings.Contains(log, want) {
			t.Fatalf("expected %s cache, got %q", want, log)
		}
	}
	run(a, "cold")
	run(a, "warm")
	run(b, "warm")
	b.Final = true
	run(b, "cold")
	must(t, Cleanup(f.state))
	must(t, Cleanup(f.state))
}

func TestReadOnlyCleanupLeavesExternalFilesUntouched(t *testing.T) {
	f := newFixture(t, "sha1", "[checks.all]\ncommand=[\"true\"]\n")
	q := f.pin()
	f.pass(q, "all")
	outside := t.TempDir()
	target := filepath.Join(outside, "human")
	write(t, target, "untouched")
	must(t, os.Chmod(target, 0444))
	dir := f.slot(1, "out/cache")
	must(t, os.MkdirAll(dir, 0700))
	must(t, os.Symlink(outside, filepath.Join(dir, "link")))
	must(t, os.Link(target, filepath.Join(dir, "hardlink")))
	must(t, os.Chmod(dir, 0555))
	must(t, os.Chmod(outside, 0555))
	t.Cleanup(func() { _ = os.Chmod(outside, 0700) })
	must(t, Cleanup(f.state))
	if read(t, target) != "untouched" {
		t.Fatal("changed external file")
	}
	for path, mode := range map[string]os.FileMode{outside: 0555, target: 0444} {
		st, err := os.Stat(path)
		must(t, err)
		if st.Mode().Perm() != mode {
			t.Fatal("changed external permissions")
		}
	}
}
