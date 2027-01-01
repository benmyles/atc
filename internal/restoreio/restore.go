package restoreio

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

type staged struct {
	Path, Payload  string
	OriginalParent anchor
	Target         gitstore.Captured
}

type pair struct {
	Live, Private gitstore.Captured
	Parent        anchor
}

type step struct {
	change   Change
	stage    staged
	expected *pair
	active   *anchor
}

func record(i int, name string) string { return fmt.Sprintf("%06d.%s.json", i, name) }

var payloadName = regexp.MustCompile("^payload-[a-f0-9]{32}$")

func (j *journal) prepare(i int, c Change, started bool) (step, error) {
	item := step{change: c}
	s := &item.stage
	name := record(i, "before")
	exists, err := j.load(name, s)
	if err != nil {
		return item, err
	}
	if !exists {
		if started {
			return item, errors.New("missing restore precondition record")
		}
		old, err := c.capture(j.repo, c.Path)
		if err != nil {
			return item, err
		}
		if !exact(c.Before, old) {
			return item, fmt.Errorf("%q changed since restore preview", c.Path)
		}
		parent, a, err := j.walk(c.Path, nil, false)
		if err != nil {
			return item, err
		}
		if parent >= 0 {
			defer unix.Close(parent)
		}
		if parent < 0 && c.Before.OID != "" {
			return item, errors.New("parent changed during preflight")
		}
		mode, err := permissions(parent, c)
		if err != nil {
			return item, err
		}
		s.Path, s.OriginalParent = c.Path, a
		if c.After.OID != "" {
			s.Payload, err = create(j.fd, "payload-", mode, func(w io.Writer) error {
				if c.LFS != nil {
					return j.repo.WriteLFS(*c.LFS, w)
				}
				data, err := j.repo.Blob(c.After.OID)
				if err != nil {
					return err
				}
				_, err = w.Write(data)
				return err
			})
			if err != nil {
				return item, err
			}
			s.Target, err = c.capture(&j.private, s.Payload)
			if err != nil {
				return item, err
			}
		} else {
			var nonce [16]byte
			rand.Read(nonce[:])
			s.Payload = "payload-" + hex.EncodeToString(nonce[:])
		}
		if s.Target.Entry != c.After || s.Target.Pointer {
			return item, errors.New("staged entry differs from restore plan")
		}
		if err = j.save(name, s); err != nil {
			return item, err
		}
	}
	if s.Path != c.Path || !payloadName.MatchString(s.Payload) || s.Target.Entry != c.After ||
		s.OriginalParent.Depth < 0 || s.OriginalParent.Depth > strings.Count(c.Path, "/") {
		return item, errors.New("invalid restore precondition record")
	}
	var active anchor
	found, err := j.load(record(i, "active"), &active)
	if err != nil {
		return item, err
	}
	if found {
		if !started || active.Depth != strings.Count(c.Path, "/") {
			return item, errors.New("invalid active restore record")
		}
		item.active = &active
	}
	var done pair
	found, err = j.load(record(i, "after"), &done)
	if err != nil {
		return item, err
	}
	if found {
		if item.active == nil {
			return item, errors.New("missing active restore record")
		}
		item.expected = &done
	}
	return item, nil
}

func (j *journal) observe(s step) (pair, error) {
	var got pair
	if err := j.checkDir(); err != nil {
		return got, err
	}
	fd, pos, err := j.walk(s.change.Path, &s.stage.OriginalParent, false)
	if err != nil {
		return got, err
	}
	if fd >= 0 {
		defer unix.Close(fd)
	}
	if s.active != nil && (fd < 0 || *s.active != pos) {
		return got, errors.New("active restore parent changed")
	}
	got.Parent = pos
	got.Private, err = s.change.capture(&j.private, s.stage.Payload)
	if err != nil {
		return got, err
	}
	got.Live, err = s.change.capture(j.repo, s.change.Path)
	return got, err
}

// A previous process may have died after the swap and before recording it.
// Only the exact pair of moved inodes, modes and object IDs proves this case.
// If either side changed, keep both sides intact and stop for human review.
func (j *journal) inspect(s step) (pair, bool, error) {
	got, err := j.observe(s)
	if err != nil {
		return got, false, err
	}
	switch {
	case s.expected != nil:
		if s.expected.Parent == got.Parent && exact(s.expected.Live, got.Live) && exact(s.expected.Private, got.Private) &&
			moved(s.stage.Target, got.Live) && moved(s.change.Before, got.Private) {
			return got, true, nil
		}
	case exact(s.change.Before, got.Live) && exact(s.stage.Target, got.Private):
		return got, false, nil
	case s.active != nil && moved(s.stage.Target, got.Live) && moved(s.change.Before, got.Private):
		return got, true, nil
	}
	return got, false, errors.New("unknown restore state or external edit")
}

func (j *journal) identities(s step, parent int) ([2]fileID, error) {
	var ids [2]fileID
	var err error
	ids[0], err = identifyFile(parent, filepath.Base(s.change.Path))
	if err == nil {
		ids[1], err = identifyFile(j.fd, s.stage.Payload)
	}
	return ids, err
}

func (j *journal) swap(s step, parent int, previous [2]fileID) error {
	if err := j.checkDir(); err != nil {
		return err
	}
	fd, _, err := j.walk(s.change.Path, s.active, false)
	if err != nil {
		return err
	}
	if fd < 0 {
		return errors.New("restore parent no longer reachable")
	}
	defer unix.Close(fd)
	if current, err := j.identities(s, parent); err != nil {
		return err
	} else if current[1] != previous[1] || s.change.Before.OID != "" && current[0] != previous[0] {
		return errors.New("live or staged file changed immediately before swap")
	}
	path := filepath.Base(s.change.Path)
	switch {
	case s.change.Before.OID == "":
		return unix.Renameat2(j.fd, s.stage.Payload, parent, path, unix.RENAME_NOREPLACE)
	case s.change.After.OID == "":
		return unix.Renameat2(parent, path, j.fd, s.stage.Payload, unix.RENAME_NOREPLACE)
	default:
		return unix.Renameat2(j.fd, s.stage.Payload, parent, path, unix.RENAME_EXCHANGE)
	}
}

func (j *journal) install(i int, s *step) error {
	if s.expected != nil {
		return nil
	}
	parent, pos, err := j.walk(s.change.Path, &s.stage.OriginalParent, s.active == nil)
	if err != nil {
		return err
	}
	if parent < 0 {
		return errors.New("active restore parent missing")
	}
	defer unix.Close(parent)
	if s.active == nil {
		if err = j.save(record(i, "active"), pos); err != nil {
			return err
		}
		s.active = &pos
	} else if *s.active != pos {
		return errors.New("active restore parent changed")
	}
	if err = j.point("before-check", i); err != nil {
		return err
	}
	previous, err := j.identities(*s, parent)
	if err != nil {
		return err
	}
	_, applied, err := j.inspect(*s)
	if err != nil {
		return err
	}
	if !applied {
		if err = j.point("before-swap", i); err != nil {
			return err
		}
		if err = j.swap(*s, parent, previous); err != nil {
			return err
		}
		if err = j.point("after-swap", i); err != nil {
			return err
		}
	}
	if s.change.Before.OID != "" {
		if err = j.syncOriginal(s.stage.Payload); err != nil {
			return err
		}
	}
	if err = unix.Fsync(parent); err != nil {
		return err
	}
	if err = unix.Fsync(j.fd); err != nil {
		return err
	}
	if err = j.point("after-sync", i); err != nil {
		return err
	}
	got, moved, err := j.inspect(*s)
	if err != nil {
		return err
	}
	if !moved {
		return errors.New("restore write could not be verified")
	}
	if err = j.save(record(i, "after"), got); err != nil {
		return err
	}
	s.expected = &got
	return j.point("after-record", i)
}

func (j *journal) describe(s step, err error) error {
	return fmt.Errorf("restore %q requires inspection (private side %q): %w", s.change.Path, filepath.Join(j.private.Root, s.stage.Payload), err)
}

func (j *journal) marker(name string, m manifest, create bool) (bool, error) {
	var previous manifest
	found, err := j.load(name, &previous)
	if err != nil {
		return false, err
	}
	if found && previous != m {
		return false, fmt.Errorf("mismatched restore record %s", name)
	}
	if !found && create {
		err = j.save(name, m)
	} else if found && create {
		// The previous process might have exited just before syncing
		// the directory containing this already visible marker.
		err = unix.Fsync(j.fd)
	}
	return found, err
}

// Apply installs only approved, ordinary files. Retry with the exact same
// operation and change set to resume a crash. No file is inferred from an
// untracked directory or copied from a later checkout.
func Apply(r *gitstore.Repo, operation string, changes []Change) error {
	return apply(r, operation, changes, nil)
}

func apply(r *gitstore.Repo, op string, changes []Change, hook func(string, int) error) error {
	j, err := openJournal(r, op, true)
	if err != nil {
		return err
	}
	defer j.close()
	j.fault = hook
	changes = slices.Clone(changes)
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	if err = validate(r, changes); err != nil {
		return err
	}
	m, err := plan(r, op, changes)
	if err != nil {
		return err
	}
	if _, err = j.marker("plan.json", m, true); err != nil {
		return err
	}
	started, err := j.marker("pending.json", m, false)
	if err != nil {
		return err
	}
	completed, err := j.marker("applied.json", m, false)
	if err != nil {
		return err
	}
	finished, err := j.marker("finished.json", m, false)
	if err != nil {
		return err
	}
	if finished && !completed || completed && !started {
		return errors.New("incomplete restore journal")
	}
	steps, err := j.steps(changes, started, completed)
	if err != nil {
		return err
	}
	if completed {
		return unix.Fsync(j.fd)
	}
	if _, err = j.marker("pending.json", m, true); err != nil {
		return err
	}
	for i := range steps {
		if err = j.install(i, &steps[i]); err != nil {
			return j.describe(steps[i], err)
		}
	}
	for _, s := range steps {
		if _, _, e := j.inspect(s); e != nil {
			return j.describe(s, e)
		}
	}
	_, err = j.marker("applied.json", m, true)
	return err
}

func (j *journal) steps(changes []Change, started, completed bool) ([]step, error) {
	steps := make([]step, len(changes))
	previousComplete := true
	for i, c := range changes {
		s, err := j.prepare(i, c, started)
		if err != nil {
			return nil, err
		}
		if s.active != nil && !previousComplete || completed && s.expected == nil {
			return nil, errors.New("inconsistent restore journal order")
		}
		previousComplete = s.expected != nil
		steps[i] = s
	}
	for _, s := range steps {
		if _, _, err := j.inspect(s); err != nil {
			return nil, j.describe(s, err)
		}
	}
	return steps, nil
}

// Inspect checks a pending group without staging or moving anything.
// Report completion only when both sides of every exchange still match
// the recorded identities and contents and the applied marker exists.
func Inspect(r *gitstore.Repo, operation string, changes []Change) (bool, error) {
	inspection, err := InspectForCommit(r, operation, changes)
	if inspection != nil {
		inspection.Close()
	}
	return inspection != nil, err
}

// Inspection keeps the journal locked between a complete content check
// and the coordinator's metadata transaction. Call Close after the
// transaction and before Finish.
type Inspection struct {
	j     *journal
	steps []step
}

func (i *Inspection) Close() {
	if i != nil && i.j != nil {
		i.j.close()
		i.j = nil
	}
}

// Recheck is metadata-only. Cover absent paths and the parent directory
// too, so a deletion cannot be confirmed in a replacement directory.
func (i *Inspection) Recheck() error {
	if i == nil || i.j == nil {
		return errors.New("restore inspection is not active")
	}
	j := i.j
	if err := j.checkDir(); err != nil {
		return err
	}
	for _, s := range i.steps {
		expected := s.expected
		fd, pos, err := j.walk(s.change.Path, &expected.Parent, false)
		if fd >= 0 {
			unix.Close(fd)
		}
		if err != nil {
			return j.describe(s, err)
		}
		if fd < 0 || pos != expected.Parent {
			return j.describe(s, errors.New("restore parent directory changed"))
		}
		if err = j.repo.CheckFileVersion(s.change.Path, expected.Live.Identity); err != nil {
			return j.describe(s, err)
		}
		if err = j.private.CheckFileVersion(s.stage.Payload, expected.Private.Identity); err != nil {
			return j.describe(s, err)
		}
	}
	return nil
}

// InspectForCommit returns a locked inspection only for a completed,
// verified restore. A nil result without an error means it can resume.
func InspectForCommit(r *gitstore.Repo, operation string, changes []Change) (*Inspection, error) {
	j, err := openJournal(r, operation, false)
	if err != nil {
		return nil, err
	}
	steps, err := j.inspectedSteps(r, operation, changes)
	if err != nil || steps == nil {
		j.close()
		return nil, err
	}
	return &Inspection{j: j, steps: steps}, nil
}

func (j *journal) inspectedSteps(r *gitstore.Repo, operation string, changes []Change) ([]step, error) {
	changes = slices.Clone(changes)
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	if err := validate(r, changes); err != nil {
		return nil, err
	}
	m, err := plan(r, operation, changes)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"plan.json", "pending.json"} {
		found, e := j.marker(name, m, false)
		if e != nil {
			return nil, e
		}
		if !found {
			return nil, fmt.Errorf("missing restore record %s", name)
		}
	}
	complete, err := j.marker("applied.json", m, false)
	if err != nil {
		return nil, err
	}
	// started=true forces a read-only inspection of every step.
	steps, err := j.steps(changes, true, complete)
	if err != nil || !complete {
		return nil, err
	}
	return steps, nil
}

// Pending reports whether a live operation may have begun. A nonnil error
// means state is unknown and the caller must preserve the operation intent.
func Pending(r *gitstore.Repo, operation string) (bool, error) {
	return pending(r, operation, false)
}

// Uncommitted reports whether writes may have begun for a pending SQLite
// intent. A finished marker contradicts that intent, even if the other
// journal records are intact.
func Uncommitted(r *gitstore.Repo, operation string) (bool, error) {
	return pending(r, operation, true)
}

func pending(r *gitstore.Repo, operation string, uncommitted bool) (bool, error) {
	j, err := openJournal(r, operation, false)
	if errors.Is(err, errNoJournal) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer j.close()
	var m manifest
	found, err := j.load("pending.json", &m)
	if err != nil {
		return false, err
	}
	if !found {
		// Any live file operation implies the first active record exists.
		// A missing pending marker then indicates a damaged journal.
		for _, name := range []string{record(0, "active"), record(0, "after"), "applied.json", "finished.json"} {
			var st unix.Stat_t
			if e := unix.Fstatat(j.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(e, unix.ENOENT) {
				return false, errors.New("missing restore pending marker")
			}
		}
		return false, nil
	}
	if m.Checkout != r.Identity || m.Operation != operation || m.Version != 1 || m.Count < 1 {
		return false, errors.New("wrong restore identity")
	}
	if ok, err := j.marker("plan.json", m, false); err != nil || !ok {
		return false, errors.New("missing or mismatched restore plan")
	}
	finished, err := j.marker("finished.json", m, false)
	if finished && err == nil {
		if ok, err := j.marker("applied.json", m, false); err != nil || !ok {
			return false, errors.New("missing or mismatched restore application record")
		}
		if uncommitted {
			return false, errors.New("restore journal marked finished before the generation commit")
		}
	}
	return !finished, err
}

// Finish acknowledges a committed SQLite intent. It is idempotent and never
// touches the live checkout, including any subsequent edits at restored paths.
func Finish(r *gitstore.Repo, operation string) error {
	j, err := openJournal(r, operation, false)
	if err != nil {
		return err
	}
	defer j.close()
	var m manifest
	ok, err := j.load("applied.json", &m)
	if err != nil {
		return err
	}
	if !ok || m.Checkout != r.Identity || m.Operation != operation || m.Version != 1 || m.Count < 1 {
		return errors.New("no completed restore for this checkout")
	}
	for _, name := range []string{"plan.json", "pending.json"} {
		if ok, err := j.marker(name, m, false); err != nil || !ok {
			return fmt.Errorf("missing or mismatched restore record %s", name)
		}
	}
	_, err = j.marker("finished.json", m, true)
	return err
}
