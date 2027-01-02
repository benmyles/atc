package atc

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

func (s *State) historyPins() []string {
	ids := append(s.tips(), s.Project.Base, s.Integration)
	for _, t := range s.Tasks {
		if !t.Landed {
			ids = append(ids, t.ParentTip)
		}
	}
	return ids
}

func (a *App) verifyHistory(s *State, prepared ...string) error {
	if err := a.verifyCheckpointRows(s, false); err != nil {
		return err
	}
	ids := append(s.historyPins(), prepared...)
	broken, err := a.repo.AuditPins(ids)
	if err != nil {
		return err
	}
	if len(broken) > 0 {
		if err := a.repo.Verify(broken[0]); err != nil {
			return missing("retained revision %s is unavailable; inspect atc recover. %v", broken[0], err)
		}
		return missing("retained revision %s is unavailable; inspect atc recover", broken[0])
	}
	return nil
}

func (s *State) draftVersion() string {
	if len(s.DraftOrigins) == 0 {
		return digest(s.Drafts)
	}
	return digest([]any{s.Drafts, s.DraftOrigins})
}

type draftOrigin struct {
	OID        string `json:"oid"`
	Task       int    `json:"task"`
	Session    string `json:"session"`
	Generation int64  `json:"generation"`
}

func (d draftOrigin) ownedBy(c *Claim) bool {
	return c != nil && d.Task == c.Task && d.Session == c.Session && d.Generation == c.Generation
}

// A matching observation is evidence of a source, not a transfer of
// ownership. Only reclaiming that task's still-present draft can bind
// its bytes to a replacement lease.
func (s *State) rememberDraft(c *Claim, entry gitstore.Entry, reclaim bool) bool {
	if c.Resource || entry.OID == "" || entry.OID == c.Baseline.OID || entry.Mode == "120000" {
		return false
	}
	origin := draftOrigin{entry.OID, c.Task, c.Session, c.Generation}
	for i, old := range s.DraftOrigins[c.Path] {
		if old.OID != origin.OID {
			continue
		}
		if reclaim && old.Task == origin.Task && old != origin {
			s.DraftOrigins[c.Path][i] = origin
			return true
		}
		return false
	}
	if s.DraftOrigins == nil {
		s.DraftOrigins = make(map[string][]draftOrigin)
	}
	s.DraftOrigins[c.Path] = append(s.DraftOrigins[c.Path], origin)
	return true
}

func (s *State) retireClaimOrigins(c *Claim) {
	origins := slices.DeleteFunc(s.DraftOrigins[c.Path], func(old draftOrigin) bool { return old.ownedBy(c) })
	if len(origins) == 0 {
		delete(s.DraftOrigins, c.Path)
	} else {
		s.DraftOrigins[c.Path] = origins
	}
}

// A newly created draft may have been moved away before its first
// checkpoint. The source is now absent both in the baseline and on disk.
// It still needs the same ownership and live checks as a changed file.
func (p *proposal) reviewedPaths() []string {
	if len(p.MoveSources) == 0 {
		return p.Paths
	}
	return slices.Sorted(maps.Keys(p.Leases))
}

func (p *proposal) reviewedEntry(path string) gitstore.Captured {
	if _, ok := p.MoveSources[path]; ok {
		return p.Before[path]
	}
	return p.Proposed[path]
}

// Compare only provenance used by the prepared selection. A concurrent
// observation of unrelated work must not disqualify an independent edit.
// This runs on already loaded metadata, with no filesystem or Git calls.
func (p *proposal) moveVersion(s *State) string {
	if len(s.DraftOrigins) == 0 && len(s.Drafts) == 0 {
		return ""
	}
	incoming := map[string]bool{}
	outgoing := map[string]bool{}
	adds, deletes := false, false
	for path, f := range p.Proposed {
		before := p.Before[path].OID
		if before == f.OID {
			continue
		}
		if before == "" {
			adds = true
		} else {
			outgoing[before] = true
		}
		if f.OID == "" {
			deletes = true
		} else {
			incoming[f.OID] = true
			if f.Alternate != "" {
				incoming[f.Alternate] = true
			}
		}
	}
	relevant := map[string][]draftOrigin{}
	for path, origins := range s.DraftOrigins {
		_, selected := p.Leases[path]
		for _, v := range origins {
			if selected || incoming[v.OID] {
				relevant[path] = append(relevant[path], v)
			}
			if selected {
				outgoing[v.OID] = true
			}
		}
	}
	drafts := map[string]*Draft{}
	for path, d := range s.Drafts {
		if incoming[d.Observed.OID] || incoming[d.ObservedAlternate] || incoming[d.Baseline.OID] ||
			outgoing[d.Observed.OID] || outgoing[d.ObservedAlternate] ||
			(adds || deletes) && d.Task == p.Task {
			drafts[path] = d
		}
	}
	type copyLease struct {
		Origin draftOrigin
		Proof  *copyObservation
	}
	copies := map[string]copyLease{}
	for path, c := range s.Claims {
		if c.Session != p.Session {
			continue
		}
		if e := c.ReviewedDraft; e != nil && (outgoing[e.OID] || outgoing[c.ReviewedAlternate]) {
			copies[path] = copyLease{draftOrigin{e.OID, c.Task, c.Session, c.Generation}, c.Copy}
		} else if c.Copy != nil && outgoing[c.Copy.OID] {
			copies[path] = copyLease{draftOrigin{c.Copy.OID, c.Task, c.Session, c.Generation}, c.Copy}
		}
	}
	if len(relevant) == 0 && len(drafts) == 0 && len(copies) == 0 {
		return ""
	}
	return digest([]any{relevant, drafts, copies})
}

func (p *proposal) bindMoveSources(s *State, unchanged map[string]gitstore.Captured, explicit bool) error {
	incoming := make(map[string]bool, len(p.Proposed))
	reviewed := map[string]draftOrigin{}
	for path, f := range p.Proposed {
		if f.OID != "" && p.Before[path].OID != f.OID {
			incoming[f.OID] = true
			if f.Alternate != "" {
				incoming[f.Alternate] = true
			}
		}
		if m := s.activeMove(s.Claims[path]); m != nil && m.To == path {
			reviewed[m.From] = m.Origin
		}
	}
	for _, path := range slices.Sorted(maps.Keys(unchanged)) {
		c := s.Claims[path]
		var sources []draftOrigin
		for _, origin := range s.DraftOrigins[path] {
			if origin.ownedBy(c) && (incoming[origin.OID] || reviewed[path] == origin) {
				sources = append(sources, origin)
			}
		}
		if len(sources) == 0 {
			if explicit {
				if m := s.activeMove(c); m != nil {
					return m.partialCheckpoint()
				}
				for rule := range p.Proposed {
					if dir, name := filepath.Split(rule); name == ".gitattributes" && strings.HasPrefix(path, dir) {
						return conflict("%q has the same Git blob and mode. If changing Git LFS tracking, preserve the file and ask the operator for separate review of a new base", path)
					}
				}
				return conflict("%q is unchanged. Select changed files and any claimed source of a moved draft", path)
			}
			continue
		}
		if p.MoveSources == nil {
			p.MoveSources = map[string][]draftOrigin{}
		}
		p.MoveSources[path] = sources
		p.Before[path] = unchanged[path]
		p.Leases[path] = c.Generation
	}
	return nil
}

// Git cannot tell a rename from a delete/add pair. Look beyond this
// worker's claims for a missing counterpart. An independently owned edit
// can proceed unless the two entries could be the same moved content.
// Original untracked human files need an explicit starting fingerprint:
// their disappearance does not show up in ordinary Git status.
func (a *App) unselectedMoves(s *State, p *proposal) error {
	return a.observeMoves(s, p, nil)
}

// A selected copy can be credited only while its original remains in
// place. Bracket the last content check with metadata observations of
// the matching sources and their tracking rules. Avoid scanning unrelated
// edits under the SQLite writer lock.
type moveWitnesses struct {
	paths    []string
	versions map[string]string
}

func (w *moveWitnesses) capture(repo *gitstore.Repo, s *State, p *proposal, incoming, outgoing map[string]bool) error {
	paths := map[string]bool{}
	for path, origins := range s.DraftOrigins {
		if p.Leases[path] != 0 {
			continue
		}
		for _, origin := range origins {
			if incoming[origin.OID] {
				paths[path] = true
				break
			}
		}
	}
	for path, d := range s.Drafts {
		if p.Leases[path] == 0 && (incoming[d.Observed.OID] || incoming[d.ObservedAlternate]) {
			paths[path] = true
		}
	}
	for path, e := range s.Project.Original {
		if e.Mode != "120000" && incoming[e.OID] {
			paths[path] = true
		}
	}
	// A reviewed copy can also explain an outgoing draft fingerprint.
	for path, c := range s.Claims {
		if p.Leases[path] == 0 && c.Session == p.Session && c.ReviewedDraft != nil &&
			(outgoing[c.ReviewedDraft.OID] || outgoing[c.ReviewedAlternate]) {
			paths[path] = true
		}
	}
	if len(paths) == 0 {
		return nil
	}
	w.paths = slices.Sorted(maps.Keys(paths))
	v, err := repo.DraftVersions(w.paths)
	if err != nil {
		return conflict("cannot inspect possible move sources. %v", err)
	}
	w.versions = v
	return nil
}

func (w *moveWitnesses) recheck(repo *gitstore.Repo) error {
	if len(w.paths) == 0 {
		return nil
	}
	current, err := repo.DraftVersions(w.paths)
	if err != nil || !maps.Equal(current, w.versions) {
		return conflict("possible move source or Git attributes changed during checkpoint. Inspect both ends of the move and review a fresh diff")
	}
	return nil
}

func (a *App) observeMoves(s *State, p *proposal, witnesses *moveWitnesses) error {
	// Check the final lease set, including implicit selections and recovery.
	// An unchanged destination can otherwise be dropped while its source
	// is checkpointed, leaving only half of a reviewed move claimed.
	for path := range p.Leases {
		if m := s.activeMove(s.Claims[path]); m != nil && (p.Leases[m.From] == 0 || p.Leases[m.To] == 0) {
			return m.partialCheckpoint()
		}
	}
	incoming := map[string]bool{}
	outgoing := map[string]bool{}
	var adds, deletes bool
	for path, f := range p.Proposed {
		// Recovery reloads the proposal without transient capture data.
		if f.OID != "" && f.Data == nil {
			live, err := a.repo.MoveCapture(path, false)
			if err != nil || live.Identity != f.Identity || live.Entry != f.Entry {
				return conflict("draft changed at %q", path)
			}
			f.Alternate = live.Alternate
			p.Proposed[path] = f
		}
		before := p.Before[path].OID
		if before != f.OID {
			// Recovery deserializes no transient move fingerprints.
			if f.Pointer && f.Alternate == "" {
				if f.LFS == nil {
					return conflict("missing Git LFS object at %q", path)
				}
				if f.LFS.FitsOrdinaryFile() {
					oid, err := a.repo.PointerMoveOID(*f.LFS)
					if err != nil {
						return conflict("cannot verify pointer at %q: %v", path, err)
					}
					f.Alternate = oid
					p.Proposed[path] = f
				}
			}
			if before == "" {
				adds = true
			} else {
				outgoing[before] = true
			}
			if f.OID == "" {
				deletes = true
			} else {
				incoming[f.OID] = true
				if f.Alternate != "" {
					incoming[f.Alternate] = true
				}
			}
		}
		for _, old := range s.DraftOrigins[path] {
			if !slices.Contains(moveOIDs(f), old.OID) {
				outgoing[old.OID] = true
			}
		}
	}
	if len(incoming) == 0 && len(outgoing) == 0 {
		return nil
	}
	if witnesses != nil {
		if err := witnesses.capture(a.repo, s, p, incoming, outgoing); err != nil {
			return err
		}
	}
	// A reclaimed addition can disappear and be absent from both Git and
	// liveChanges. Check its original location only for matching blobs.
	for path, origins := range s.DraftOrigins {
		for _, origin := range origins {
			if !incoming[origin.OID] {
				continue
			}
			if gen, selected := p.Leases[path]; selected {
				if origin.Task == p.Task && origin.Generation == gen && origin.Session == p.Session {
					continue
				}
			} else {
				current, e := a.repo.MoveCapture(path, true)
				if e == nil && slices.Contains(moveOIDs(current), origin.OID) && current.Mode != "120000" {
					continue
				}
				if c := s.Claims[path]; origin.ownedBy(c) && c.Session == p.Session && c.Expires > now() {
					return conflict("possible rename of your draft at %q. Keep the original claims, inspect atc --as %s diff --mine and include both paths in the checkpoint", path, c.Worker)
				}
			}
			return conflict("possible rename of a draft from task %d at %q. Select both paths under the original claims or arrange a reviewed handoff. For unrelated identical files, preserve both edits separately, return the matching paths to their baselines and release claims. Review retire_draft_origins in atc reconcile --preview before reclaiming", origin.Task, path)
		}
	}
	changes, err := a.liveChanges(s)
	if err != nil {
		return err
	}
	for _, d := range changes {
		if _, selected := p.Leases[d.Path]; selected {
			continue
		}
		initial, preexisting := s.Project.Original[d.Path]
		if preexisting && d.Error == "" && initial == d.Current {
			continue
		}
		old := d.Expected
		if preexisting {
			old = initial
		}
		draft := s.Drafts[d.Path]
		if d.Error != "" && (adds || deletes || incoming[old.OID] ||
			draft != nil && incoming[draft.Observed.OID]) {
			return conflict("ambiguous path change at %q. Inspect before checkpoint", d.Path)
		}
		if d.pointer != nil && d.pointer.FitsOrdinaryFile() && len(outgoing) != 0 && old.OID != d.Current.OID && !outgoing[d.Current.OID] {
			oid, err := a.repo.PointerMoveOID(*d.pointer)
			if err != nil {
				return conflict("cannot rule out a move to %q: %v", d.Path, err)
			}
			d.alternate = oid
		}
		uncertain := d.Task == 0 || d.Task == p.Task
		match := matchingMove(old, d.Current, incoming, outgoing) || old.OID != d.Current.OID && outgoing[d.alternate]
		if match && !incoming[old.OID] && s.reviewedCopy(p, d) {
			match = false
		}
		if match ||
			uncertain && ambiguousMove(old, d.Current, adds, deletes) {
			return conflict("possible unselected rename involving %q. Preserve unrelated edits and review both ends of the move", d.Path)
		}
		// An unfinished draft can contain bytes absent from the integration.
		if draft != nil && draft.Observed != old &&
			matchingMove(draft.Observed, d.Current, incoming, outgoing) {
			return conflict("possible rename of an unselected draft at %q. Coordinate with task %d", d.Path, draft.Task)
		}
	}
	return nil
}

// Both copies must be witnessed together at joint claim or explicit
// release. Later reads or an independently acquired lease cannot prove it.
func (s *State) reviewedCopy(p *proposal, d LiveChange) bool {
	c := s.Claims[d.Path]
	if c == nil || c.Task != p.Task || c.Session != p.Session || c.ReviewedDraft == nil || *c.ReviewedDraft != d.Current || d.Error != "" {
		return false
	}
	match := func(oid string) bool { return oid != "" && (oid == d.Current.OID || oid == d.alternate) }
	// A replacement at the source makes its prior draft an outgoing
	// fingerprint. The worker may have reviewed two copies of that draft
	// together and selected exactly one, leaving the other untouched.
	selectedCopy := false
	for path, f := range p.Proposed {
		peer := s.Claims[path]
		if peer != nil && peer.Generation == c.Generation && peer.ReviewedDraft != nil &&
			*peer.ReviewedDraft == f.Entry && (match(f.OID) || match(f.Alternate)) {
			selectedCopy = true
			break
		}
	}
	witnessed := false
	for path, f := range p.Proposed {
		if match(f.OID) || match(f.Alternate) {
			continue
		}
		if match(p.Before[path].OID) {
			return false
		}
		for _, origin := range s.DraftOrigins[path] {
			if !match(origin.OID) {
				continue
			}
			target := s.Claims[path]
			if !origin.ownedBy(target) || target.Generation != c.Generation {
				return false
			}
			if selectedCopy {
				witnessed = true
				continue
			}
			m := s.activeMove(target)
			if m == nil || m.To != path || p.Leases[m.From] != c.Generation {
				return false
			}
			together := target.ReviewedDraft != nil && target.ReviewedDraft.OID == origin.OID
			atRelease := target.Copy != nil && c.Copy != nil && *c.Copy == *target.Copy && c.Copy.OID == origin.OID && match(m.Origin.OID)
			if !together && !atRelease {
				return false
			}
			witnessed = true
		}
	}
	return witnessed
}

// Either end of a move can look like an ordinary modification. The
// destination might already exist, or a new file might replace the source.
func matchingMove(old, current gitstore.Entry, incoming, outgoing map[string]bool) bool {
	if old.OID == current.OID {
		return false
	}
	return old.Mode != "120000" && incoming[old.OID] ||
		current.Mode != "120000" && outgoing[current.OID]
}

func ambiguousMove(old, now gitstore.Entry, adds, deletes bool) bool {
	// An unselected symlink cannot be the other half of a regular-file
	// rename. Neither its contents nor its referent are admissible here.
	if old.Mode == "120000" || now.Mode == "120000" {
		return false
	}
	return old.OID == "" && now.OID != "" && deletes ||
		old.OID != "" && now.OID == "" && adds
}
