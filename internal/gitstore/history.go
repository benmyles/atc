package gitstore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ErrConflict means Git found a merge conflict. Other nonzero statuses are
// infrastructure failures and callers must not use a tree printed on failure.
var ErrConflict = errors.New("unresolved Git merge conflict")

func (r *Repo) Tree(oid string) (string, error) {
	if err := r.validateOID(oid); err != nil {
		return "", err
	}
	return command{dir: r.Store}.oid("rev-parse", "--verify", oid+"^{tree}")
}

func (r *Repo) Blob(oid string) ([]byte, error) {
	if err := r.validateOID(oid); err != nil {
		return nil, err
	}
	cmd := command{dir: r.Store}
	size, err := cmd.line("cat-file", "-s", oid)
	if err != nil {
		return nil, err
	}
	n, err := strconv.ParseInt(size, 10, 64)
	if err != nil || n < 0 || n > maxFile {
		return nil, fmt.Errorf("blob exceeds limit of %d bytes or has invalid size", maxFile)
	}
	data, err := cmd.run("cat-file", "blob", oid)
	if err != nil {
		return nil, err
	}
	digest, err := blobID(r.Format, data)
	if err != nil || digest != oid || int64(len(data)) != n {
		return nil, errors.New("private blob is corrupt")
	}
	return data, nil
}

func pinRef(oid string) string { return "refs/atc/pins/" + oid }

const pinFormat = "--format=%(refname)%00%(objectname)%00%(objecttype)%00%(symref)"

func directPinID(line string) (string, bool) {
	fields := strings.Split(line, "\x00")
	if len(fields) != 4 || !validOID(fields[1]) || fields[0] != pinRef(fields[1]) || fields[2] != "commit" || fields[3] != "" {
		return "", false
	}
	return fields[1], true
}

// Git may report a filesystem symlink to an external ref as a direct
// reference, with an empty %(symref). Packed pins have no loose file.
func (r *Repo) validPinPath(oid string) bool {
	info, err := os.Lstat(filepath.Join(r.Store, pinRef(oid)))
	return errors.Is(err, os.ErrNotExist) || err == nil && info.Mode().IsRegular()
}

// Pin is create-only. A competing write or a lost reply is harmless only if
// the exact direct ref and promised commit are already readable.
func (r *Repo) Pin(oid string) error {
	if err := r.checkStore(false); err != nil {
		return err
	}
	if err := r.validateOID(oid); err != nil {
		return err
	}
	cmd := command{dir: r.Store}
	if kind, err := cmd.line("cat-file", "-t", oid); err != nil || kind != "commit" {
		return errors.New("cannot pin a missing or non-commit object")
	}
	if err := r.reachable([]string{oid}); err != nil {
		return fmt.Errorf("cannot pin incomplete private revision: %w", err)
	}
	objects, err := r.LFSObjects(oid)
	if err != nil {
		return err
	}
	if err := r.verifyObjects(objects, mediaAudit{}); err != nil {
		return err
	}
	if !r.validPinPath(oid) {
		return errors.New("redirected or inaccessible private pin")
	}
	_, err = cmd.run("update-ref", "--no-deref", pinRef(oid), oid, strings.Repeat("0", len(oid)))
	info, verify := r.directPins([]string{oid})
	if verify != nil || !info[oid] {
		return fmt.Errorf("cannot retain private revision %s: %w", oid,
			errors.Join(err, verify, errors.New("missing or mismatched private pin")))
	}
	r.cacheMediaList(oid, objects)
	return nil
}

func (r *Repo) directPins(ids []string) (map[string]bool, error) {
	var refs strings.Builder
	for _, oid := range ids {
		if !r.validPinPath(oid) {
			continue
		}
		refs.WriteString(pinRef(oid))
		refs.WriteByte('\n')
	}
	if refs.Len() == 0 {
		return map[string]bool{}, nil
	}
	cmd := command{dir: r.Store, input: []byte(refs.String())}
	info, err := cmd.line("for-each-ref", "--stdin", pinFormat)
	if err != nil {
		return nil, fmt.Errorf("inspect private pins: %w", err)
	}
	found := make(map[string]bool, len(ids))
	for _, line := range strings.Split(info, "\n") {
		if oid, ok := directPinID(line); ok {
			found[oid] = true
		}
	}
	return found, nil
}

func (r *Repo) reachable(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	cmd := command{dir: r.Store, input: []byte(strings.Join(ids, "\n") + "\n")}
	_, err := cmd.run("rev-list", "--objects", "--quiet", "--missing=error", "--stdin")
	return err
}

func (r *Repo) Verify(oid string) error {
	checked := mediaAudit{}
	broken, err := r.auditPins([]string{oid}, checked)
	if err != nil {
		return err
	}
	if len(broken) != 0 {
		if err := r.verifyMedia(oid, checked); errors.Is(err, errMissingMedia) {
			return err
		}
		return fmt.Errorf("missing, mismatched or incomplete private pin %s", oid)
	}
	return nil
}

// AuditPins returns sorted, unique IDs with missing objects, missing pins or
// mismatched refs. Check the healthy case with just one reference query and
// one traversal of the shared object graph. Never repair a pin here.
func (r *Repo) AuditPins(oids []string) ([]string, error) {
	return r.auditPins(oids, mediaAudit{})
}

func (r *Repo) auditPins(oids []string, checked mediaAudit) ([]string, error) {
	if err := r.checkStore(false); err != nil {
		return nil, err
	}
	ids := slices.Clone(oids)
	sort.Strings(ids)
	ids = slices.Compact(ids)
	for _, oid := range ids {
		if err := r.validateOID(oid); err != nil {
			return nil, err
		}
	}
	broken := make([]string, 0)
	if len(ids) == 0 {
		return broken, nil
	}
	if err := r.auditBatch(ids, &broken); err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	for _, oid := range broken {
		missing[oid] = true
	}
	for _, oid := range ids {
		if missing[oid] {
			continue
		}
		objects, ok := r.cachedMediaList(oid)
		if !ok {
			var err error
			objects, err = r.LFSObjects(oid)
			if err != nil {
				return nil, err
			}
		}
		if err := r.verifyObjects(objects, checked); err != nil {
			broken = append(broken, oid)
		}
	}
	sort.Strings(broken)
	return broken, nil
}

func (r *Repo) auditBatch(ids []string, broken *[]string) error {
	found, err := r.directPins(ids)
	if err == nil {
		good := make([]string, 0, len(ids))
		for _, oid := range ids {
			if found[oid] {
				good = append(good, oid)
			}
		}
		err = r.reachable(good)
		if err == nil {
			for _, oid := range ids {
				if !found[oid] {
					*broken = append(*broken, oid)
				}
			}
			return nil
		}
	}
	// A missing object makes Git abort a whole query. Bisect only that
	// failing set so healthy siblings keep their verification credit.
	if !exited(err, 128) {
		return err
	}
	if len(ids) == 1 {
		*broken = append(*broken, ids[0])
		return nil
	}
	mid := len(ids) / 2
	if err := r.auditBatch(ids[:mid], broken); err != nil {
		return err
	}
	return r.auditBatch(ids[mid:], broken)
}

// Fsck checks object contents as well as connectivity across the entire
// private store. This is intentionally separate from the per-pin hot path.
func (r *Repo) Fsck() error {
	if err := r.checkStore(false); err != nil {
		return err
	}
	_, err := (command{dir: r.Store}).run("fsck", "--full", "--no-reflogs", "--no-dangling", "--no-progress")
	if err != nil {
		return fmt.Errorf("private Git integrity check failed: %w", err)
	}
	refs, err := (command{dir: r.Store}).line("for-each-ref", pinFormat, "refs/atc/pins/")
	if err != nil || refs == "" {
		return err
	}
	checked := mediaAudit{}
	for _, line := range strings.Split(refs, "\n") {
		oid, ok := directPinID(line)
		if !ok || !r.validPinPath(oid) {
			return errors.New("mismatched or redirected private pin")
		}
		if err = r.verifyMedia(oid, checked); err != nil {
			return err
		}
	}
	return nil
}

// FirstParentChain returns only the linear task contribution after ancestor,
// in review order. A merge or a different fork must not enter delivery.
func (r *Repo) FirstParentChain(ancestor, tip string) ([]string, error) {
	if err := r.validateOID(ancestor); err != nil {
		return nil, err
	}
	if err := r.validateOID(tip); err != nil {
		return nil, err
	}
	raw, err := (command{dir: r.Store}).line("rev-list", "--first-parent", "--parents",
		"--reverse", ancestor+".."+tip)
	if err != nil {
		return nil, err
	}
	if ancestor == tip {
		return nil, nil
	}
	var chain []string
	prev := ancestor
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[1] != prev || r.validateOID(fields[0]) != nil {
			return nil, errors.New("expected a linear task history from the selected ancestor")
		}
		prev = fields[0]
		chain = append(chain, prev)
	}
	if prev != tip {
		return nil, errors.New("incomplete task history")
	}
	return chain, nil
}

func (r *Repo) orderedSelection(selection map[string]Captured, preview bool) ([]string, error) {
	if len(selection) == 0 {
		return nil, errors.New("empty selection")
	}
	paths := make([]string, 0, len(selection))
	for path, c := range selection {
		if err := validateName(path); err != nil {
			return nil, err
		}
		switch c.Mode {
		case "":
			if c.OID != "" || len(c.Data) != 0 || c.LFS != nil {
				return nil, fmt.Errorf("invalid absent entry for %q", path)
			}
		case "120000":
			if !preview {
				return nil, fmt.Errorf("cannot checkpoint symlink %q", path)
			}
			fallthrough
		case "100644", "100755":
			if len(c.Data) > maxFile {
				return nil, fmt.Errorf("capture too large for %q", path)
			}
			if c.LFS != nil && (!c.LFS.valid() || !bytes.Equal(c.Data, c.LFS.pointer())) {
				return nil, fmt.Errorf("captured Git LFS pointer differs from reviewed object for %q", path)
			}
			oid, err := blobID(r.Format, c.Data)
			if err != nil || oid != c.OID {
				return nil, fmt.Errorf("frozen bytes do not match reviewed entry for %q", path)
			}
		default:
			return nil, fmt.Errorf("unsupported mode for %q", path)
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

// WriteTree creates a private index, seeded solely from parent. Index updates
// consume NUL-terminated exact entries. No live worktree staging is involved.
func (r *Repo) WriteTree(parent string, selection map[string]Captured) (string, error) {
	if err := r.checkStore(true); err != nil {
		return "", err
	}
	return r.writeTree(parent, selection, false)
}

func (r *Repo) writeTree(parent string, selection map[string]Captured, preview bool) (string, error) {
	if err := r.validateOID(parent); err != nil {
		return "", err
	}
	paths, err := r.orderedSelection(selection, preview)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(r.Store, ".atc-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	cmd := command{dir: r.Store, index: filepath.Join(tmp, "index")}
	if _, err := cmd.run("read-tree", parent); err != nil {
		return "", fmt.Errorf("seed candidate index: %w", err)
	}
	var updates bytes.Buffer
	for _, path := range paths {
		if selection[path].Mode == "" {
			fmt.Fprintf(&updates, "0 %s\t%s\x00", strings.Repeat("0", len(parent)), path)
		}
	}
	for _, path := range paths {
		f := selection[path]
		if f.Mode == "" {
			continue
		}
		cmd.input = f.Data
		oid, err := cmd.oid("hash-object", "-w", "--no-filters", "--stdin")
		if err != nil {
			return "", fmt.Errorf("store frozen file %q: %w", path, err)
		}
		if oid != f.OID {
			return "", fmt.Errorf("stored bytes do not match preview for %q", path)
		}
		fmt.Fprintf(&updates, "%s %s\t%s\x00", f.Mode, oid, path)
	}
	cmd.input = updates.Bytes()
	if _, err := cmd.run("update-index", "-z", "--index-info"); err != nil {
		return "", fmt.Errorf("write candidate entries: %w", err)
	}
	cmd.input = nil
	tree, err := cmd.oid("write-tree")
	if err != nil {
		return "", err
	}
	if preview {
		err = r.validateDelta(parent, tree, selection)
	} else {
		err = r.Validate(parent, tree, selection)
	}
	if err != nil {
		return "", err
	}
	return tree, nil
}

// commit uses logical timestamps after the newest parent. Identical ordered
// inputs and messages produce identical private commits across previews and
// recovery. The coordinator records wall time and worker attribution.
func (r *Repo) commit(tree, message string, parents ...string) (string, error) {
	if strings.TrimSpace(message) == "" || strings.IndexByte(message, 0) >= 0 {
		return "", errors.New("a non-empty commit message without NUL is required")
	}
	if err := r.validateOID(tree); err != nil {
		return "", err
	}
	args := []string{"commit-tree", tree}
	for _, parent := range parents {
		if err := r.validateOID(parent); err != nil {
			return "", err
		}
		args = append(args, "-p", parent)
	}
	cmd := command{dir: r.Store}
	times, err := cmd.line(append([]string{"log", "--no-walk=unsorted", "--format=%ct", "--no-show-signature"}, parents...)...)
	if err != nil {
		return "", err
	}
	var newest int64
	for _, ts := range strings.Split(times, "\n") {
		n, err := strconv.ParseInt(ts, 10, 64)
		if err != nil || n < 0 || n >= 1<<62 {
			return "", errors.New("invalid parent timestamp")
		}
		newest = max(newest, n)
	}
	cmd.date = fmt.Sprintf("@%d +0000", newest+1)
	cmd.input = []byte(strings.TrimSuffix(message, "\n") + "\n")
	oid, err := cmd.oid(args...)
	if err != nil {
		return "", fmt.Errorf("create private commit: %w", err)
	}
	cmd.input = nil
	header, err := cmd.line("log", "-1", "--no-show-signature", "--format=%T %P", oid)
	if err != nil {
		return "", err
	}
	if header != tree+" "+strings.Join(parents, " ") {
		return "", errors.New("private commit tree or ancestry mismatch")
	}
	return oid, nil
}

func (r *Repo) Commit(parent string, selection map[string]Captured, message string) (string, error) {
	if err := r.checkStore(false); err != nil {
		return "", err
	}
	tree, err := r.writeTree(parent, selection, false)
	if err != nil {
		return "", err
	}
	for path, c := range selection {
		if c.LFS != nil && c.Identity != "" {
			if err := r.retainLFS(r, []string{path}, *c.LFS, c.Identity, c.Pointer); err != nil {
				return "", err
			}
		}
	}
	return r.commit(tree, message, parent)
}

func (r *Repo) mergeTree(base, left, right string) (string, error) {
	args := []string{"merge-tree", "--write-tree", "--no-messages", "--name-only", "-z"}
	if base != "" {
		args = append(args, "--merge-base="+base)
	}
	raw, err := (command{dir: r.Store}).run(append(args, left, right)...)
	if exited(err, 1) {
		if fields, e := records(raw); e == nil && len(fields) > 1 {
			// Keep error messages bounded even for a broad tree conflict.
			return "", fmt.Errorf("%w at %q", ErrConflict, fields[1:min(len(fields), 9)])
		}
		return "", ErrConflict
	}
	if err != nil {
		return "", err
	}
	fields, err := records(raw)
	if err != nil || len(fields) != 1 || r.validateOID(fields[0]) != nil {
		return "", errors.New("invalid Git merge result")
	}
	return fields[0], nil
}

// Compose omits redundant ancestors and folds the remaining tips in the
// caller's deterministic task-ID order, never Git's traversal order.
func (r *Repo) Compose(base string, tips []string) (string, error) {
	if err := r.checkStore(false); err != nil {
		return "", err
	}
	return r.compose(base, tips)
}

// CompositionPreview proposes one replacement in the same task order as
// Compose. ReplayFrom identifies the old parent of a restack. A normal
// checkpoint supplies frozen file entries instead.
type CompositionPreview struct {
	Base, Integration  string
	Tips               []string
	Replace            int
	Parent, ReplayFrom string
	Selection          map[string]Captured
}

// PreviewComposition never writes candidate objects to the retained store.
func (r *Repo) PreviewComposition(p CompositionPreview) error {
	if err := r.checkStore(false); err != nil {
		return err
	}
	if p.Replace < 0 || p.Replace >= len(p.Tips) {
		return errors.New("missing proposed task in integration")
	}
	return r.withScratch(func(scratch *Repo) error {
		proposed := slices.Clone(p.Tips)
		var candidate string
		var err error
		if p.ReplayFrom != "" {
			candidate, err = scratch.replay(p.ReplayFrom, p.Tips[p.Replace], p.Parent, "ATC preview")
		} else {
			tree, e := scratch.writeTree(p.Parent, p.Selection, false)
			if e != nil {
				return e
			}
			candidate, err = scratch.commit(tree, "ATC preview", p.Parent)
		}
		if err != nil {
			return err
		}
		proposed[p.Replace] = candidate
		result, err := scratch.compose(p.Base, proposed)
		if err != nil {
			return err
		}
		if p.ReplayFrom != "" {
			paths, err := scratch.DiffPaths(p.Integration, result)
			if err != nil {
				return err
			}
			if len(paths) > 0 {
				return fmt.Errorf("%w: restack would change %q", ErrConflict, paths[0])
			}
			return nil
		}
		if err = scratch.Validate(p.Integration, result, p.Selection); err != nil {
			return fmt.Errorf("%w: unexpected integration scope: %v", ErrConflict, err)
		}
		return nil
	})
}

func (r *Repo) compose(base string, tips []string) (string, error) {
	if err := r.validateOID(base); err != nil {
		return "", err
	}
	seen := make(map[string]bool)
	var ordered []string
	for _, tip := range tips {
		if err := r.validateOID(tip); err != nil {
			return "", err
		}
		if !seen[tip] && tip != base {
			ordered = append(ordered, tip)
			seen[tip] = true
		}
	}
	if len(ordered) == 0 {
		if _, err := r.Tree(base); err != nil {
			return "", err
		}
		return base, nil
	}
	cmd := command{dir: r.Store}
	common, err := cmd.oid(append([]string{"merge-base", "--octopus", base}, ordered...)...)
	if err != nil || common != base {
		return "", errors.New("task tips do not share the imported base")
	}
	if len(ordered) == 1 {
		return ordered[0], nil
	}
	independent, err := cmd.line(append([]string{"merge-base", "--independent"}, ordered...)...)
	if err != nil {
		return "", err
	}
	keep := make(map[string]bool)
	for _, oid := range strings.Split(independent, "\n") {
		if !seen[oid] {
			return "", errors.New("unexpected independent tip")
		}
		keep[oid] = true
	}
	var result string
	for _, tip := range ordered {
		if !keep[tip] {
			continue
		}
		if result == "" {
			result = tip
			continue
		}
		tree, err := r.mergeTree("", result, tip)
		if err != nil {
			return "", fmt.Errorf("compose task tips: %w", err)
		}
		result, err = r.commit(tree, "ATC integration", result, tip)
		if err != nil {
			return "", err
		}
	}
	return result, nil
}

// Replay moves exactly the reviewed whole-file contribution. If the new
// parent also touches one of those files, a clean textual merge is insufficient
// evidence of ownership. Require explicit reconciliation instead.
func (r *Repo) Replay(oldParent, oldTip, newParent, message string) (string, error) {
	if err := r.checkStore(false); err != nil {
		return "", err
	}
	return r.replay(oldParent, oldTip, newParent, message)
}

func (r *Repo) replay(oldParent, oldTip, newParent, message string) (string, error) {
	if err := r.validateOID(newParent); err != nil {
		return "", err
	}
	if _, err := r.FirstParentChain(oldParent, oldTip); err != nil {
		return "", err
	}
	if oldParent == oldTip {
		if _, err := r.Tree(newParent); err != nil {
			return "", err
		}
		return newParent, nil
	}
	entries, err := r.delta(oldParent, oldTip)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		// A nonempty history can revert its entire contribution.
		// Preserve a distinct replacement checkpoint on the new
		// parent without relaxing ordinary nonempty selections.
		tree, err := r.Tree(newParent)
		if err != nil {
			return "", err
		}
		return r.commit(tree, message, newParent)
	}
	paths := make([]string, 0, len(entries))
	for p := range entries {
		paths = append(paths, p)
	}
	old, err := r.Entries(oldParent, paths)
	if err != nil {
		return "", err
	}
	newBase, err := r.Entries(newParent, paths)
	if err != nil {
		return "", err
	}
	selection := make(map[string]Captured, len(paths))
	for _, p := range paths {
		if old[p] != newBase[p] {
			return "", fmt.Errorf("%w: parent also changed %q, review required", ErrConflict, p)
		}
		selection[p] = Captured{Entry: entries[p]}
	}
	tree, err := r.mergeTree(oldParent, newParent, oldTip)
	if err != nil {
		return "", err
	}
	// A parent can switch the meaning of an identical blob by changing
	// attributes alone. Preserve the old tip's projection of the reviewed
	// contribution, even when the replay produces the expected Git tree.
	empty, err := blobID(r.Format, nil)
	if err != nil {
		return "", err
	}
	regular := slices.DeleteFunc(paths, func(path string) bool {
		e := entries[path]
		return e.OID == "" || e.OID == empty || e.Mode == "120000"
	})
	previous, err := attributes(r.Store, oldTip, regular, true)
	if err != nil {
		return "", err
	}
	current, err := attributes(r.Store, tree, regular, true)
	if err != nil {
		return "", err
	}
	for _, path := range regular {
		if previous[path] != current[path] {
			return "", fmt.Errorf("%w: restack changes Git LFS tracking for %q", ErrConflict, path)
		}
	}
	if err := r.Validate(newParent, tree, selection); err != nil {
		return "", fmt.Errorf("restack changes reviewed contribution: %w", err)
	}
	return r.commit(tree, message, newParent)
}
