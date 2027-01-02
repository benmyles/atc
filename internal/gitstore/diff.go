package gitstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// delta reads the actual resulting mode and object for each changed path,
// including an explicit absent entry for deletions. Never infer ownership from
// patch text, path quoting conventions or rename detection heuristics.
func (r *Repo) delta(from, to string) (map[string]Entry, error) {
	if err := r.validateOID(from); err != nil {
		return nil, err
	}
	if err := r.validateOID(to); err != nil {
		return nil, err
	}
	raw, err := (command{dir: r.Store}).run("diff-tree", "--no-commit-id", "--no-ext-diff",
		"--no-textconv", "--no-renames", "--no-abbrev", "--raw", "-r", "-z", from, to, "--")
	if err != nil {
		return nil, err
	}
	fields, err := records(raw)
	if err != nil || len(fields)%2 != 0 {
		return nil, errors.New("incomplete tree difference")
	}
	out := make(map[string]Entry, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		path := fields[i+1]
		if err := validateName(path); err != nil {
			return nil, err
		}
		if _, ok := out[path]; ok {
			return nil, fmt.Errorf("duplicate path %q in difference", path)
		}
		header := strings.Split(fields[i], " ")
		if len(header) != 5 || !strings.HasPrefix(header[0], ":") || r.validateOID(header[3]) != nil {
			return nil, errors.New("malformed Git tree difference")
		}
		switch header[4] {
		case "D":
			if header[1] != "000000" || header[3] != strings.Repeat("0", len(from)) {
				return nil, errors.New("malformed Git deletion")
			}
			out[path] = Entry{}
		case "A", "M", "T":
			out[path] = Entry{header[1], header[3]}
		default:
			return nil, fmt.Errorf("unsupported tree difference at %q", path)
		}
	}
	return out, nil
}

// LiveDiff generates a patch against a pinned revision for exact requested
// files. Drafts and human edits must not become objects in a retained store,
// even as unreachable blobs. A temporary bare repository borrows the original
// objects read-only, holds the scratch index and owns every new object.
func (r *Repo) LiveDiff(from string, paths []string) (string, error) {
	return r.liveDiff(from, paths, false)
}

func (r *Repo) liveDiff(from string, paths []string, stat bool) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	if err := r.checkStore(false); err != nil {
		return "", err
	}
	entries, err := r.Entries(from, paths)
	if err != nil {
		return "", err
	}
	view, err := r.ComparisonView(from, paths, entries)
	if err != nil {
		return "", err
	}
	selection := make(map[string]Captured)
	total := 0
	capture := func(path string, converting bool) error {
		f, err := view.live.capture(path, true, false)
		// A selected conversion may keep the same Git blob and change
		// its executable mode. If there is no delta at all, the path
		// cannot be selected and a raw edit must still be visible.
		if !converting || f.Entry == entries[path] {
			f, err = view.compare(path, f, err)
		}
		if err != nil {
			return err
		}
		if f.Entry == entries[path] {
			return nil
		}
		if _, exists := selection[path]; exists {
			return fmt.Errorf("duplicate diff path %q", path)
		}
		total += len(f.Data)
		if total > maxResponse {
			return errors.New("drafts exceed 128 MiB, select fewer files")
		}
		selection[path] = f
		return nil
	}
	// When a live rule would start tracking a saved ordinary file,
	// resolve the selected rules first. Ignored or unselected rules
	// must not conceal a raw change in a partial diff.
	var pending []string
	for _, path := range paths {
		if len(view.ordinary) != 0 && filepath.Base(path) != ".gitattributes" {
			pending = append(pending, path)
			continue
		}
		if err := capture(path, false); err != nil {
			return "", err
		}
	}
	if len(selection) == 0 && len(pending) == 0 {
		return "", nil
	}
	var patch string
	err = r.withScratch(func(scratch *Repo) error {
		var tracked map[string]bool
		if len(pending) != 0 && len(selection) != 0 {
			rules, err := scratch.writeTree(from, selection, true)
			if err != nil {
				return err
			}
			tracked, err = attributes(scratch.Store, rules, pending, false)
			if err != nil {
				return err
			}
		}
		for _, path := range pending {
			if err := capture(path, tracked[path]); err != nil {
				return err
			}
		}
		if len(selection) == 0 {
			return nil
		}
		tree, err := scratch.writeTree(from, selection, true)
		if err != nil {
			return err
		}
		patch, err = scratch.diff(from, tree, nil, stat)
		return err
	})
	return patch, err
}

// Use only with a validated private store. Any blobs, trees and test
// commits created while inspecting drafts belong to this temporary repo.
func (r *Repo) withScratch(inspect func(*Repo) error) error {
	if !filepath.IsAbs(r.Store) || strings.ContainsAny(r.Store, "\r\n") || within(r.Root, r.Store) {
		return errors.New("invalid store path for private diff")
	}
	dir, err := os.MkdirTemp(filepath.Dir(r.Store), ".atc-diff-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := (command{dir: dir}).run("init", "--bare", "--quiet", "--template=",
		"--object-format="+r.Format, "--initial-branch=atc"); err != nil {
		return err
	}
	alt := filepath.Join(dir, "objects", "info", "alternates")
	if err := os.MkdirAll(filepath.Dir(alt), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(alt, []byte(filepath.Join(r.Store, "objects")+"\n"), 0600); err != nil {
		return err
	}
	return inspect(&Repo{Store: dir, Format: r.Format})
}

func (r *Repo) DiffPaths(from, to string) ([]string, error) {
	delta, err := r.delta(from, to)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(delta))
	for path := range delta {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

// Validate checks both scope and values. An unchanged selected path is an
// invalid selection, even if all other entries match.
func (r *Repo) Validate(from, to string, selection map[string]Captured) error {
	if err := r.validateDelta(from, to, selection); err != nil {
		return err
	}
	// A new rule may become active only after composition with another
	// task's files. Check the resulting projection, never the live rules.
	paths := make([]string, 0, len(selection))
	all := false
	for path := range selection {
		if filepath.Base(path) == ".gitattributes" {
			all = true
		}
		paths = append(paths, path)
	}
	if all {
		old, err := r.LFSObjects(from)
		if err != nil {
			return err
		}
		next, err := r.LFSObjects(to)
		if err != nil {
			return err
		}
		for path := range old {
			if _, ok := next[path]; !ok {
				if _, selected := selection[path]; !selected {
					return trackingSelectionError("removing", path)
				}
			}
		}
		for path := range next {
			if _, ok := old[path]; !ok {
				if _, selected := selection[path]; !selected {
					return trackingSelectionError("adding", path)
				}
			}
		}
	}
	sort.Strings(paths)
	tracked, err := attributes(r.Store, to, paths, true)
	if err != nil {
		return err
	}
	empty, err := blobID(r.Format, nil)
	if err != nil {
		return err
	}
	unchecked := map[string]Entry{}
	for _, path := range paths {
		f := selection[path]
		// Recovery revalidates a durable capture without its transient
		// Data buffer. Bind the recorded payload to the exact Git blob
		// even when the pin and the entry itself are both intact.
		if f.Pointer && f.LFS == nil {
			return fmt.Errorf("unexpected Git LFS pointer flag at %q", path)
		}
		if f.LFS != nil {
			if !f.LFS.valid() || f.Mode != "100644" && f.Mode != "100755" {
				return fmt.Errorf("invalid Git LFS object at %q", path)
			}
			oid, err := blobID(r.Format, f.LFS.pointer())
			if err != nil || oid != f.OID {
				return fmt.Errorf("recorded Git LFS object differs from the reviewed pointer at %q", path)
			}
		}
		if f.OID == "" || f.OID == empty {
			continue
		}
		if tracked[path] && f.LFS == nil && f.Identity == "" {
			// Restacks and exports supply entries without live captures.
			unchecked[path] = f.Entry
			continue
		}
		// A live capture records whether its nonempty bytes were reviewed
		// as LFS. Ordinary text can itself be a valid pointer. Never let
		// an unselected rule silently change what those bytes mean.
		if tracked[path] != (f.LFS != nil) {
			return trackingMismatch(path)
		}
	}
	_, err = lfsPointers(r.Store, r.Format, unchecked, tracked)
	return err
}

func trackingMismatch(path string) error {
	return fmt.Errorf("inconsistent Git LFS tracking for %q in the proposed tree. Include the matching .gitattributes or stack on its task", path)
}

func trackingSelectionError(action, path string) error {
	return fmt.Errorf("%s Git LFS tracking requires selecting a change at %q together with its rules. If the Git blob and mode stay unchanged, preserve the file and ask the operator for separate review of a new base", action, path)
}

func (r *Repo) validateDelta(from, to string, selection map[string]Captured) error {
	if len(selection) == 0 {
		return errors.New("empty selection")
	}
	delta, err := r.delta(from, to)
	if err != nil {
		return err
	}
	if len(delta) != len(selection) {
		return errors.New("resulting changes differ from selection, check for unchanged or extra paths")
	}
	for path, captured := range selection {
		if got, ok := delta[path]; !ok || got != captured.Entry {
			return fmt.Errorf("result differs from reviewed entry at %q", path)
		}
	}
	return nil
}

func (r *Repo) Diff(from, to string, paths []string) (string, error) {
	return r.diff(from, to, paths, false)
}

func (r *Repo) diff(from, to string, paths []string, stat bool) (string, error) {
	if err := r.validateOID(from); err != nil {
		return "", err
	}
	if err := r.validateOID(to); err != nil {
		return "", err
	}
	if paths != nil && len(paths) == 0 {
		return "", nil
	}
	// Bare repositories have no working tree from which Git can load
	// .gitattributes. The selected target tree governs both patch and stat.
	args := []string{"--attr-source=" + to, "diff", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--no-color", "--full-index", "--no-relative", "--src-prefix=a/",
		"--dst-prefix=b/"}
	if stat {
		args = append(args, "--numstat", "-z")
	}
	args = append(args, from, to, "--")
	for _, path := range paths {
		if err := validateName(path); err != nil {
			return "", err
		}
		args = append(args, path)
	}
	data, err := (command{dir: r.Store}).run(args...)
	return string(data), err
}
