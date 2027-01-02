package atc

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/runner"
	"golang.org/x/sys/unix"
)

const resourcePrefix = "//resource/"

// Review is mandatory for anyone other than the releasing session and
// whenever the draft has changed since release. Views and admission must
// agree, without turning one reader's decision into persisted state.
func (d *Draft) needsReview(se *Session, current gitstore.Entry) bool {
	// Sessions and claims draw from the same serial. A client can switch
	// away and back with the same ID, but its new binding postdates any
	// claim it released during the previous assignment.
	return d.Review || d.Observed != current || se == nil ||
		d.Session != se.ID || d.Worker != se.Worker || d.Task != se.Task || d.Generation < se.Generation
}

// A pointer and its expanded payload project to the same Git entry. A
// worker reviewing one has not necessarily seen the other.
func (d *Draft) needsLiveReview(se *Session, f gitstore.Captured) bool {
	return d.needsReview(se, f.Entry) || d.ObservedLFS != lfsRepresentation(f)
}

func lfsRepresentation(f gitstore.Captured) string {
	switch {
	case f.Pointer:
		return "pointer"
	case f.LFS != nil:
		return "expanded"
	default:
		return ""
	}
}

func resource(path string) bool { return strings.HasPrefix(path, resourcePrefix) }

// The internal resource key belongs in structured state. Show the CLI
// spelling in instructions so it cannot be mistaken for an absolute path.
func claimLabel(path string) string {
	if name, ok := strings.CutPrefix(path, resourcePrefix); ok {
		return "--resource " + name
	}
	return strconv.Quote(path)
}

func (a *App) paths(names, resources []string) ([]string, error) {
	return a.resolvePaths(names, resources, a.repo.Path)
}
func (a *App) resolvePaths(names, resources []string, resolve func(string, string) (string, error)) ([]string, error) {
	out := make([]string, 0, len(names)+len(resources))
	for _, name := range names {
		p, e := resolve(a.cwd, name)
		if e != nil {
			if r, ok := strings.CutPrefix(name, resourcePrefix); ok && safeLabel(r) {
				return nil, bad("%q is a resource identifier. Use --resource %s with claim, renew or release. Omit resources from checkpoint file lists", name, r)
			}
			return nil, bad("%v", e)
		}
		out = append(out, p)
	}
	for _, r := range resources {
		if !safeLabel(r) {
			return nil, bad("invalid resource name. Use a single label without spaces, such as --resource build")
		}
		out = append(out, resourcePrefix+r)
	}
	slices.Sort(out)
	for i := 1; i < len(out); i++ {
		if out[i] == out[i-1] {
			return nil, bad("duplicate selection %s. List each path or resource only once", claimLabel(out[i]))
		}
	}
	return out, nil
}
func expectedGen(o options) (int64, error) {
	if !o.has("generation") {
		return 0, nil
	}
	n, e := strconv.ParseInt(o.get("generation"), 10, 64)
	if e != nil || n < 1 {
		return 0, bad("invalid claim generation")
	}
	return n, nil
}
func (a *App) editCommand(o options) (M, error) {
	// Diagnose argument mistakes before inspecting files or expiring
	// leases. A repeated read argument is still a multi-file read.
	resolve := a.repo.Path
	switch o.cmd {
	case "read":
		if err := o.count(1, 1); err != nil {
			return nil, err
		}
	case "quick":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
	case "claim":
		if len(o.pos) == 0 && !o.has("resource") {
			return nil, bad("claim at least one file or named resource. Use atc --as %s claim FILE... or atc --as %s claim --resource NAME", a.worker, a.worker)
		}
		resolve = func(cwd, name string) (string, error) {
			p, err := a.repo.Path(cwd, name)
			if err != nil {
				return "", fmt.Errorf("%w. Claim individual files, including new paths, before editing. Directory scopes belong on task add --path", err)
			}
			return p, nil
		}
	}
	gen, err := expectedGen(o)
	if err != nil {
		return nil, err
	}
	paths, err := a.resolvePaths(o.pos, o.flags["resource"], resolve)
	if err != nil {
		return nil, err
	}
	if err := a.expire(); err != nil {
		return nil, err
	}
	// A long-running live tool can outlast a lease, even if the process
	// is suspended. Its open descriptor protects the named resource until
	// the command has actually stopped.
	var guards []*os.File
	for _, p := range paths {
		if !resource(p) {
			continue
		}
		l, e := a.resourceLock(p)
		if e != nil {
			if exit(e) == coordination && (o.cmd == "claim" || o.cmd == "quick") {
				return nil, a.waitForResource(p)
			}
			return nil, e
		}
		defer l.close()
		guards = append(guards, l.file)
	}
	switch o.cmd {
	case "read":
		return a.readFile(paths[0], true)
	case "release":
		return a.release(paths, gen, false)
	case "renew":
		return a.renew(paths, gen)
	case "claim":
		return a.claim(paths, o.has("review"), gen, "", "")
	case "quick":
		return a.quick(paths, guards)
	}
	return nil, bad("unknown edit command")
}
func (a *App) resourceLock(path string) (*lock, error) {
	l, e := acquire(filepath.Join(a.dir, "resource-"+digest(path)+".lock"), false)
	if errors.Is(e, unix.EWOULDBLOCK) {
		return nil, conflict("resource %s is in use", strings.TrimPrefix(path, resourcePrefix))
	}
	return l, e
}

// A quick command also holds a process lock. Subscribe to the worker's
// release even when that lock stops us before grouped claim admission.
func (a *App) waitForResource(path string) error {
	var holder *Claim
	err := a.tx(func(tx *sql.Tx) error {
		s, err := a.read(tx)
		if err != nil {
			return err
		}
		se, err := a.sessionFor(s)
		if err != nil {
			return err
		}
		holder = s.Claims[path]
		if holder == nil || holder.Session == se.ID {
			return nil
		}
		return a.subscribe(tx, se, holder)
	})
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(path, resourcePrefix)
	if holder == nil {
		return conflict("resource %q is changing hands. Retry the complete group", name)
	}
	if holder.Worker == a.worker {
		return conflict("your quick command still holds resource %q. Wait for it to finish", name)
	}
	return a.heldError(holder)
}

func (a *App) subscribe(tx *sql.Tx, se *Session, holder *Claim) error {
	result, err := tx.Exec("INSERT OR IGNORE INTO waiting VALUES(?,?)", holder.Path, se.Worker)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	return a.record(tx, "waiting", se.Task, holder.Path)
}

func (a *App) heldError(holder *Claim) error {
	return conflict("%s held by %s on task %d. Release notice subscribed in atc --as %s inbox", claimLabel(holder.Path), holder.Worker, holder.Task, a.worker)
}

func (a *App) otherTaskDraft(d *Draft) error {
	if d.Worker == a.worker {
		return conflict("%q is your draft on task %d. To resume it, finish or release your active claims, then run atc --as %s start %d and review the draft before reclaiming it", d.Path, d.Task, a.worker, d.Task)
	}
	return conflict("%q is a draft of task %d. Arrange a handoff or wait for a checkpoint. Coordinate with atc --as %s task note %d TEXT --to %s", d.Path, d.Task, a.worker, d.Task, d.Worker)
}

func (s *State) reviewBinding(se *Session, path string) string {
	d := s.Drafts[path]
	if d == nil || d.Task != se.Task {
		return ""
	}
	// Path and session ID are already in the observation's primary key.
	// Reassigning the same task, switching away and back, or releasing
	// byte-identical content again must invalidate a previous review.
	return fmt.Sprintf("%d/%d", se.Generation, d.Generation)
}

// Keep the version actually read separate from the most recent change
// notification. Older observations are just the embedded entry. A fresh
// read replaces the stamp and clears the notification history.
type readVersion struct {
	gitstore.Entry
	LFS string `json:"lfs,omitempty"`
}

func versionOf(f gitstore.Captured) readVersion {
	return readVersion{f.Entry, lfsRepresentation(f)}
}

type readerStamp struct {
	readVersion
	Notified *readVersion `json:"notified,omitempty"`
}

func observeVersion(tx *sql.Tx, se *Session, path string, entry readVersion, binding string) error {
	_, err := tx.Exec(`INSERT INTO observations(session,path,stamp,review) VALUES(?,?,?,?)
		ON CONFLICT(session,path) DO UPDATE SET stamp=excluded.stamp, review=excluded.review
		WHERE stamp<>excluded.stamp OR (excluded.review<>'' AND review<>excluded.review)`,
		se.ID, path, encode(entry), binding)
	return err
}

// A root-relative draft name repeated inside a subdirectory can name a
// different, absent file. Never redirect the read or credit the other path.
func (a *App) absentDraftHint(s *State, se *Session, path string) string {
	if a.cwd == a.repo.Root || len(s.Drafts) == 0 || s.Drafts[path] != nil {
		return ""
	}
	subdir, err := filepath.Rel(a.repo.Root, a.cwd)
	if err != nil {
		return ""
	}
	name, ok := strings.CutPrefix(path, subdir+"/")
	if !ok {
		return ""
	}
	if d := s.Drafts[name]; d == nil || d.Task != se.Task {
		return ""
	}
	local, err := filepath.Rel(subdir, name)
	if err != nil || local == "." {
		return ""
	}
	return fmt.Sprintf("Task %d has a separate draft %q. From %q, use %q as FILE in atc --as %s read -- FILE.", se.Task, name, subdir, local, se.Worker)
}

func (a *App) readFile(path string, include bool) (M, error) {
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	se, err := a.sessionFor(s)
	if err != nil {
		return nil, err
	}
	entries, err := a.repo.Entries(s.Integration, []string{path})
	if err != nil {
		return nil, err
	}
	view, err := a.repo.ComparisonView(s.Integration, []string{path}, entries)
	if err != nil {
		return nil, err
	}
	var f gitstore.Captured
	if include {
		f, err = view.ReadCapture(path)
	} else {
		f, err = view.Capture(path, false)
	}
	if err != nil {
		return nil, err
	}
	binding := ""
	if include {
		binding = s.reviewBinding(se, path)
	}
	heldBefore := s.Claims[path]
	err = a.tx(func(tx *sql.Tx) error {
		s, e := a.read(tx)
		if e != nil {
			return e
		}
		actual, e := a.sessionFor(s)
		if e != nil {
			return e
		}
		if actual.ID != se.ID || actual.Generation != se.Generation || actual.Task != se.Task {
			return conflict("session changed during read")
		}
		if include && binding != s.reviewBinding(actual, path) {
			return conflict("draft changed during read of %q. Read the current draft again", path)
		}
		if heldBefore != nil && heldBefore.Session == se.ID {
			c := s.Claims[path]
			if c == nil || c.Session != se.ID || c.Generation != heldBefore.Generation {
				return conflict("claim changed during read of %q. Read the current file again", path)
			}
			if s.rememberDraft(c, f.Entry, false) {
				if _, e := tx.Exec("UPDATE workspace SET state=? WHERE id=1", encode(s)); e != nil {
					return e
				}
			}
		}
		return observeVersion(tx, se, path, versionOf(f), binding)
	})
	if err != nil {
		return nil, err
	}
	m := M{"entry": f.Entry, "path": path, "absent": f.OID == ""}
	if include {
		if f.LFS != nil {
			m["lfs"] = f.LFS
			m["pointer"] = f.Pointer
			if f.Pointer {
				m["_notice"] = "ATC read a Git LFS pointer. Check with the lead before replacing it. Edit the expanded asset.\n"
			}
			if f.Content == nil {
				m["content_omitted"] = true
				m["_text"] = string(f.Data)
				m["_notice"] = "Git LFS file exceeds the read limit. Showing the verified pointer.\n"
				return m, nil
			}
		}
		if a.json && !utf8.Valid(f.Content) {
			m["content_base64"] = f.Content
		} else {
			m["content"] = string(f.Content)
			m["_text"] = m["content"]
		}
		if f.OID == "" {
			notice := fmt.Sprintf("ATC recorded %q as absent.\n", path)
			if hint := a.absentDraftHint(s, se, path); hint != "" {
				m["guidance"] = hint
				notice += hint + "\n"
			}
			m["_notice"] = notice
		}
	}
	return m, nil
}
func collides(p, q string) bool {
	if resource(p) || resource(q) {
		return p == q
	}
	return p == q || strings.HasPrefix(p, q+"/") || strings.HasPrefix(q, p+"/")
}
func held(s *State, path string) *Claim {
	if c := s.Claims[path]; c != nil {
		return c
	}
	for q, c := range s.Claims {
		if collides(path, q) {
			return c
		}
	}
	return nil
}

// Tracking rules can change how a file is interpreted without changing
// its inode or Git blob. Expiry may only need a subset of the observations
// when the other files inspected for a move are still being edited.
func (a *App) checkClaimAttributes(files []string, before map[string]string) error {
	if len(files) == 0 {
		return nil
	}
	current, err := a.repo.AttributeVersions(files)
	if err != nil {
		return conflict("cannot recheck Git attributes. Inspect the current rules before retrying. %v", err)
	}
	for path, stamp := range current {
		if prev, ok := before[path]; !ok || prev != stamp {
			return conflict("Git attributes changed at %q. Inspect the rules and affected files before retrying the complete group", path)
		}
	}
	return nil
}

// Collect all outstanding reads for a group. A structural blocker (such
// as another task's draft) takes precedence over a request to read again.
type claimReview struct {
	stale, unread, ready []string
	draft, absent, lfs   bool
}

func (r *claimReview) guidance(worker string, paths []string) error {
	if len(r.stale)+len(r.unread)+len(r.ready) == 0 {
		return nil
	}
	var msg strings.Builder
	if len(r.stale) > 0 {
		fmt.Fprintf(&msg, "stale read of %s. ", strings.Join(r.stale, ", "))
		if r.lfs {
			msg.WriteString("Git LFS tracking changed or the file switched between a pointer and expanded content. ")
		}
	}
	if len(r.unread) > 0 {
		fmt.Fprintf(&msg, "Draft needs review at %s. ", strings.Join(r.unread, ", "))
	}
	if len(r.stale)+len(r.unread) > 0 {
		fmt.Fprintf(&msg, "Run atc --as %s read -- FILE once per listed path", worker)
		if r.absent {
			msg.WriteString(", including absent files")
		}
		msg.WriteString(". Inspect the current contents. ")
	} else {
		fmt.Fprintf(&msg, "Draft needs review at %s. Current reads recorded. ", strings.Join(r.ready, ", "))
	}
	fmt.Fprintf(&msg, "Retry the entire group with atc --as %s claim", worker)
	if r.draft {
		msg.WriteString(" --review")
	}
	for _, path := range paths {
		if name, ok := strings.CutPrefix(path, resourcePrefix); ok {
			fmt.Fprintf(&msg, " --resource %s", name)
		}
	}
	return conflict("%s -- FILE... before editing", msg.String())
}

func (a *App) claim(paths []string, review bool, gen int64, token, call string) (M, error) {
	if len(paths) == 0 {
		return nil, bad("claim at least one file or named resource")
	}
	if err := a.expire(); err != nil {
		return nil, err
	}
	before, err := a.load()
	if err != nil {
		return nil, err
	}
	se, err := a.sessionFor(before)
	if err != nil {
		return nil, err
	}
	var files []string
	for i, p := range paths {
		for _, q := range paths[:i] {
			if collides(p, q) {
				return nil, bad("overlapping path group %q and %q", p, q)
			}
		}
		if !resource(p) {
			files = append(files, p)
		}
	}
	var entries map[string]gitstore.Entry
	var attributes map[string]string
	var pointers []string
	captured := map[string]gitstore.Captured{}
	if len(files) > 0 {
		if err = a.checkBase(before); err != nil {
			return nil, err
		}
		attributes, err = a.repo.AttributeVersions(files)
		if err != nil {
			return nil, conflict("cannot inspect Git attributes. %v", err)
		}
		if err = a.repo.CheckPaths(files); err != nil {
			return nil, conflict("%v", err)
		}
		if err = a.repo.CheckIndex(before.Project.Base, files); err != nil {
			return nil, conflict("%v", err)
		}
		entries, err = a.repo.Entries(before.Integration, files)
		if err != nil {
			return nil, err
		}
		view, err := a.repo.ComparisonView(before.Integration, files, entries)
		if err != nil {
			return nil, err
		}
		for _, p := range files {
			f, e := view.MoveCapture(p, false)
			if e != nil {
				return nil, e
			}
			f.Data, f.Content = nil, nil
			captured[p] = f
			if f.Pointer {
				pointers = append(pointers, strconv.Quote(p))
			}
		}
		fault("claim-before-transaction")
	}
	var busy error
	var lease int
	var acquired []*Claim
	var deadline leaseDeadline
	err = a.changeChecked(func(tx *sql.Tx, s *State) error {
		actual, err := a.sessionFor(s)
		if err != nil {
			return err
		}
		if actual.ID != se.ID || actual.Generation != se.Generation || actual.Task != se.Task || s.Generation != before.Generation || s.Project.Index != before.Project.Index {
			return conflict("session or integration changed; retry the complete group")
		}
		if b := s.blocker(s.Tasks[se.Task]); b != "" {
			return conflict("%s", b)
		}
		for _, p := range paths {
			for _, r := range s.Reserved {
				if collides(p, r) {
					return conflict("%q is reserved for operation %s", p, s.Pending)
				}
			}
		}
		lease = s.Project.Lease
		if token != "" {
			if call == "" {
				// Without a correlation ID an event cannot be distinguished
				// from an old callback. Require explicit prior shell claims.
				if acquired, err = a.owned(s, paths, 0); err != nil {
					return conflict("claim paths explicitly before using an uncorrelated tool")
				}
				return nil
			}
			var seen int
			if err = tx.QueryRow("SELECT count(*) FROM hooks WHERE token=? AND call_id=?", token, call).Scan(&seen); err != nil {
				return err
			}
			if seen != 0 {
				return conflict("replayed tool call; start a fresh edit")
			}
		}
		var pending claimReview
		for _, p := range paths {
			c := held(s, p)
			if c != nil && (c.Session != se.ID || c.Path != p) {
				if c.Session == se.ID {
					return conflict("%q overlaps your existing file claim %q. Resolve and release that claim before switching paths", p, c.Path)
				}
				busy = a.heldError(c)
				return a.subscribe(tx, se, c)
			}
			if gen != 0 && (c == nil || c.Generation != gen) {
				return conflict("stale claim generation for %s. Inspect atc --as %s status --mine", claimLabel(p), a.worker)
			}
			// A stale preflight must not pick up the next lease for a path.
			old := before.Claims[p]
			if (old == nil) != (c == nil) || c != nil && (old.Generation != c.Generation || c.Expires <= now()) {
				return conflict("claim changed during acquisition of %q", p)
			}
			if c != nil {
				deadline.beforeExtension(s, c)
				continue
			}
			if resource(p) {
				continue
			}
			for q := range s.Project.Preexisting {
				if collides(p, q) {
					return conflict("protected pre-existing change at %q. Preserve it and tell the lead. Choose a disjoint file until the change is resolved and the lead reviews reconciliation", q)
				}
			}
			for q := range s.Drafts {
				if p != q && collides(p, q) {
					return conflict("%q overlaps draft %q", p, q)
				}
			}
			d := s.Drafts[p]
			if d != nil {
				if d.Task != se.Task {
					return a.otherTaskDraft(d)
				}
				if d.Baseline != entries[p] {
					return conflict("draft baseline for %q changed; review task history", p)
				}
				if e := s.checkMoveClaim(d, captured, a.worker); e != nil {
					return e
				}
			} else if entries[p] != captured[p].Entry {
				return conflict("unclaimed change at %q. Preserve the external edit and tell the lead. Claim a disjoint file before editing", p)
			}
			var stamp, binding string
			err = tx.QueryRow("SELECT stamp, review FROM observations WHERE session=? AND path=?", se.ID, p).Scan(&stamp, &binding)
			if err != nil && err != sql.ErrNoRows {
				return err
			}
			var changed bool
			if stamp != "" {
				var read readerStamp
				if err = json.Unmarshal([]byte(stamp), &read); err != nil {
					return err
				}
				// Older observations carry only a Git entry. Draft approval
				// always requires a read of the current representation.
				lfsChanged := (read.LFS != "" || binding != "") && read.LFS != lfsRepresentation(captured[p])
				changed = read.Entry != captured[p].Entry || lfsChanged
				pending.lfs = pending.lfs || lfsChanged
			}
			required := d != nil && d.needsLiveReview(actual, captured[p])
			pending.draft = pending.draft || required
			if changed || required && (binding == "" || binding != s.reviewBinding(actual, p)) {
				if changed {
					pending.stale = append(pending.stale, strconv.Quote(p))
				} else {
					pending.unread = append(pending.unread, strconv.Quote(p))
				}
				pending.absent = pending.absent || captured[p].OID == ""
			} else if required && !review {
				pending.ready = append(pending.ready, strconv.Quote(p))
			}
		}
		resume, err := s.reviewMoveGroups(captured, a.worker)
		if err != nil {
			return err
		}
		if err := pending.guidance(a.worker, paths); err != nil {
			return err
		}
		group := s.serial()
		at := now()
		until := at + int64(lease)*1000
		for _, p := range paths {
			c := s.Claims[p]
			if c == nil {
				c = &Claim{Path: p, Session: se.ID, Worker: a.worker, Task: se.Task, Generation: group, Baseline: entries[p], Resource: resource(p)}
				s.Claims[p] = c
				if draft := s.Drafts[p]; draft != nil {
					if proof := draft.Copy; proof != nil && (proof.OID == draft.Observed.OID || proof.OID == draft.ObservedAlternate) && (draft.Move != nil || captured[p].Entry == draft.Observed) {
						c.Copy = proof
					}
					if review && captured[p].Entry == draft.Observed && draft.Observed.OID != "" {
						entry := draft.Observed
						c.ReviewedDraft = &entry
						c.ReviewedAlternate = draft.ObservedAlternate
					}
					for _, origin := range resume[p] {
						s.transferOrigin(c, origin)
					}
					s.reclaimMove(c, draft, captured)
					previous := &Claim{Path: p, Task: draft.Task, Session: draft.Session, Generation: draft.Generation, Baseline: draft.Baseline}
					// When the explicitly reviewed destination changed, its
					// prior bytes already belong to this very source. Rebind
					// that exact observation with the pair and retire it on save.
					if m := c.Move; m != nil && m.To == p && (m.Origin.OID == draft.Observed.OID || m.Origin.OID == draft.ObservedAlternate) {
						s.rememberDraft(c, draft.Observed, true)
					} else {
						s.rememberDraft(previous, draft.Observed, false)
					}
					// Tracking may have changed since the prior holder
					// read the same bytes. Rebind only the two versions
					// witnessed at release under that exact lease.
					if draft.ObservedAlternate != "" {
						for _, oid := range moveOIDs(captured[p]) {
							if oid == draft.Observed.OID || oid == draft.ObservedAlternate {
								s.transferOrigin(c, draftOrigin{oid, draft.Task, draft.Session, draft.Generation})
							}
						}
					}
					// A changed draft already required a fresh read and
					// explicit review of this task's exact current bytes.
					// They can be an earlier version at the very same path.
					s.rememberDraft(c, captured[p].Entry, review || captured[p].Entry == draft.Observed)
				}
				delete(s.Drafts, p)
			} else {
				s.rememberDraft(c, captured[p].Entry, false)
			}
			s.extendClaim(c, at, until)
			acquired = append(acquired, c)
			if _, err = tx.Exec("DELETE FROM waiting WHERE worker=? AND path=?", a.worker, p); err != nil {
				return err
			}
			if token != "" && call != "" {
				if _, err = tx.Exec("INSERT INTO hooks VALUES(?,?,?,?)", token, call, p, c.Generation); err != nil {
					return err
				}
			}
		}
		actual.Heartbeat = now()
		s.Tasks[se.Task].Done = false
		s.Epoch++
		return a.record(tx, "claim", se.Task, strings.Join(paths, ", "))
	}, func() error {
		if busy != nil {
			return nil
		}
		fault("claim-in-transaction")
		if err := a.checkClaimAttributes(files, attributes); err != nil {
			return err
		}
		for _, path := range files {
			if e := a.repo.CheckFileVersion(path, captured[path].Identity); e != nil {
				return conflict("claim refused. %v. Read the files again and retry the complete group", e)
			}
		}
		return deadline.check(acquired)
	})
	if err != nil {
		return nil, err
	}
	if busy != nil {
		return nil, busy
	}
	hint := fmt.Sprintf("Lease %ds. For long edits run atc --as %s renew before expiry.", lease, a.worker)
	if len(pointers) > 0 {
		hint += "\nGit LFS pointer detected at " + strings.Join(pointers, ", ") + ". Check with the lead before replacing it. Edit the expanded asset."
	}
	labels := make([]string, len(paths))
	for i, path := range paths {
		labels[i] = claimLabel(path)
	}
	m := M{"claims": acquired, "generation": acquired[0].Generation, "session": se.ID,
		"lease_seconds": lease, "guidance": hint,
		"_text": fmt.Sprintf("Claimed %s for task %d\n%s\n", strings.Join(labels, ", "), se.Task, hint)}
	for _, c := range acquired {
		if c.Generation != acquired[0].Generation {
			delete(m, "generation")
			break
		}
	}
	return m, nil
}

// Keep the earliest original deadline before extending a group, including
// any linked move peer. An interrupted transaction cannot extend a lease
// that expired while the new deadlines were being recorded.
type leaseDeadline struct {
	path    string
	expires int64
}

func (d *leaseDeadline) include(c *Claim) {
	if d.path == "" || c.Expires < d.expires {
		d.path, d.expires = c.Path, c.Expires
	}
}

func (d *leaseDeadline) beforeExtension(s *State, c *Claim) {
	d.include(c)
	if m := s.activeMove(c); m != nil {
		d.include(s.Claims[m.From])
		d.include(s.Claims[m.To])
	}
}

func (d leaseDeadline) check(claims []*Claim) error {
	for _, c := range claims {
		d.include(c)
	}
	if d.path != "" && d.expires <= now() {
		return conflict("claim expired on %q. Inspect status and review the draft before retrying", d.path)
	}
	return nil
}

func checkLeases(claims []*Claim) error {
	return leaseDeadline{}.check(claims)
}

func (a *App) owned(s *State, paths []string, gen int64) ([]*Claim, error) {
	se, err := a.sessionFor(s)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		for p, c := range s.Claims {
			if c.Session == se.ID && (gen == 0 || gen == c.Generation) {
				paths = append(paths, p)
			}
		}
		slices.Sort(paths)
	}
	var selected []*Claim
	for _, p := range paths {
		c := s.Claims[p]
		if c == nil && gen == 0 && !resource(p) {
			if d := s.Drafts[p]; d != nil {
				if d.Task != se.Task {
					return nil, a.otherTaskDraft(d)
				}
				if d.Worker != a.worker {
					return nil, conflict("%q is a draft of task %d assigned to %s. Coordinate with atc --as %s task note %d TEXT --to %s before changing it", p, d.Task, d.Worker, a.worker, d.Task, d.Worker)
				}
				return nil, conflict("no matching active claim for %q. This is a draft of task %d. Inspect it with atc --as %s read FILE and reclaim with atc --as %s claim --review FILE... before editing or checkpointing", p, d.Task, a.worker, a.worker)
			}
			return nil, conflict("no matching active claim for %q. Checkpoint releases included files automatically. Use atc --as %s status --mine to see remaining claims", p, a.worker)
		}
		if c != nil && gen == 0 && c.Session != se.ID && c.Expires > now() {
			return nil, conflict("%s held by %s on task %d. Coordinate with atc --as %s task note %d TEXT --to %s", claimLabel(p), c.Worker, c.Task, a.worker, c.Task, c.Worker)
		}
		if c == nil || c.Session != se.ID || c.Task != se.Task || gen != 0 && gen != c.Generation || c.Expires <= now() {
			return nil, conflict("no matching active claim for %s. Inspect atc --as %s status --mine", claimLabel(p), a.worker)
		}
		selected = append(selected, c)
	}
	if gen != 0 && len(selected) == 0 {
		return nil, conflict("no active claims in generation %d", gen)
	}
	return selected, nil
}
func (a *App) renew(paths []string, gen int64) (M, error) {
	var updated []*Claim
	var lease int
	var deadline leaseDeadline
	err := a.changeChecked(func(tx *sql.Tx, s *State) error {
		cs, err := a.owned(s, paths, gen)
		if err != nil {
			return err
		}
		if len(cs) == 0 {
			return conflict("no claims to renew. Check atc --as %s status --mine for drafts or files released by a checkpoint", a.worker)
		}
		se := s.Sessions[a.worker]
		se.Heartbeat = now()
		lease = s.Project.Lease
		until := se.Heartbeat + int64(lease)*1000
		updated = cs
		for _, c := range cs {
			deadline.beforeExtension(s, c)
			if peer := s.extendClaim(c, se.Heartbeat, until); peer != nil && !slices.Contains(cs, peer) {
				updated = append(updated, peer)
			}
		}
		return a.record(tx, "renew", se.Task, "lease renewed")
	}, func() error {
		fault("renew-in-transaction")
		return deadline.check(updated)
	})
	if err != nil {
		return nil, err
	}
	message := fmt.Sprintf("Renewed %d claims for %ds.\n", len(updated), lease)
	if len(updated) == 1 {
		message = fmt.Sprintf("Renewed 1 claim for %ds.\n", lease)
	}
	return M{"claims": updated, "lease_seconds": lease, "_text": message}, nil
}

func (a *App) expire() error {
	s, err := a.load()
	if err != nil {
		return err
	}
	var expired []*Claim
	at := now()
	for _, c := range s.Claims {
		if c.Expires <= at {
			if c.Resource {
				l, e := a.resourceLock(c.Path)
				if exit(e) == coordination {
					continue
				}
				if e != nil {
					return e
				}
				defer l.close()
			}
			expired = append(expired, c)
		}
	}
	if len(expired) == 0 {
		return nil
	}
	_, err = a.finish(s, expired, "expired", nil)
	return err
}
func (a *App) release(paths []string, gen int64, stop bool) (M, error) {
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	if stop {
		se, e := a.sessionFor(s)
		if e != nil {
			return nil, e
		}
		var all []*Claim
		for _, c := range s.Claims {
			if c.Session == se.ID {
				// Keep a running quick command visible to final verification.
				// Stop bypasses editCommand's explicit resource locks.
				if c.Resource {
					l, e := a.resourceLock(c.Path)
					if exit(e) == coordination {
						return nil, conflict("resource %q is busy. Let quick finish before stopping this session", strings.TrimPrefix(c.Path, resourcePrefix))
					}
					if e != nil {
						return nil, e
					}
					defer l.close()
				}
				all = append(all, c)
			}
		}
		return a.finish(s, all, "stopped", se)
	}
	cs, err := a.owned(s, paths, gen)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		// A concurrent quick invocation owns its auto-acquired resource
		// until its child exits. Release only ordinary manual reservations.
		selected := cs[:0]
		for _, c := range cs {
			if c.Resource {
				l, e := a.resourceLock(c.Path)
				if exit(e) == coordination {
					if gen != 0 {
						return nil, e
					}
					continue
				}
				if e != nil {
					return nil, e
				}
				defer l.close()
			}
			selected = append(selected, c)
		}
		cs = selected
	}
	return a.finish(s, cs, "released", s.Sessions[a.worker])
}
func (a *App) finish(before *State, cs []*Claim, reason string, session *Session) (M, error) {
	observed := map[string]gitstore.Captured{}
	versions := map[string]string{}
	unclear := map[string]bool{}
	scope := cs
	if reason == "released" {
		scope = before.releaseScope(cs)
	} else if reason == "expired" {
		scope = before.expiryScope(cs)
	}
	var files []string
	baselines := map[string]gitstore.Entry{}
	for _, c := range scope {
		if !c.Resource {
			files = append(files, c.Path)
			baselines[c.Path] = c.Baseline
		}
	}
	attributes, attrErr := a.repo.AttributeVersions(files)
	view, viewErr := a.repo.ComparisonView(before.Integration, files, baselines)
	for _, path := range files {
		// An interruption still needs an inspectable draft if today's
		// tracking rules or the file itself cannot be inspected.
		if viewErr != nil || attrErr != nil {
			unclear[path] = true
			continue
		}
		f, err := view.MoveCapture(path, false)
		if err != nil {
			unclear[path] = true
		} else {
			f.Data, f.Content = nil, nil
			observed[path] = f
			versions[path] = f.Identity
		}
	}
	a.resolveMovePointers(before, scope, observed)
	var drafts []*Draft
	released := []string{}
	var voluntary []*Claim
	fault("release-before-transaction")
	err := a.changeChecked(func(tx *sql.Tx, s *State) error {
		if session != nil {
			se, err := a.sessionFor(s)
			if err != nil || se.ID != session.ID || se.Generation != session.Generation || se.Task != session.Task {
				return conflict("stale worker session")
			}
		}
		moves, matchedSources := s.releasedMoves(scope, observed)
		at := now()
		if reason != "released" {
			ending := map[string]bool{}
			for _, prior := range cs {
				if c := s.Claims[prior.Path]; c != nil && c.Generation == prior.Generation && c.Session == prior.Session && (reason == "stopped" || c.Expires <= at) {
					ending[c.Path] = true
				}
			}
			s.groupInterruptedMoves(scope, observed, moves, matchedSources, ending)
			// A still-active file was inspected only for a possible move.
			// Include its version in the transaction only if it joined one.
			for path := range versions {
				c := s.Claims[path]
				if !ending[path] && (c == nil || c.MoveGroup == 0) {
					delete(versions, path)
				}
			}
		}
		if reason == "released" {
			if err := s.checkMoveRelease(cs, moves); err != nil {
				return err
			}
			// The wider scope detects an omitted half. Once that check
			// passes, an explicitly selected pair can distinguish its
			// destination from an identical edit the worker kept.
			if len(cs) < len(scope) {
				moves, _ = s.releasedMoves(cs, observed)
				s.observeReleasedCopies(cs, scope, observed, moves)
			}
			for _, c := range cs {
				if len(matchedSources[c.Path]) != 0 && moves[c.Path] == nil {
					return conflict("ambiguous draft move from %q. Claims retained. Review the matching edits and release one pair with atc --as %s release -- SOURCE DESTINATION", c.Path, a.worker)
				}
			}
		}
		for _, prior := range cs {
			p := prior.Path
			c := s.Claims[p]
			if c == nil || c.Generation != prior.Generation || c.Session != prior.Session {
				if reason == "expired" {
					delete(versions, p)
					continue
				}
				return conflict("claim changed on %q", p)
			}
			if reason == "expired" && c.Expires > at {
				delete(versions, p)
				continue
			}
			if reason == "released" {
				voluntary = append(voluntary, c)
			}
			if !c.Resource && (unclear[p] || c.Baseline != observed[p].Entry || moves[p] != nil || c.MoveGroup != 0) {
				d := &Draft{Path: p, Session: c.Session, Task: c.Task, Worker: c.Worker, Generation: c.Generation,
					Baseline: c.Baseline, Observed: observed[p].Entry, ObservedLFS: lfsRepresentation(observed[p]), ObservedAlternate: observed[p].Alternate,
					Review: reason != "released" || unclear[p] || moves[p] != nil || c.MoveGroup != 0, Reason: reason, Move: moves[p], moveReview: c.moveReview}
				s.Drafts[p] = d
				s.finishInterruptedPair(c)
				drafts = append(drafts, d)
				if d.Review {
					if err := a.event(tx, "review", c.Task, "Inspect draft "+p+" after "+reason, c.Worker); err != nil {
						return err
					}
				}
			}
			if err := a.freeVersion(tx, s, c, versionOf(observed[p]), reason); err != nil {
				return err
			}
			released = append(released, p)
		}
		if reason == "stopped" {
			for _, c := range s.Claims {
				if c.Session == session.ID {
					return conflict("new claims appeared during stop; inspect status")
				}
			}
			delete(s.Sessions, a.worker)
		}
		return nil
	}, func() error {
		if err := a.checkClaimAttributes(slices.Collect(maps.Keys(versions)), attributes); err != nil {
			return err
		}
		for _, c := range scope {
			version, ok := versions[c.Path]
			if !ok {
				continue
			}
			if e := a.repo.CheckFileVersion(c.Path, version); e != nil {
				return conflict("claims retained. %v. Inspect the current edits before retrying release or stop", e)
			}
		}
		return checkLeases(voluntary)
	})
	if err != nil {
		return nil, err
	}
	return M{"released": released, "drafts": drafts, "_text": fmt.Sprintf("Released %d claims, retained %d drafts\n", len(released), len(drafts))}, nil
}
func (a *App) freeVersion(tx *sql.Tx, s *State, c *Claim, entry readVersion, reason string) error {
	p := c.Path
	if !c.Resource {
		if reason == "expired" || reason == "stopped" {
			if _, err := tx.Exec("DELETE FROM observations WHERE session=? AND path=?", c.Session, p); err != nil {
				return err
			}
		} else if err := observeVersion(tx, &Session{ID: c.Session}, p, entry, ""); err != nil {
			return err
		}
		if err := a.notifyVersions(tx, s, p, entry, c.Session); err != nil {
			return err
		}
	}
	detail := p + " released"
	if c.Resource {
		detail = claimLabel(p) + " released"
	}
	if d := s.Drafts[p]; d != nil {
		detail += fmt.Sprintf(". Task %d still has a draft. Inspect atc explain %d before claiming", d.Task, d.Task)
	}
	if _, err := tx.Exec("INSERT INTO events(at,worker,action,task,detail,recipient) SELECT ?,?,'available',?,?,worker FROM waiting WHERE path=?", now(), c.Worker, c.Task, detail, p); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM waiting WHERE path=?", p); err != nil {
		return err
	}
	// Keep old hook tokens as tombstones. A repeated pre/post pair must
	// never attach a previously used call ID to a later lease.
	delete(s.Claims, p)
	s.Epoch++
	return a.record(tx, reason, c.Task, p)
}

// A checkpoint updates its claimant's own observation. A restore replaces
// live bytes for everyone and must notify the previous author as well.
func (a *App) notifyVersions(tx *sql.Tx, s *State, path string, entry readVersion, except string) error {
	current := encode(entry)
	for _, se := range s.Sessions {
		if se.ID == except {
			continue
		}
		var stamp string
		err := tx.QueryRow("SELECT stamp FROM observations WHERE session=? AND path=?", se.ID, path).Scan(&stamp)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		if stamp == current {
			continue
		}
		var read readerStamp
		if err = json.Unmarshal([]byte(stamp), &read); err != nil {
			return err
		}
		if read.Notified != nil && *read.Notified == entry {
			continue
		}
		if read.Entry != entry.Entry || entry.LFS != "" && read.LFS != "" && entry.LFS != read.LFS {
			if err = a.event(tx, "stale-read", se.Task, path+" changed. Read it again before claiming.", se.Worker); err != nil {
				return err
			}
			read.Notified = &entry
		} else {
			read.Notified = nil
		}
		if _, err = tx.Exec("UPDATE observations SET stamp=? WHERE session=? AND path=?", encode(read), se.ID, path); err != nil {
			return err
		}
	}
	return nil
}

const quickOutputLimit = 4 << 20

type capped struct {
	buffer  bytes.Buffer
	omitted int64
}

func (b *capped) String() string { return b.buffer.String() }

func (b *capped) Write(p []byte) (int, error) {
	keep := min(len(p), quickOutputLimit-b.buffer.Len())
	b.buffer.Write(p[:keep])
	b.omitted += int64(len(p) - keep)
	return len(p), nil
}

// Diagnostic paths are hints. Accept delimited filenames and common
// compiler locations, without matching the suffix of another path or
// combining unrelated text from the two output streams.
func mentionsPath(text, name string) bool {
	if name == "" {
		return false
	}
	for at := 0; at < len(text); {
		i := strings.Index(text[at:], name)
		if i < 0 {
			return false
		}
		i += at
		end := i + len(name)
		if (i == 0 || strings.IndexByte(" \t\n\r\"'`([{<:=", text[i-1]) >= 0) &&
			(end == len(text) || strings.IndexByte(" \t\n\r\"'`:(),;[]}>", text[end]) >= 0) {
			return true
		}
		at = i + 1
	}
	return false
}

func quickMentions(root, cwd, path, stdout, stderr string) bool {
	abs := filepath.Join(root, path)
	relative, err := filepath.Rel(filepath.Join(root, cwd), abs)
	if err != nil {
		return false
	}
	names := []string{path, "./" + path, abs}
	if relative != path {
		names = append(names, relative, "./"+relative)
	}
	for _, name := range names {
		if mentionsPath(stdout, name) || mentionsPath(stderr, name) {
			return true
		}
	}
	return false
}

func (a *App) quick(resources []string, guards []*os.File) (m M, err error) {
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	cfg, err := a.policy(s)
	if err != nil {
		return nil, err
	}
	if len(cfg.Quick.Command) == 0 {
		return nil, missing("no quick command configured. For shared checkout feedback, ask the lead to configure [quick] in atc.toml. For a pinned check use atc check NAME --task TASK with a [checks.NAME] profile")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if len(resources) > 0 {
		// An unavailable live command must not acquire a lease and
		// invalidate a final receipt without actually starting.
		if err := runner.CheckQuick(a.repo.Root, cfg); err != nil {
			return nil, missing("quick: %v", err)
		}
		for _, p := range resources {
			if c := s.Claims[p]; c != nil && c.Worker == a.worker {
				return nil, conflict("you already hold %s. Run atc --as %s quick without that option", claimLabel(p), a.worker)
			}
		}
		reply, e := a.claim(resources, false, 0, "", "")
		if e != nil {
			return nil, e
		}
		gen := reply["generation"].(int64)
		done := make(chan error, 1)
		go func() {
			ticker := time.NewTicker(time.Duration(s.Project.Lease) * time.Second / 3)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					done <- nil
					return
				case <-ticker.C:
					if _, e := a.renew(resources, gen); e != nil {
						done <- e
						cancel()
						return
					}
				}
			}
		}()
		defer func() {
			cancel()
			if e := <-done; e != nil {
				err = e
			}
			if _, e := a.release(resources, gen, false); e != nil && err == nil {
				err = e
			}
		}()
	}
	var out, stderr capped
	startedAt := now()
	err = runner.Quick(ctx, a.repo.Root, cfg, &out, &stderr, guards...)
	stdoutText, stderrText := out.String(), stderr.String()
	diag := stdoutText + stderrText
	m = M{"verified": false, "_text": diag}
	m.putText("stdout", stdoutText)
	m.putText("stderr", stderrText)
	if out.omitted != 0 || stderr.omitted != 0 {
		m["truncated"] = true
		m["stdout_omitted_bytes"], m["stderr_omitted_bytes"] = out.omitted, stderr.omitted
		m["_notice"] = fmt.Sprintf("ATC truncated quick output. Omitted %d bytes from stdout and %d bytes from stderr.\n", out.omitted, stderr.omitted)
	}
	if err != nil {
		var ce *runner.CommandError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			m["timed_out"] = true
			err = failure(assertion, "quick command timed out. Check the command and [quick] timeout_seconds in atc.toml")
		case errors.As(err, &ce):
			m["exit_code"] = ce.ExitCode
			err = failure(assertion, "%v", err)
		default:
			err = missing("quick: %v", err)
		}
		owners := map[string]string{}
		others := map[string]bool{}
		for p, c := range s.Claims {
			if c.Resource || c.Expires <= startedAt {
				continue
			}
			if c.Worker != a.worker {
				others[c.Worker] = true
			}
			if quickMentions(a.repo.Root, cfg.Quick.Cwd, p, stdoutText, stderrText) {
				owners[p] = c.Worker
			}
		}
		if len(owners) > 0 {
			m["owners"] = owners
			diag += "\nActive claims  " + encode(owners) + "\n"
		}
		if len(others) > 0 {
			var workers []string
			for w := range others {
				workers = append(workers, w)
			}
			slices.Sort(workers)
			guidance := "Quick uses the shared checkout. Other workers held file claims at launch (" + strings.Join(workers, ", ") + "). Inspect atc status and coordinate with the owners."
			m["guidance"] = guidance
			diag += "\n" + guidance + "\n"
		}
		m["_text"] = diag
	}
	return m, err
}
