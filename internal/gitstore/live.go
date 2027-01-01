package gitstore

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// records rejects partial records as well as empty names. Tabs and newlines in
// names have no special significance outside the fixed Git header.
func records(data []byte) ([]string, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if data[len(data)-1] != 0 {
		return nil, errors.New("incomplete NUL-delimited Git output")
	}
	return strings.Split(string(data[:len(data)-1]), "\x00"), nil
}

// ErrIndexReview identifies a live Git state that cannot be certified.
// Callers can distinguish this from a failure to run Git or read its output.
var ErrIndexReview = errors.New("unmerged or hidden index entries require review")

// ErrUnsupportedCheckout identifies inputs this Git projection cannot
// represent. Keep setup diagnostics separate from I/O failures.
var ErrUnsupportedCheckout = errors.New("unsupported checkout")

func (r *Repo) index() ([]byte, []string, error) {
	raw, err := (command{dir: r.Root}).run("ls-files", "--stage", "-v", "-z")
	if err != nil {
		return nil, nil, err
	}
	empty, err := blobID(r.Format, nil)
	if err != nil {
		return nil, nil, err
	}
	suffix := []byte(" " + empty + " 0")
	var candidates []string
	// The tag is lowercase for assume-unchanged, S for skip-worktree and M
	// for unmerged. No scope of a hidden or unmerged index can be certified.
	for rest := raw; len(rest) != 0; {
		rec, tail, ok := bytes.Cut(rest, []byte{0})
		if !ok || !bytes.HasPrefix(rec, []byte("H ")) {
			return nil, nil, ErrIndexReview
		}
		if bytes.HasPrefix(rec, []byte("H 160000 ")) {
			return nil, nil, fmt.Errorf("%w. Submodules are unsupported", ErrUnsupportedCheckout)
		}
		head, path, found := bytes.Cut(rec, []byte{'\t'})
		if found && bytes.HasSuffix(head, suffix) {
			candidates = append(candidates, string(path))
		}
		rest = tail
	}
	return raw, candidates, nil
}

// ls-files represents both staged empty files and intent-to-add entries
// with the empty blob ID. Ask Git which candidates would really be
// included in a commit, using the empty tree to include tracked empties.
func (r *Repo) intentOnly(candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	tree, err := gitObjectID(r.Format, "tree", nil)
	if err != nil {
		return nil, err
	}
	args := []string{"diff", "--cached", "--ita-invisible-in-index", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", tree, "--"}
	size := 0
	for _, path := range candidates {
		size += len(path) + 1
	}
	if size < 96<<10 {
		args = append(args, candidates...)
	}
	raw, err := (command{dir: r.Root}).run(args...)
	if err != nil {
		return nil, err
	}
	names, err := records(raw)
	if err != nil {
		return nil, err
	}
	staged := make(map[string]bool, len(names))
	for _, path := range names {
		staged[path] = true
	}
	var intents []string
	for _, path := range candidates {
		if !staged[path] {
			intents = append(intents, path)
		}
	}
	return intents, nil
}

// IndexDigest covers path, mode, blob, stage and intent to add. Keep
// existing fingerprints for indexes without any intent-only entries.
func (r *Repo) IndexDigest() (string, error) {
	raw, candidates, err := r.index()
	if err != nil {
		return "", err
	}
	intents, err := r.intentOnly(candidates)
	if err != nil {
		return "", err
	}
	if len(intents) > 0 {
		raw = append(raw, "\x00intent-to-add\x00"...)
		raw = append(raw, nulNames(intents, "")...)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

func (r *Repo) parseEntries(raw []byte, index bool, paths []string) (map[string]Entry, error) {
	recs, err := records(raw)
	if err != nil {
		return nil, err
	}
	selected := make(map[string]bool, len(paths))
	directories := make(map[string]bool)
	for _, path := range paths {
		selected[path] = true
		if index {
			for parent := parentPath(path); parent != ""; parent = parentPath(parent) {
				directories[parent] = true
			}
		}
	}
	out := make(map[string]Entry)
	for _, rec := range recs {
		header, path, ok := strings.Cut(rec, "\t")
		if !ok {
			return nil, errors.New("malformed Git entry")
		}
		if err := validateName(path); err != nil {
			return nil, err
		}
		if directories[path] {
			return nil, fmt.Errorf("file/directory replacement at %q requires review", path)
		}
		if paths != nil && !selected[path] {
			if index {
				for parent := parentPath(path); parent != ""; parent = parentPath(parent) {
					if selected[parent] {
						return nil, fmt.Errorf("directory/file replacement at %q requires review", parent)
					}
				}
			}
			continue
		}
		fields := strings.Split(header, " ")
		var e Entry
		if index && len(fields) == 4 && fields[0] == "H" && fields[3] == "0" {
			e = Entry{fields[1], fields[2]}
		} else if !index && len(fields) == 3 && fields[1] == "blob" {
			e = Entry{fields[0], fields[2]}
		} else {
			return nil, fmt.Errorf("%w. Unsupported entry or submodule at %q", ErrUnsupportedCheckout, path)
		}
		if err := r.validateOID(e.OID); err != nil {
			return nil, err
		}
		if e.Mode != "100644" && e.Mode != "100755" && e.Mode != "120000" {
			return nil, fmt.Errorf("unsupported Git mode %q at %q", e.Mode, path)
		}
		if _, exists := out[path]; exists {
			return nil, fmt.Errorf("ambiguous Git entry %q", path)
		}
		out[path] = e
	}
	return out, nil
}

func parentPath(path string) string {
	if i := strings.LastIndexByte(path, '/'); i > 0 {
		return path[:i]
	}
	return ""
}

func (r *Repo) entriesAt(dir, rev string, paths []string) (map[string]Entry, error) {
	if err := r.validateOID(rev); err != nil {
		return nil, err
	}
	args := []string{"ls-tree", "-r", "-z", "--full-tree", rev, "--"}
	n := 0
	for _, p := range paths {
		if err := validateName(p); err != nil {
			return nil, err
		}
		n += len(p) + 1
	}
	// Avoid ARG_MAX for large selections. parseEntries always enforces
	// exact membership, including when ls-tree would expand a directory.
	if n < 96<<10 {
		args = append(args, paths...)
	}
	raw, err := (command{dir: dir}).run(args...)
	if err != nil {
		return nil, err
	}
	return r.parseEntries(raw, false, paths)
}

// Entries returns exact non-absent entries. A nil selection reads the tree.
func (r *Repo) Entries(rev string, paths []string) (map[string]Entry, error) {
	return r.entriesAt(r.Store, rev, paths)
}

// ParseTree validates a full, unabridged git ls-tree -r -z --full-tree response.
func (r *Repo) ParseTree(raw []byte) (map[string]Entry, error) {
	return r.parseEntries(raw, false, nil)
}

// CheckIndex compares only the selected paths. Pre-existing human edits
// elsewhere in the index are expressly allowed.
func (r *Repo) CheckIndex(base string, paths []string) error {
	if len(paths) == 0 {
		return errors.New("empty index selection")
	}
	b, err := r.Entries(base, paths)
	if err != nil {
		return err
	}
	raw, candidates, err := r.index()
	if err != nil {
		return err
	}
	index, err := r.parseEntries(raw, true, paths)
	if err != nil {
		return err
	}
	for _, path := range paths {
		if b[path] != index[path] {
			return fmt.Errorf("protected staged change at %q", path)
		}
	}
	var empty []string
	for _, path := range candidates {
		if _, ok := index[path]; ok {
			empty = append(empty, path)
		}
	}
	intents, err := r.intentOnly(empty)
	if err != nil {
		return err
	}
	if len(intents) > 0 {
		return fmt.Errorf("protected intent to add at %q", intents[0])
	}
	return nil
}

const driverPattern = `filter\..*\.(clean|process)|filter\.lfs\.smudge|lfs\.extension\..*\.(clean|smudge)`

var errDrivers = fmt.Errorf("%w. Only standard Git LFS filter commands are supported", ErrUnsupportedCheckout)

// StandardLFSDriver recognizes the stock settings written by git lfs install, including
// --skip-smudge. Never treat the driver name alone as an authorization.
func StandardLFSDriver(key, value string) bool {
	switch key {
	case "filter.lfs.clean":
		return value == "git-lfs clean -- %f" || value == "git-lfs clean %f"
	case "filter.lfs.process":
		return value == "git-lfs filter-process" || value == "git-lfs filter-process --skip"
	case "filter.lfs.smudge":
		return value == "git-lfs smudge -- %f" || value == "git-lfs smudge --skip -- %f" || value == "git-lfs smudge %f"
	}
	return false
}

// ReportedChanges reads the staged and untracked classifications from
// Git. Use this alone only when every tracked input is checked separately.
func (r *Repo) ReportedChanges() (map[string]string, error) {
	if err := r.CheckSettings(); err != nil {
		return nil, err
	}
	changes, err := status(command{dir: r.Root}, "all")
	return r.cleanStatus(changes, err)
}

// Changes supplements ordinary status with a clean index populated from
// HEAD. Even normal Git stat checks can miss same-size writes within one
// second when a tool preserves timestamps. A fresh index has no cached
// stat data. Keep the original XY classifications for staged edits.
func (r *Repo) Changes() (map[string]string, error) {
	return r.cleanStatus(r.changes(r.Root, "HEAD"))
}

// ChangesFrom includes paths that changed when a user advanced HEAD
// outside ATC. Git compares HEAD with the temporary index and the index
// with disk. A caller comparing live files with a private integration
// needs candidates from both comparisons, even on a clean branch.
func (r *Repo) ChangesFrom(base string) (map[string]string, error) {
	if err := r.validateOID(base); err != nil {
		return nil, err
	}
	// The old branch and all of its objects may have been collected in
	// the live repository. Only the private store promises to keep base.
	if err := r.checkStore(false); err != nil {
		return nil, err
	}
	return r.changes(r.Store, base)
}

func (r *Repo) changes(sourceDir, base string) (map[string]string, error) {
	if err := r.CheckSettings(); err != nil {
		return nil, err
	}
	// Discover raw file edits even if a new or ignored .gitattributes
	// would normalize them away. Actual diffs still use the attributes
	// from their selected tree. Git always reads info/attributes as well.
	source, err := gitObjectID(r.Format, "tree", nil)
	if err != nil {
		return nil, err
	}
	live := command{dir: r.Root, attrSource: source}
	// If the index matches HEAD the fresh index can provide the entire
	// status, including untracked files, in one working-tree scan.
	_, staged := live.run("diff", "--cached", "--quiet", "--ita-visible-in-index", "--no-ext-diff", "--no-textconv", "--no-renames", "HEAD", "--")
	if staged == nil {
		// A tracked empty file removed from the index and added back
		// with -N compares equal in the visible view. Its staged deletion
		// still requires the real index's status classification.
		_, staged = live.run("diff", "--cached", "--quiet", "--ita-invisible-in-index", "--no-ext-diff", "--no-textconv", "--no-renames", "HEAD", "--")
	}
	if staged != nil && !exited(staged, 1) {
		return nil, staged
	}
	dir, err := r.scratchDir("atc-status-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	scratch := command{dir: r.Root, index: filepath.Join(dir, "index"), attrSource: source}
	// Share only this disposable index between the tree reader and the
	// live status process. Neither repository borrows the other's objects.
	if _, err := (command{dir: sourceDir, index: scratch.index}).run("read-tree", base); err != nil {
		return nil, err
	}
	if staged == nil {
		return status(scratch, "all")
	}
	out, err := status(live, "all")
	if err != nil {
		return nil, err
	}
	tracked, err := status(scratch, "no")
	if err != nil {
		return nil, err
	}
	for path, xy := range tracked {
		if _, known := out[path]; !known {
			out[path] = xy
		}
	}
	return out, nil
}

func status(cmd command, untracked string) (map[string]string, error) {
	raw, err := cmd.run("status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files="+untracked, "--ignore-submodules=all")
	if err != nil {
		return nil, err
	}
	recs, err := records(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(recs))
	for _, rec := range recs {
		if len(rec) < 4 || rec[2] != ' ' {
			return nil, errors.New("malformed Git status record")
		}
		path := rec[3:]
		if err := validateName(path); err != nil {
			return nil, err
		}
		switch rec[:2] {
		case "DD", "AU", "UD", "UA", "DU", "AA", "UU":
			return nil, fmt.Errorf("unmerged path %q requires review", path)
		}
		if _, seen := out[path]; seen {
			// A staged deletion followed by an untracked re-creation.
			out[path] = "D?"
		} else {
			out[path] = rec[:2]
		}
	}
	return out, nil
}

// CheckCheckout reports unsupported checkout settings and committed source
// inputs without importing them or changing live files.
func (r *Repo) CheckCheckout(base string) error {
	_, err := r.InspectCheckout(base)
	return err
}

// InspectCheckout also reports nonempty payloads selected by committed
// attributes. Existing private media can satisfy later reinspection.
func (r Repo) InspectCheckout(base string) (map[string]LFSObject, error) {
	cmd := command{dir: r.Root}
	shallow, err := cmd.line("rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	if shallow != "false" {
		return nil, fmt.Errorf("%w. A shallow history cannot be imported independently", ErrUnsupportedCheckout)
	}
	if err := r.CheckSettings(); err != nil {
		return nil, err
	}
	objects, err := r.revisionObjects(r.Root, base)
	if err != nil {
		return nil, err
	}
	if len(objects) > 0 {
		r.storage, err = r.LFSStorage()
		if err != nil {
			return nil, err
		}
	}
	for o, paths := range mediaSources(objects) {
		f, err := r.sourceLFS(paths, o, "", false)
		if err == nil {
			err = o.copy(io.Discard, f)
			f.Close()
		}
		if err != nil && (r.Store == "" || r.WriteLFS(o, io.Discard) != nil) {
			return objects, fmt.Errorf("%w. Git LFS object %s for %q missing or corrupt. Fetch or restore the object and retry", ErrUnsupportedCheckout, o.OID, paths[0])
		}
	}
	return objects, nil
}

// CheckSettings reads the effective checkout policy. A --local query
// alone misses included files and worktree-specific overrides. System
// and global configuration are already excluded by command.run.
func (r *Repo) CheckSettings() error {
	data, err := (command{dir: r.Root}).run("config", "--null", "--get-regexp", `^(core\.(ignorecase|sparsecheckout|autocrlf)|`+driverPattern+")$")
	if exited(err, 1) {
		return r.checkLocalAttributes()
	}
	if err != nil {
		return err
	}
	settings, err := records(data)
	if err != nil {
		return err
	}
	effective := map[string]string{}
	for _, record := range settings {
		key, value, _ := strings.Cut(record, "\n")
		if strings.HasPrefix(key, "filter.") && !StandardLFSDriver(key, value) {
			return errDrivers
		}
		if strings.HasPrefix(key, "lfs.extension.") {
			return fmt.Errorf("%w. Git LFS extension transforms require separate review", ErrUnsupportedCheckout)
		}
		effective[key] = value
	}
	for _, key := range []string{"core.ignorecase", "core.sparsecheckout", "core.autocrlf"} {
		value, ok := effective[key]
		if !ok {
			continue
		}
		switch strings.ToLower(value) {
		case "false", "no", "0", "off":
		default:
			return fmt.Errorf("%w setting %s", ErrUnsupportedCheckout, key)
		}
	}
	return r.checkLocalAttributes()
}

// The shared Git directory can override every attribute source, including
// an empty tree. Avoid a full path scan for the common case with no local
// overrides. Allow harmless attributes such as language and diff hints.
func (r *Repo) checkLocalAttributes() error {
	info, err := os.Lstat(filepath.Join(r.CommonDir, "info", "attributes"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w. Expected a regular Git info/attributes file", ErrUnsupportedCheckout)
	}
	if info.Size() == 0 {
		return nil
	}
	source, err := gitObjectID(r.Format, "tree", nil)
	if err != nil {
		return err
	}
	head, err := r.Head()
	if err != nil {
		return err
	}
	// A staged deletion must not hide a committed rule or its payload.
	raw, err := (command{dir: r.Root}).run("ls-files", "-z", "--cached", "--with-tree="+head)
	if err != nil {
		return err
	}
	paths, err := records(raw)
	if err != nil {
		return err
	}
	tracked, err := attributes(r.Root, source, paths, true)
	if err != nil || len(paths) == 0 {
		return err
	}
	if len(tracked) != 0 {
		return fmt.Errorf("%w. Git LFS requires versioned attributes", ErrUnsupportedCheckout)
	}
	return r.checkMaskedFilters(head, paths, raw)
}

// An empty tree cannot distinguish !filter from an absent rule. Ask Git
// for the filters that would apply without info/attributes, including
// macros. A harmless reset on an ordinary file should still work.
func (r *Repo) checkMaskedFilters(head string, paths []string, raw []byte) error {
	dir, err := r.scratchDir("atc-attributes-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := (command{dir: dir}).run("init", "--bare", "--quiet", "--template=", "--object-format="+r.Format, "--initial-branch=atc"); err != nil {
		return err
	}
	// Only the disposable repository borrows objects, read-only.
	alt := filepath.Join(dir, "objects", "info", "alternates")
	if err := os.MkdirAll(filepath.Dir(alt), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(alt, []byte(filepath.Join(r.CommonDir, "objects")+"\n"), 0600); err != nil {
		return err
	}
	for _, view := range []struct {
		index   string
		options []string
	}{
		{"", []string{"--source=" + head}},
		{filepath.Join(r.GitDir, "index"), []string{"--cached"}},
		{emptyAttributeIndex, nil},
	} {
		cmd := command{dir: r.Root, index: view.index, input: raw}
		args := []string{"--git-dir=" + dir, "--work-tree=" + r.Root, "check-attr", "-z", "--stdin"}
		args = append(args, view.options...)
		out, err := cmd.run(append(args, ConversionAttributes()...)...)
		if err != nil {
			return err
		}
		plain, err := ParseAttributes(out, paths, false)
		if err != nil {
			return err
		}
		if len(plain) == 0 {
			continue
		}
		candidates := make([]string, 0, len(plain))
		for _, path := range paths {
			if plain[path] {
				candidates = append(candidates, path)
			}
		}
		effective, err := queryAttributes(cmd, candidates, false, view.options...)
		if err != nil {
			return err
		}
		for _, path := range candidates {
			if !effective[path] {
				return fmt.Errorf("%w. Git info/attributes masks the Git LFS filter for %q", ErrUnsupportedCheckout, path)
			}
		}
	}
	return nil
}

// LiveView batches attribute lookup for one observation. Do not reuse it
// across edits, approval checks or generation changes.
func (r Repo) LiveView(paths []string) (*Repo, error) {
	var err error
	r.liveLFS, err = attributes(r.Root, "", paths, false)
	return &r, err
}

// Raw status compares hydrated files against Git pointer blobs. The second
// column describes changes since staging, so compare with the index's rules
// and entries. Preserve the first column even for matching expanded files.
func (r *Repo) cleanStatus(changes map[string]string, err error) (map[string]string, error) {
	if err != nil || len(changes) == 0 {
		return changes, err
	}
	var paths []string
	for path, xy := range changes {
		if xy[1] == 'M' {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return changes, nil
	}
	tracked, err := queryAttributes(command{dir: r.Root}, paths, false, "--cached")
	if err != nil || len(tracked) == 0 {
		return changes, err
	}
	raw, _, err := r.index()
	if err != nil {
		return nil, err
	}
	entries, err := r.parseEntries(raw, true, paths)
	if err != nil {
		return nil, err
	}
	for path := range tracked {
		f, err := r.CaptureAs(path, true)
		if err != nil || f.OID == "" || f.Entry != entries[path] {
			continue
		}
		if xy := changes[path]; xy[0] == ' ' {
			delete(changes, path)
		} else {
			changes[path] = xy[:1] + " "
		}
	}
	return changes, nil
}

func nulNames(paths []string, prefix string) []byte {
	var input bytes.Buffer
	for _, path := range paths {
		input.WriteString(prefix)
		input.WriteString(path)
		input.WriteByte(0)
	}
	return input.Bytes()
}

// Git normally falls back to the live index for missing attributes.
// A worker who deleted a rule needs the working tree's actual rules.
// A nonnumeric Linux procfs descriptor name is always absent, so
// Git sees an empty index without creating any temporary files.
const emptyAttributeIndex = "/proc/self/fd/atc-empty-index"

func attributes(dir, source string, paths []string, strict bool) (map[string]bool, error) {
	if source != "" {
		return queryAttributes(command{dir: dir}, paths, strict, "--source="+source)
	}
	return queryAttributes(command{dir: dir, index: emptyAttributeIndex}, paths, strict)
}

func queryAttributes(cmd command, paths []string, strict bool, options ...string) (map[string]bool, error) {
	tracked := map[string]bool{}
	if len(paths) == 0 {
		return tracked, nil
	}
	args := append([]string{"check-attr", "-z", "--stdin"}, options...)
	cmd.input = nulNames(paths, "")
	args = append(args, ConversionAttributes()...)
	raw, err := cmd.run(args...)
	if err != nil {
		return nil, err
	}
	return ParseAttributes(raw, paths, strict)
}

func ConversionAttributes() []string {
	return []string{"filter", "ident", "working-tree-encoding", "text", "eol", "crlf"}
}

func ParseAttributes(raw []byte, paths []string, strict bool) (map[string]bool, error) {
	tracked := map[string]bool{}
	names := ConversionAttributes()
	fields, err := records(raw)
	if err != nil {
		return nil, err
	}
	if len(fields) != len(paths)*len(names)*3 {
		return nil, errors.New("incomplete Git attribute report")
	}
	for i := 0; i < len(fields); i += 3 {
		path, name, value := fields[i], fields[i+1], fields[i+2]
		if path != paths[i/(3*len(names))] || name != names[(i/3)%len(names)] {
			return nil, errors.New("unexpected path in Git attribute report")
		}
		if value == "unspecified" || value == "unset" {
			continue
		}
		if name == "filter" && value == "lfs" {
			tracked[path] = true
			continue
		}
		if !strict {
			continue
		}
		return nil, fmt.Errorf("%w. Unsupported Git attribute %q at %q", ErrUnsupportedCheckout, name, path)
	}
	return tracked, nil
}

// CheckPaths runs before ownership and again before admission. It checks
// additions against ignore rules without letting a filename become a pathspec.
func (r *Repo) CheckPaths(paths []string) error {
	if len(paths) == 0 {
		return errors.New("empty path selection")
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if seen[path] {
			return fmt.Errorf("duplicate path %q", path)
		}
		if err := r.inspect(path); err != nil {
			return err
		}
		seen[path] = true
	}
	ignored, err := (command{dir: r.Root, input: nulNames(paths, "./")}).run("check-ignore", "--stdin", "-z")
	if err == nil {
		recs, err := records(ignored)
		if err != nil || len(recs) == 0 {
			return errors.New("invalid check-ignore response")
		}
		return fmt.Errorf("ignored path %q cannot be claimed", strings.TrimPrefix(recs[0], "./"))
	}
	if !exited(err, 1) {
		return err
	}
	_, err = attributes(r.Root, "", paths, true)
	return err
}
