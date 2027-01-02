package atc

import (
	"slices"

	"github.com/benmyles/atc/internal/gitstore"
)

// Both preconditions travel together when a worker releases an observed
// draft move. Neither path alone can pass ownership to a new lease.
type draftMove struct {
	From   string      `json:"from"`
	To     string      `json:"to"`
	Origin draftOrigin `json:"origin"`
	// A worker can read one draft before and after changing a rule.
	// Both IDs must belong to that exact same lease.
	AlternateOrigin string `json:"alternate_origin,omitempty"`
	// A later holder may edit a reviewed move before another handoff.
	// An omitted target represents the original byte-for-byte move.
	TargetOID string `json:"target_oid,omitempty"`
}

func (m *draftMove) target() string {
	return first(m.TargetOID, m.Origin.OID)
}

func (m *draftMove) origins() []draftOrigin {
	if m.AlternateOrigin == "" {
		return []draftOrigin{m.Origin}
	}
	other := m.Origin
	other.OID = m.AlternateOrigin
	return []draftOrigin{m.Origin, other}
}

func (s *State) hasMoveOrigins(m *draftMove) bool {
	for _, origin := range m.origins() {
		if !slices.Contains(s.DraftOrigins[m.From], origin) {
			return false
		}
	}
	return true
}

// A payload can move between ordinary and LFS paths without the two
// Git entries sharing a blob ID. Match on either representation but
// keep the actual destination entry for later review.
func moveOIDs(f gitstore.Captured) []string {
	if f.Alternate != "" && f.Alternate != f.OID {
		return []string{f.OID, f.Alternate}
	}
	return []string{f.OID}
}

// A changed pointer can match an observed source in another worker's
// session, even after that source was released. Keep the verified ID for
// reconciliation. Missing media must not prevent release for review.
func (a *App) resolveMovePointers(s *State, scope []*Claim, live map[string]gitstore.Captured) {
	if len(s.DraftOrigins) == 0 {
		return
	}
	for _, c := range scope {
		f := live[c.Path]
		if !f.Pointer || f.OID == c.Baseline.OID || !f.LFS.FitsOrdinaryFile() {
			continue
		}
		if oid, err := a.repo.PointerMoveOID(*f.LFS); err == nil {
			f.Alternate = oid
			live[c.Path] = f
		}
	}
}

// Never carry a link across a partial release, replacement lease or task
// change. The original ownership record must still be present at the source.
func (s *State) activeMove(c *Claim) *draftMove {
	if c == nil || c.Move == nil {
		return nil
	}
	m := c.Move
	from, to := s.Claims[m.From], s.Claims[m.To]
	if c != from && c != to || !m.Origin.ownedBy(from) || !m.Origin.ownedBy(to) ||
		from.Move == nil || to.Move == nil || *from.Move != *m || *to.Move != *m ||
		!s.hasMoveOrigins(m) {
		return nil
	}
	return m
}

// A reviewed pair has one lease generation. Editing just the destination
// must not allow the source to expire in the middle of that edit.
func (s *State) extendClaim(c *Claim, at, until int64) *Claim {
	c.Expires = until
	m := s.activeMove(c)
	if m == nil {
		return nil
	}
	other := s.Claims[m.From]
	if other == c {
		other = s.Claims[m.To]
	}
	if other.Expires <= at {
		return nil // never revive an expired claim
	}
	other.Expires = until
	return other
}

// For a partial release, an observed source may have moved to another
// file held by this worker. Inspect those claims without releasing them.
func (s *State) releaseScope(selected []*Claim) []*Claim {
	if len(selected) == 0 || len(s.DraftOrigins) == 0 || len(selected) == len(s.Claims) {
		return selected
	}
	paths := map[string]bool{}
	for _, c := range selected {
		if !c.Resource {
			paths[c.Path] = true
		}
	}
	if len(paths) == 0 {
		return selected
	}
	claims := slices.Clone(selected)
	hasSource := false
	for path, c := range s.Claims {
		if c.Session != selected[0].Session || c.Resource {
			continue
		}
		for _, o := range s.DraftOrigins[path] {
			if o.ownedBy(c) {
				hasSource = true
			}
		}
		if !paths[path] {
			claims = append(claims, c)
		}
	}
	if !hasSource {
		return selected
	}
	return claims
}

func (s *State) checkMoveRelease(selected []*Claim, moves map[string]*draftMove) error {
	paths := map[string]bool{}
	for _, c := range selected {
		paths[c.Path] = true
	}
	for _, c := range selected {
		for _, m := range []*draftMove{moves[c.Path], s.activeMove(s.Claims[c.Path])} {
			if m != nil && (!paths[m.From] || !paths[m.To]) {
				return conflict("moved draft needs both paths. Release %q and %q together to preserve the handoff", m.From, m.To)
			}
		}
	}
	return nil
}

// Only correlate an unambiguous pair of paths held by the same worker for
// the same task and released together. Ordinary tracked moves already have
// their deletion and addition. Keep every ambiguous source for review,
// even if a replacement now occupies its original path.
func (s *State) releasedMoves(claims []*Claim, live map[string]gitstore.Captured) (map[string]*draftMove, map[string][]draftOrigin) {
	if len(claims) < 2 || len(s.DraftOrigins) == 0 {
		return nil, nil
	}
	type key struct {
		task         int
		session, oid string
	}
	destinations := map[key][]string{}
	sources := map[key][]draftMove{}
	for _, prior := range claims {
		c := s.Claims[prior.Path]
		entry, ok := live[prior.Path]
		if !ok || c == nil || c.Resource || c.Generation != prior.Generation || c.Session != prior.Session || c.MoveGroup != 0 {
			continue
		}
		if entry.OID != "" && entry.OID != c.Baseline.OID {
			for _, oid := range moveOIDs(entry) {
				k := key{c.Task, c.Session, oid}
				destinations[k] = append(destinations[k], c.Path)
			}
		}
		active := s.activeMove(c)
		for _, origin := range s.DraftOrigins[c.Path] {
			if active != nil && active.From == c.Path && active.AlternateOrigin == origin.OID {
				continue
			}
			if origin.ownedBy(c) && !slices.Contains(moveOIDs(entry), origin.OID) {
				candidate := draftMove{From: c.Path, Origin: origin}
				if active != nil && active.From == c.Path && active.Origin == origin {
					// Only the previously reviewed destination can establish
					// continuity after its contents have changed.
					candidate = *active
					candidate.TargetOID = live[active.To].OID
				}
				k := key{c.Task, c.Session, candidate.target()}
				sources[k] = append(sources[k], candidate)
			}
		}
	}
	refs := map[string]int{}
	pairs := map[[2]string]*draftMove{}
	moves := map[string]*draftMove{}
	matchedSources := map[string][]draftOrigin{}
	for k, from := range sources {
		to := destinations[k]
		if len(to) == 0 {
			continue
		}
		// A reviewed link names a particular destination, independently
		// of content matches. Only retain it if both leases and the live
		// destination participated in this release.
		for i := range from {
			m := &from[i]
			if m.To == "" {
				matchedSources[m.From] = append(matchedSources[m.From], m.Origin)
			}
			if m.To != "" && slices.Contains(to, m.To) {
				moves[m.From], moves[m.To] = m, m
			}
		}
		if len(from) == 1 && len(to) == 1 && from[0].To == "" {
			move := from[0]
			move.To = to[0]
			if oid := live[move.To].OID; oid != move.Origin.OID {
				move.TargetOID = oid
			}
			// Two observed representations can name the exact same
			// source and destination. Count paths once, but carry both
			// origins into review. Prefer the target's actual Git ID.
			pair := [2]string{move.From, move.To}
			if other := pairs[pair]; other != nil {
				if move.TargetOID == "" {
					move.AlternateOrigin = other.Origin.OID
					pairs[pair] = &move
				} else {
					other.AlternateOrigin = move.Origin.OID
				}
				continue
			}
			pairs[pair] = &move
			refs[move.From]++
			refs[move.To]++
		}
	}
	for _, m := range pairs {
		// One fingerprint can have a unique destination while another
		// fingerprint of this source still matches several candidates.
		if len(matchedSources[m.From]) > len(m.origins()) {
			continue
		}
		if refs[m.From] == 1 && refs[m.To] == 1 && moves[m.From] == nil && moves[m.To] == nil {
			moves[m.From], moves[m.To] = m, m
		}
	}
	return moves, matchedSources
}

func (s *State) checkMoveClaim(d *Draft, captured map[string]gitstore.Captured, worker string) error {
	m := d.Move
	if m == nil {
		return nil
	}
	from, to := s.Drafts[m.From], s.Drafts[m.To]
	if from == nil || to == nil || from.Move == nil || to.Move == nil || *from.Move != *m || *to.Move != *m ||
		from.Task != d.Task || to.Task != d.Task || m.Origin.Task != d.Task || to.Observed.OID != m.target() ||
		!s.hasMoveOrigins(m) {
		return conflict("draft move changed. Inspect both paths with atc diff --task %d --live", d.Task)
	}
	_, hasFrom := captured[m.From]
	_, hasTo := captured[m.To]
	if !hasFrom || !hasTo {
		if d.MoveGroup != 0 {
			return nil // reviewMoveGroups names every missing member
		}
		return conflict("draft move needs review of both %q and %q. Run atc --as %s read -- FILE for each path, even an absent source. Inspect both and reclaim together with atc --as %s claim --review -- SOURCE DESTINATION", m.From, m.To, worker, worker)
	}
	return nil
}

func (m *draftMove) partialCheckpoint() error {
	return conflict("moved draft needs both paths. Include %q and %q in the checkpoint. If the destination is back at its baseline, review and release both paths together before reclaiming the remaining edits", m.From, m.To)
}

// Both draft records and both fresh reads were checked before installing
// any claims. Preserve that pair even if the destination was edited
// between release and the new review. Never credit a previous read.
func (s *State) reclaimMove(c *Claim, d *Draft, live map[string]gitstore.Captured) {
	m := d.Move
	if m == nil || live[m.To].OID == "" {
		return
	}
	link := *m
	if current := live[m.To].OID; current != m.target() {
		link.TargetOID = current
	}
	link.Origin = draftOrigin{m.Origin.OID, c.Task, c.Session, c.Generation}
	c.Move = &link
	if c.Path != m.From {
		return
	}
	for _, origin := range m.origins() {
		s.transferOrigin(c, origin)
	}
}

func (s *State) transferOrigin(c *Claim, from draftOrigin) {
	for i, origin := range s.DraftOrigins[c.Path] {
		if origin == from {
			s.DraftOrigins[c.Path][i] = draftOrigin{from.OID, c.Task, c.Session, c.Generation}
			return
		}
	}
}

type moveReview struct {
	MoveGroup   int64            `json:"move_group,omitempty"`
	MoveOrigins []draftOrigin    `json:"move_origins,omitempty"`
	Copy        *copyObservation `json:"copy_observation,omitempty"`
}

// A worker can release an explicit move and leave an identical edit
// claimed. Remember that the two copies coexisted at that boundary.
// The serial identifies this release, not just matching contents.
type copyObservation struct {
	Release int64  `json:"release"`
	OID     string `json:"oid"`
}

func (s *State) observeReleasedCopies(selected, scope []*Claim, live map[string]gitstore.Captured, moves map[string]*draftMove) {
	if len(moves) == 0 {
		return
	}
	held := map[string]bool{}
	targets := map[string]*Claim{}
	for _, c := range selected {
		held[c.Path] = true
		if m := moves[c.Path]; m != nil && m.To == c.Path && slices.Contains(moveOIDs(live[c.Path]), m.Origin.OID) {
			for _, oid := range moveOIDs(live[c.Path]) {
				targets[oid] = s.Claims[c.Path]
			}
		}
	}
	seen := map[string]*copyObservation{}
	for _, prior := range scope {
		oid := live[prior.Path].OID
		t := targets[oid]
		c := s.Claims[prior.Path]
		if held[prior.Path] || t == nil || c == nil || c.Generation != prior.Generation || c.Session != t.Session || c.Baseline.OID == oid || c.Expires <= now() {
			continue
		}
		if seen[t.Path] == nil {
			seen[t.Path] = &copyObservation{s.serial(), live[t.Path].OID}
		}
		c.Copy, t.Copy = seen[t.Path], seen[t.Path]
	}
}

// A source can expire before the destination or vice versa. Inspect
// other claims only in sessions where a previous draft was observed.
// This neither releases nor renews their still-valid leases.
func (s *State) expiryScope(expired []*Claim) []*Claim {
	if len(s.DraftOrigins) == 0 || len(expired) == len(s.Claims) {
		return expired
	}
	paths := map[string]bool{}
	sessions := map[string]bool{}
	for _, c := range expired {
		paths[c.Path] = true
		if !c.Resource && c.MoveGroup == 0 {
			sessions[c.Session] = true
		}
	}
	watched := map[string]bool{}
	for path, origins := range s.DraftOrigins {
		c := s.Claims[path]
		if c != nil && sessions[c.Session] && c.MoveGroup == 0 && slices.ContainsFunc(origins, func(o draftOrigin) bool { return o.ownedBy(c) }) {
			watched[c.Session] = true
		}
	}
	scope := expired
	for p, c := range s.Claims {
		if !paths[p] && watched[c.Session] && !c.Resource && c.MoveGroup == 0 {
			scope = append(scope, c)
		}
	}
	return scope
}

// Preserve ambiguity on interruption. For a pair with staggered leases
// leave the live side claimed until its owner releases it. Assign a group
// only where a source or matching destination actually stopped.
func (s *State) groupInterruptedMoves(scope []*Claim, live map[string]gitstore.Captured, moves map[string]*draftMove, sources map[string][]draftOrigin, ending map[string]bool) {
	for path, m := range moves {
		if path != m.From || ending[m.From] == ending[m.To] {
			continue
		}
		// One lease survives. Keep the known link with it so its next
		// release can restore the pair even after a destination edit.
		from, to := s.Claims[m.From], s.Claims[m.To]
		group := s.serial()
		from.MoveGroup, to.MoveGroup = group, group
		from.MoveOrigins = m.origins()
		from.Move, to.Move = m, m
		delete(sources, m.From)
		delete(moves, m.From)
		delete(moves, m.To)
	}
	if len(sources) == 0 {
		return
	}
	type key struct{ session, oid string }
	targets := map[key][]*Claim{}
	for _, prior := range scope {
		c := s.Claims[prior.Path]
		e := live[prior.Path]
		if c == nil || c.Generation != prior.Generation || c.Session != prior.Session || c.MoveGroup != 0 || moves[c.Path] != nil || e.OID == "" || e.OID == c.Baseline.OID {
			continue
		}
		for _, oid := range moveOIDs(e) {
			k := key{c.Session, oid}
			targets[k] = append(targets[k], c)
		}
	}
	groups := map[string]int64{}
	for path, origins := range sources {
		if moves[path] != nil {
			continue
		}
		c := s.Claims[path]
		for _, o := range origins {
			matches := targets[key{c.Session, o.OID}]
			if !ending[path] && !slices.ContainsFunc(matches, func(t *Claim) bool { return ending[t.Path] }) {
				continue
			}
			if groups[c.Session] == 0 {
				groups[c.Session] = s.serial()
			}
			c.MoveGroup = groups[c.Session]
			c.MoveOrigins = append(c.MoveOrigins, o)
			for _, dest := range matches {
				dest.MoveGroup = c.MoveGroup
			}
		}
	}
}

// When the surviving lease ends, the reviewed move and the group
// requirement can coexist. Neither lease can pass to the next holder
// until both drafts have been read together.
func (s *State) finishInterruptedPair(c *Claim) {
	if c.MoveGroup == 0 || c.Move == nil {
		return
	}
	link := *c.Move
	from, to := s.Drafts[link.From], s.Drafts[link.To]
	if from == nil || to == nil || from.MoveGroup != c.MoveGroup || to.MoveGroup != c.MoveGroup ||
		to.Observed.OID == "" || to.Observed.OID == to.Baseline.OID {
		return
	}
	link.TargetOID = to.Observed.OID
	from.Move, to.Move = &link, &link
}

// Report incomplete groups before requesting fresh reads. The caller
// checks all outstanding reviews before rebinding any source.
func (s *State) reviewMoveGroups(live map[string]gitstore.Captured, worker string) (map[string][]draftOrigin, error) {
	groups := map[int64]bool{}
	for path := range live {
		if d := s.Drafts[path]; d != nil && d.MoveGroup != 0 {
			groups[d.MoveGroup] = true
		}
	}
	if len(groups) == 0 {
		return nil, nil
	}
	for path, c := range s.Claims {
		if groups[c.MoveGroup] {
			if c.Worker == worker {
				return nil, conflict("interrupted move group %d still has your active claim on %q. Preserve the edits and release the remaining claims in that group with atc --as %s release -- FILE... Then read and reclaim all paths together with claim --review", c.MoveGroup, path, worker)
			}
			return nil, conflict("interrupted move group %d still has an active claim on %q. Ask %s to release it, then read and reclaim all paths together", c.MoveGroup, path, c.Worker)
		}
	}
	type key struct {
		group int64
		oid   string
	}
	targets := map[key]bool{}
	for path, d := range s.Drafts {
		if !groups[d.MoveGroup] {
			continue
		}
		entry, ok := live[path]
		if !ok {
			var paths []string
			for p, member := range s.Drafts {
				if member.MoveGroup == d.MoveGroup {
					paths = append(paths, p)
				}
			}
			slices.Sort(paths)
			return nil, conflict("interrupted move group %d needs all paths %q. Run atc --as %s read -- FILE for each, including absent files. Review the group and reclaim together with atc --as %s claim --review -- FILE...", d.MoveGroup, paths, worker, worker)
		}
		if entry.OID == d.Observed.OID && entry.OID != d.Baseline.OID {
			if entry.Pointer {
				entry.Alternate = d.ObservedAlternate
			}
			for _, oid := range moveOIDs(entry) {
				targets[key{d.MoveGroup, oid}] = true
			}
		}
	}
	resume := map[string][]draftOrigin{}
	for path, d := range s.Drafts {
		if !groups[d.MoveGroup] {
			continue
		}
		for _, origin := range d.MoveOrigins {
			if origin.Task != d.Task || origin.Session != d.Session || !slices.Contains(s.DraftOrigins[path], origin) {
				return nil, inconsistent("interrupted move group lost its source")
			}
			if targets[key{d.MoveGroup, origin.OID}] {
				resume[path] = append(resume[path], origin)
			}
		}
	}
	return resume, nil
}
