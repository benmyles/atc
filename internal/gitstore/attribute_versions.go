package gitstore

import (
	"fmt"
	"path/filepath"
	"slices"
)

// AttributeVersions records live tracking rules that can affect the
// selected paths, including absent overrides. Compare these stamps around
// a content check without invoking Git in the transaction.
func (r *Repo) AttributeVersions(paths []string) (map[string]string, error) {
	common := Repo{Root: r.CommonDir}
	override, err := common.attributeVersion("info/attributes")
	if err != nil {
		return nil, err
	}
	versions := map[string]string{".git/info/attributes": override}
	for _, path := range paths {
		for dir := parentPath(path); ; dir = parentPath(dir) {
			rule := filepath.Join(dir, ".gitattributes")
			if _, seen := versions[rule]; seen {
				break // its ancestors were recorded in the same walk
			}
			versions[rule], err = r.attributeVersion(rule)
			if err != nil {
				return nil, err
			}
			if dir == "" {
				break
			}
		}
	}
	return versions, nil
}

func (r *Repo) attributeVersion(path string) (string, error) {
	// Git ignores symlinked .gitattributes files. Observe the link
	// itself so a later replacement with a file is visible.
	f, err := r.openFile(path, false, true)
	if err != nil || f == nil {
		return "", err
	}
	defer f.Close()
	st, err := fileStat(f)
	if err != nil {
		return "", err
	}
	return stamp(&st), nil
}

// CheckRestoreTracking verifies how the live checkout will interpret
// restored files, including additions that have no prior bytes to check.
// During a partial exchange an ancestor rule may itself be changing.
// Defer those paths until the entire group has been installed.
func (r *Repo) CheckRestoreTracking(files map[string]Captured, installed bool) error {
	return r.checkTracking(files, installed, r.Root, "")
}

// CheckCheckpointTracking compares captures to a retained tree before
// admitting a checkpoint. A live rule can remove LFS tracking just as it
// can add it. Selected rule changes are validated on the proposed trees.
func (r *Repo) CheckCheckpointTracking(rev string, files map[string]Captured) error {
	if err := r.validateOID(rev); err != nil {
		return err
	}
	return r.checkTracking(files, false, r.Store, rev)
}

func (r *Repo) checkTracking(files map[string]Captured, installed bool, dir, rev string) error {
	empty, err := blobID(r.Format, nil)
	if err != nil {
		return err
	}
	var paths []string
selectPaths:
	for path, f := range files {
		if f.OID == "" || f.OID == empty {
			continue
		}
		if !installed {
			for dir := parentPath(path); ; dir = parentPath(dir) {
				if _, changes := files[filepath.Join(dir, ".gitattributes")]; changes {
					continue selectPaths
				}
				if dir == "" {
					break
				}
			}
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	tracked, err := attributes(dir, rev, paths, true)
	if err != nil {
		return err
	}
	for _, path := range paths {
		if tracked[path] != (files[path].LFS != nil) {
			if rev != "" {
				return trackingMismatch(path)
			}
			return fmt.Errorf("live Git LFS tracking disagrees with the restore target at %q. Inspect .gitattributes", path)
		}
	}
	return nil
}
