package gitstore

import (
	"errors"
	"fmt"
	"os"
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

// DraftVersions records the draft paths themselves as well as the rules
// used to compare their contents. Like AttributeVersions it uses metadata
// only, includes absent paths and never follows a symlink.
func (r *Repo) DraftVersions(paths []string) (map[string]string, error) {
	versions, err := r.AttributeVersions(paths)
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		if _, already := versions[path]; already {
			continue
		}
		versions[path], err = r.attributeVersion(path)
		if err != nil {
			return nil, err
		}
	}
	return versions, nil
}

// CheckRestoreTracking verifies how the live checkout will interpret
// restored files, including additions that have no prior bytes to check.
// During a partial exchange an ancestor rule may itself be changing.
// Project the selected rules over the remaining live ones before writing.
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
	projectRules := false
selectPaths:
	for path, f := range files {
		if f.OID == "" || f.OID == empty {
			continue
		}
		if !installed {
			for dir := parentPath(path); ; dir = parentPath(dir) {
				if _, changes := files[filepath.Join(dir, ".gitattributes")]; changes {
					if rev != "" {
						continue selectPaths // checkpoint checks the complete candidate tree
					}
					projectRules = true
					break
				}
				if dir == "" {
					break
				}
			}
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var tracked map[string]bool
	if projectRules {
		tracked, err = r.restoreAttributes(paths, files)
	} else {
		tracked, err = attributes(dir, rev, paths, true)
	}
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

// A live nested override can agree with the old tree yet mask a selected
// change to the parent rule. Ask Git about the post-restore rules before
// the first exchange, including ignored rule files and info/attributes.
// An empty index keeps a selected deletion from falling back to Git's
// staged copy. Only attribute files are needed in the scratch directory.
func (r *Repo) restoreAttributes(paths []string, files map[string]Captured) (map[string]bool, error) {
	dir, err := r.scratchDir("atc-restore-attributes-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	seen := map[string]bool{}
	for _, path := range paths {
		if err := validateName(path); err != nil {
			return nil, err
		}
		for parent := parentPath(path); ; parent = parentPath(parent) {
			rule := filepath.Join(parent, ".gitattributes")
			if seen[rule] {
				break
			}
			seen[rule] = true
			if err := r.stageRestoreRule(dir, rule, files); err != nil {
				return nil, err
			}
			if parent == "" {
				break
			}
		}
	}
	cmd := command{dir: dir, index: emptyAttributeIndex, input: nulNames(paths, "")}
	args := []string{"--git-dir=" + r.GitDir, "--work-tree=" + dir, "check-attr", "-z", "--stdin"}
	raw, err := cmd.run(append(args, ConversionAttributes()...)...)
	if err != nil {
		return nil, err
	}
	return ParseAttributes(raw, paths, true)
}

func (r *Repo) stageRestoreRule(dir, rule string, files map[string]Captured) error {
	var err error
	f, selected := files[rule]
	if !selected {
		// Git reads the raw working file and ignores symlinked rules.
		f, err = r.captureFile(rule, true, false, false)
		if err != nil {
			return err
		}
	}
	if f.OID == "" || f.Mode == "120000" {
		return nil
	}
	name := filepath.Join(dir, rule)
	if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	if selected {
		// The durable proposal has no Data buffer during recovery.
		if f.LFS != nil {
			out, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			return errors.Join(r.WriteLFS(*f.LFS, out), out.Close())
		}
		f.Data, err = r.Blob(f.OID)
		if err != nil {
			return err
		}
	}
	return os.WriteFile(name, f.Data, 0600)
}
