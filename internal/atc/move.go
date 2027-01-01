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
	// A later holder may edit a reviewed move before another handoff.
	// An omitted target represents the original byte-for-byte move.
	TargetOID string `json:"target_oid,omitempty"`
}

func (m *draftMove) target() string {
	return first(m.TargetOID, m.Origin.OID)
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
		!slices.Contains(s.DraftOrigins[m.From], m.Origin) {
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
// their deletion and addition. Also return potential sources which
// would disappear from the drafts without a matching destination.
func (s *State) releasedMoves(claims []*Claim, live map[string]gitstore.Entry) (map[string]*draftMove, map[string][]draftOrigin) {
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
			k := key{c.Task, c.Session, entry.OID}
			destinations[k] = append(destinations[k], c.Path)
		}
		for _, origin := range s.DraftOrigins[c.Path] {
			if origin.ownedBy(c) && entry.OID != origin.OID {
				candidate := draftMove{From: c.Path, Origin: origin}
				if m := s.activeMove(c); m != nil && m.From == c.Path && m.Origin == origin {
					// Only the previously reviewed destination can establish
					// continuity after its contents have changed.
					candidate.To = m.To
					candidate.TargetOID = live[m.To].OID
				}
				k := key{c.Task, c.Session, candidate.target()}
				sources[k] = append(sources[k], candidate)
			}
		}
	}
	refs := map[string]int{}
	var pairs []*draftMove
	moves := map[string]*draftMove{}
	sourcesAtBaseline := map[string][]draftOrigin{}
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
			if m.To == "" && live[m.From] == s.Claims[m.From].Baseline {
				sourcesAtBaseline[m.From] = append(sourcesAtBaseline[m.From], m.Origin)
			}
			if m.To != "" && slices.Contains(to, m.To) {
				moves[m.From], moves[m.To] = m, m
			}
		}
		if len(from) == 1 && len(to) == 1 && from[0].To == "" {
			move := from[0]
			move.To = to[0]
			pairs = append(pairs, &move)
			refs[move.From]++
			refs[move.To]++
		}
	}
	for _, m := range pairs {
		if refs[m.From] == 1 && refs[m.To] == 1 && moves[m.From] == nil && moves[m.To] == nil {
			moves[m.From], moves[m.To] = m, m
		}
	}
	return moves, sourcesAtBaseline
}

func (s *State) checkMoveClaim(d *Draft, captured map[string]gitstore.Entry) error {
	m := d.Move
	if m == nil {
		return nil
	}
	from, to := s.Drafts[m.From], s.Drafts[m.To]
	if from == nil || to == nil || from.Move == nil || to.Move == nil || *from.Move != *m || *to.Move != *m ||
		from.Task != d.Task || to.Task != d.Task || m.Origin.Task != d.Task || to.Observed.OID != m.target() ||
		!slices.Contains(s.DraftOrigins[m.From], m.Origin) {
		return conflict("draft move changed. Inspect both paths with atc diff --task %d --live", d.Task)
	}
	_, hasFrom := captured[m.From]
	_, hasTo := captured[m.To]
	if !hasFrom || !hasTo {
		return conflict("draft move needs review of both %q and %q. Read each file and use claim --review with both paths together", m.From, m.To)
	}
	return nil
}

// Both draft records and both fresh reads were checked before installing
// any claims. Preserve that pair even if the destination was edited
// between release and the new review. Never credit a previous read.
func (s *State) reclaimMove(c *Claim, d *Draft, live map[string]gitstore.Entry) {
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
	s.transferOrigin(c, m.Origin)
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

func (s *State) observeReleasedCopies(selected, scope []*Claim, live map[string]gitstore.Entry, moves map[string]*draftMove) {
	if len(moves) == 0 {
		return
	}
	held := map[string]bool{}
	targets := map[string]*Claim{}
	for _, c := range selected {
		held[c.Path] = true
		if m := moves[c.Path]; m != nil && m.To == c.Path && m.target() == m.Origin.OID {
			targets[m.target()] = s.Claims[c.Path]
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
		if seen[oid] == nil {
			seen[oid] = &copyObservation{s.serial(), oid}
		}
		c.Copy, t.Copy = seen[oid], seen[oid]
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
func (s *State) groupInterruptedMoves(scope []*Claim, live map[string]gitstore.Entry, moves map[string]*draftMove, sources map[string][]draftOrigin, ending map[string]bool) {
	for path, m := range moves {
		if path != m.From || ending[m.From] == ending[m.To] {
			continue
		}
		sources[m.From] = []draftOrigin{m.Origin}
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
		k := key{c.Session, e.OID}
		targets[k] = append(targets[k], c)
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

// Called after per-file ownership and fresh reads have been checked.
// Rebind only proven sources whose bytes still occur at a reviewed
// destination. The worker can then explicitly select a pair as before.
func (s *State) reviewMoveGroups(live map[string]gitstore.Entry) (map[string][]draftOrigin, error) {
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
			return nil, conflict("interrupted move group %d needs every path, including %q. Inspect atc explain %d, read each file and use claim --review for the whole group", d.MoveGroup, path, d.Task)
		}
		if entry.OID == d.Observed.OID && entry.OID != d.Baseline.OID {
			targets[key{d.MoveGroup, entry.OID}] = true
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
