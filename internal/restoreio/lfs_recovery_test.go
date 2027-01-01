package restoreio

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

func (f *fixture) assetTarget(rules, data string) map[string]gitstore.Captured {
	f.t.Helper()
	f.write(".gitattributes", rules)
	f.write("asset", data)
	targets := map[string]gitstore.Captured{}
	for _, path := range []string{".gitattributes", "asset"} {
		c, err := f.r.Capture(path)
		must(f.t, err)
		targets[path] = c
	}
	base, err := f.r.Head()
	must(f.t, err)
	_, err = f.r.Commit(base, targets, "target")
	must(f.t, err)
	return targets
}

func TestInterruptedRestoreUsesBothReviewedTrackingRules(t *testing.T) {
	for _, direction := range []string{"enable", "disable"} {
		t.Run(direction, func(t *testing.T) {
			f := newFixture(t)
			old, next := "asset -filter\n", "asset filter=lfs -text\n"
			if direction == "disable" {
				old, next = next, old
			}
			targets := f.assetTarget(next, "same raw bytes\n")
			f.write(".gitattributes", old)
			var changes []Change
			for _, path := range []string{".gitattributes", "asset"} {
				c := f.change(path)
				c.After, c.LFS = targets[path].Entry, targets[path].LFS
				changes = append(changes, c)
			}
			err := apply(f.r, op, changes, func(when string, i int) error {
				if when == "after-swap" && i == 0 {
					return unix.EIO
				}
				return nil
			})
			if !errors.Is(err, unix.EIO) {
				t.Fatal("missed interrupted rule change", err)
			}
			expectFile(t, f.path(".gitattributes"), next)
			body, err := json.Marshal(changes)
			must(t, err)
			var retry []Change
			must(t, json.Unmarshal(body, &retry))
			complete, err := Inspect(f.r, op, retry)
			must(t, err)
			if complete {
				t.Fatal("incomplete exchange appeared committed")
			}
			must(t, Apply(f.r, op, retry))
			f.check(retry)
			expectFile(t, f.backup(0), old)
			expectFile(t, f.backup(1), "same raw bytes\n")
			expectFile(t, f.path("asset"), "same raw bytes\n")
			must(t, Finish(f.r, op))
		})
	}
}

func TestRestoreRejectsSameSizeLFSPointerAfterExchange(t *testing.T) {
	for _, side := range []string{"installed", "displaced"} {
		t.Run(side, func(t *testing.T) {
			f := newFixture(t)
			target := f.assetTarget("asset filter=lfs -text\n", strings.Repeat("a", 128))["asset"]
			f.write("asset", strings.Repeat("b", 128))
			c := f.change("asset")
			c.After, c.LFS = target.Entry, target.LFS
			changes := []Change{c}
			err := apply(f.r, op, changes, func(when string, _ int) error {
				if when == "after-swap" {
					return unix.EIO
				}
				return nil
			})
			if !errors.Is(err, unix.EIO) {
				t.Fatal("missed interrupted swap", err)
			}

			// The rename itself changes ctime. A writer preserving mtime
			// can then substitute a pointer for a same-size expanded asset.
			path, pointer := f.path("asset"), target.Data
			if side == "displaced" {
				path, pointer = f.backup(0), c.Before.Data
			}
			info, err := os.Stat(path)
			must(t, err)
			if info.Size() != int64(len(pointer)) || len(pointer) != 128 {
				t.Fatal("fixture requires equal-size pointer and payload")
			}
			must(t, os.WriteFile(path, pointer, 0600))
			must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
			if _, err := Inspect(f.r, op, changes); err == nil {
				t.Fatal("inspection accepted a changed LFS representation")
			}
			if err := Apply(f.r, op, changes); err == nil {
				t.Fatal("recovery published a changed LFS representation")
			}
			expectFile(t, path, string(pointer))
			f.pending(true)
		})
	}
}
