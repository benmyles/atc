package atc

import (
	"maps"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

// Verify the durable proposal before consulting mutable preconditions.
// Stale leases may justify abandoning a candidate. A broken record cannot
// tell us which candidate or live writes the user would be retiring.
func (it *intent) validJournal(s *State, action, worker, phase string) bool {
	p := &it.Plan
	if it.ID != s.Pending || p.Action != action || p.Worker != worker || strings.TrimSpace(it.Message) == "" ||
		p.Generation != s.Generation || p.Identity != s.Project.Identity ||
		p.Base != s.Project.Base || p.Index != s.Project.Index || p.Integration != s.Integration ||
		phase == "writing" && action != "restore" {
		return false
	}
	if action == "checkpoint" || action == "restore" {
		if !p.validSelection(s.Reserved, s.Project.Format) {
			return false
		}
	} else if len(s.Reserved) != 0 || len(p.Leases) != 0 {
		return false
	}
	// Even an unbuilt intent must identify the reviewed task and parent.
	// These references cannot change while the generation is reserved.
	t := s.Tasks[p.Task]
	if action != "reconcile" && (t == nil || t.head() != p.Current) {
		return false
	}
	switch action {
	case "restack":
		if p.checkBranchScope(s) != nil {
			return false
		}
	case "reconcile":
		if p.Reconcile == nil || p.Reconcile.Head == "" || p.Task != 0 {
			return false
		}
	case "depends":
		parent := s.Tasks[p.Parent]
		if p.Source != t.ParentTip || parent == nil || parent.Tip == "" ||
			parent.Tip != first(p.CurrentParentTip, p.ParentTip) || (p.Via == "") != (p.CurrentParentTip == "") {
			return false
		}
	case "checkpoint", "restore":
		if t.Parent != p.Parent || t.ParentTip != p.ParentTip || (p.Source != "") != (action == "restore") {
			return false
		}
	default:
		return false
	}
	if phase == "intent" {
		return it.Integration == "" && it.NewTip == "" && it.Checkpoint == nil && len(it.Restacked) == 0
	}
	if it.Integration == "" || action != "restack" && len(it.Restacked) > 0 {
		return false
	}
	switch action {
	case "reconcile":
		want := p.Reconcile.Head
		if want == p.Base {
			want = p.Integration
		}
		return it.NewTip == "" && it.Checkpoint == nil && it.Integration == want
	case "restack":
		return it.Checkpoint == nil && it.NewTip == "" && it.validBranchEntries(s)
	case "depends":
		if t.Tip == "" {
			return it.NewTip == "" && it.Checkpoint == nil && len(p.Paths) == 0
		}
	}
	cp := it.Checkpoint
	if cp == nil || cp.At <= 0 || it.NewTip == "" || cp.Commit != it.NewTip || cp.Task != p.Task ||
		cp.Number != t.Number+1 || cp.Action != action || cp.Operation != it.ID ||
		cp.Worker != p.Worker || cp.Session != p.Session || cp.Message != it.Message ||
		cp.Base != p.Base || cp.ParentTask != p.Parent || cp.Parent != p.ParentTip ||
		!slices.Equal(cp.Paths, p.Paths) {
		return false
	}
	previous, source := p.Current, p.Source
	members := taskMembers(s, p.Task)
	if action == "depends" {
		previous, source = p.ParentTip, t.Tip
		members = taskMembers(s, p.Parent)
		if p.PinnedAncestors != nil {
			members = maps.Clone(p.PinnedAncestors)
		}
	}
	members[p.Task] = it.NewTip
	return cp.Previous == previous && cp.Source == source && maps.Equal(cp.Members, members)
}

func (p *proposal) validSelection(reserved []string, format string) bool {
	if len(p.Paths) == 0 || len(p.Paths) != len(p.Proposed) ||
		len(p.Before) != len(p.Paths)+len(p.MoveSources) ||
		!slices.Equal(reserved, p.reviewedPaths()) {
		return false
	}
	if p.Action == "restore" {
		if len(p.Leases) != 0 || len(p.MoveSources) != 0 {
			return false
		}
		for _, f := range p.Proposed {
			if f.Pointer || f.Identity != "" {
				return false
			}
		}
	} else if len(p.Leases) != len(p.Before) || p.Session == "" {
		return false
	}
	seen := map[string]bool{}
	for _, path := range p.Paths {
		f, ok := p.Proposed[path]
		if !ok || seen[path] || !f.ValidObservation(path, format) || f.Entry == p.Before[path].Entry ||
			p.Action == "checkpoint" && (f.OID == "") != (f.Identity == "") {
			return false
		}
		seen[path] = true
	}
	for path, origins := range p.MoveSources {
		if len(origins) == 0 || seen[path] {
			return false
		}
		seen[path] = true
	}
	for path, f := range p.Before {
		if !seen[path] || !f.ValidObservation(path, format) || p.Action == "checkpoint" && p.Leases[path] <= 0 {
			return false
		}
	}
	return true
}

// A pin proves retention. Also verify that the pinned commit and the
// integration describe the actual reviewed transition.
func (a *App) verifyJournalObjects(s *State, it *intent) error {
	p := &it.Plan
	cp := it.Checkpoint
	switch p.Action {
	case "reconcile":
		return nil // validated separately against the live checkout
	case "checkpoint", "restore":
		for _, rev := range slices.Compact([]string{cp.Previous, p.Integration}) {
			baseline, err := a.repo.Entries(rev, p.reviewedPaths())
			if err != nil {
				return err
			}
			for path, before := range p.Before {
				if before.Entry != baseline[path] {
					return conflict("operation journal disagrees with the retained baseline at %q", path)
				}
			}
		}
		if err := a.repo.Validate(cp.Previous, cp.Commit, p.Proposed); err != nil {
			return conflict("task changes differ from the operation journal. %v", err)
		}
		if err := a.repo.Validate(p.Integration, it.Integration, p.Proposed); err != nil {
			return conflict("integration changes differ from the operation journal. %v", err)
		}
		if p.Action == "restore" {
			source, err := a.checkpoint(p.Source)
			if err != nil || source.Task != cp.Task || source.Base != cp.Base || source.Parent != cp.Parent || source.Tree != cp.Tree {
				return conflict("restore journal disagrees with the requested checkpoint")
			}
			if err = a.checkRestoreProjection(p.Integration, p.Before); err != nil {
				return conflict("restore journal disagrees with the original tree. %v", err)
			}
			if err = a.checkRestoreProjection(cp.Commit, p.Proposed); err != nil {
				return conflict("restore journal disagrees with the target tree. %v", err)
			}
			if it.Integration != cp.Commit {
				if err = a.checkRestoreProjection(it.Integration, p.Proposed); err != nil {
					return conflict("restore journal disagrees with the integration. %v", err)
				}
			}
		}
	case "depends":
		paths, err := a.repo.DiffPaths(p.Integration, it.Integration)
		if err != nil || len(paths) != 0 {
			return conflict("dependency journal changes the integration projection")
		}
		if p.PinnedAncestors != nil {
			var frozen Checkpoint
			if p.Via == "" {
				frozen, err = a.taskCheckpoint(s.Tasks[p.Parent])
			} else {
				frozen, err = a.checkpoint(p.Via)
			}
			if err != nil || frozen.Task != p.Parent || frozen.Base != p.Base ||
				frozen.Commit != p.ParentTip || !maps.Equal(frozen.Members, p.PinnedAncestors) {
				return conflict("dependency journal disagrees with the frozen parent checkpoint")
			}
		}
	}
	members := s.members()
	prepared := it.Restacked
	if cp != nil {
		prepared = []Checkpoint{*cp}
	}
	var commits []gitstore.JournalCommit
	for _, c := range prepared {
		members[c.Task] = c.Commit
		want := gitstore.JournalCommit{Commit: c.Commit, Parent: c.Previous, Tree: c.Tree, Message: c.gitMessage()}
		if c.Action == "depends" || c.Action == "restack" {
			want.OldParent, want.Source = s.Tasks[c.Task].ParentTip, c.Source
			paths, err := a.repo.DiffPaths(c.Previous, c.Commit)
			if err != nil || !slices.Equal(paths, c.Paths) {
				return conflict("replay journal disagrees with the contribution of task %d", c.Task)
			}
		}
		commits = append(commits, want)
	}
	if err := a.repo.VerifyJournalCommits(commits); err != nil {
		return conflict("cannot verify the checkpoint journal. %v", err)
	}
	if err := a.repo.VerifyComposition(p.Base, members, it.Integration); err != nil {
		return conflict("cannot verify the integration journal. %v", err)
	}
	return nil
}
