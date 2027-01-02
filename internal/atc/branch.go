package atc

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/benmyles/atc/internal/gitstore"
)

// A branch restack follows existing code edges only. The anchor and
// already-current branches are inputs, never implicit rewrite targets.
type branchChange struct {
	Task         int      `json:"task"`
	Number       int      `json:"number"`
	Parent       int      `json:"parent"`
	ParentNumber int      `json:"parent_number"`
	OldParent    string   `json:"old_parent"`
	Source       string   `json:"source"`
	Paths        []string `json:"paths"`
	Tree         string   `json:"tree"`
}

func (a *App) planRestack(s *State, o options, p *proposal) error {
	if err := o.count(1, -1); err != nil {
		return err
	}
	anchors := make([]int, len(o.pos))
	for i, raw := range o.pos {
		id, err := number(raw)
		if err != nil {
			return err
		}
		anchors[i] = id
	}
	slices.Sort(anchors)
	return a.planBranch(s, anchors, p)
}

// Evaluate disjoint branches in a single dependency order. Every named
// parent must contribute a change and stay outside the replay itself.
func (s *State) branchChanges(anchors []int) ([]branchChange, error) {
	numbers := map[int]int{}
	origin := map[int]int{}
	moved := map[int]bool{}
	for i, anchor := range anchors {
		if i > 0 && anchors[i-1] >= anchor {
			return nil, conflict("list each restack parent once")
		}
		root, err := s.activeTask(anchor)
		if err != nil {
			return nil, err
		}
		if b := s.ancestryBlocker(root); b != "" {
			return nil, conflict("%s", b)
		}
		if root.Tip == "" {
			return nil, missing("task %d has no checkpoint", anchor)
		}
		numbers[anchor] = root.Number
		origin[anchor] = anchor
	}
	for _, anchor := range anchors {
		for _, ancestor := range s.ancestors(s.Tasks[anchor].Parent) {
			if origin[ancestor] != 0 {
				return nil, conflict("task %d is already below task %d. Name only disjoint restack parents", anchor, ancestor)
			}
		}
	}
	var changes []branchChange
	for _, id := range s.order() {
		t := s.Tasks[id]
		number, below := numbers[t.Parent]
		if !below || t.Landed || t.Tip == "" {
			continue
		}
		parent := s.Tasks[t.Parent]
		origin[id] = origin[t.Parent]
		if t.ParentTip == parent.Tip && number == parent.Number {
			numbers[id] = t.Number
			continue
		}
		numbers[id] = t.Number + 1
		moved[origin[id]] = true
		changes = append(changes, branchChange{Task: id, Number: numbers[id], Parent: t.Parent, ParentNumber: number, OldParent: t.ParentTip, Source: t.Tip})
	}
	for _, anchor := range anchors {
		if !moved[anchor] {
			// A child with no checkpoint can still follow an old parent.
			// Only a separately reviewed dependency can advance that edge.
			for _, id := range s.taskIDs() {
				t := s.Tasks[id]
				if t.Tip == "" && origin[t.Parent] == anchor && t.ParentTip != s.Tasks[t.Parent].Tip &&
					s.directBlocker(t) == "" && s.blocker(s.Tasks[t.Parent]) == "" {
					return nil, conflict("task %d has no outdated checkpointed descendants. Task %d has no checkpoint yet. Review atc depends %d %d --preview to update its parent", anchor, id, id, t.Parent)
				}
			}
			return nil, conflict("task %d has no outdated checkpointed descendants. Use atc explain %d to inspect the task and its parent", anchor, anchor)
		}
	}
	return changes, nil
}

// A question or reopened prerequisite can invalidate a valid plan. Check
// these separately from the immutable scope recorded in the journal.
func (s *State) branchReady(anchors []int, changes []branchChange) error {
	for _, anchor := range anchors {
		if b := s.directBlocker(s.Tasks[anchor]); b != "" {
			return conflict("task %d: %s", anchor, b)
		}
	}
	for _, change := range changes {
		for _, id := range []int{change.Task, change.Parent} {
			if b := s.directBlocker(s.Tasks[id]); b != "" {
				return conflict("task %d: %s", id, b)
			}
		}
	}
	return nil
}

func (p *proposal) branchParents() []int {
	if len(p.Anchors) == 0 {
		return []int{p.Task}
	}
	return p.Anchors
}

func (p *proposal) validateBranch(s *State) error {
	if err := p.checkBranchScope(s); err != nil {
		return err
	}
	return s.branchReady(p.branchParents(), p.Branch)
}

func (p *proposal) checkBranchScope(s *State) error {
	anchors := p.branchParents()
	if len(p.Anchors) == 1 || anchors[0] != p.Task {
		return conflict("restack parents changed")
	}
	changes, err := s.branchChanges(anchors)
	if err != nil {
		return err
	}
	if len(changes) != len(p.Branch) || len(changes) != len(p.Affected) {
		return conflict("restack membership changed")
	}
	for i, want := range changes {
		got := p.Branch[i]
		if got.Task != p.Affected[i] || got.Task != want.Task || got.Number != want.Number || got.Parent != want.Parent || got.ParentNumber != want.ParentNumber || got.OldParent != want.OldParent || got.Source != want.Source || got.Tree == "" {
			return conflict("task %d changed since branch review", want.Task)
		}
	}
	return nil
}

func (p *proposal) branchReplay(s *State, operation string) gitstore.BranchReplay {
	spec := gitstore.BranchReplay{Base: p.Base, Integration: p.Integration, Members: s.members()}
	for _, item := range p.Branch {
		msg := item.checkpoint(p, operation).gitMessage()
		spec.Steps = append(spec.Steps, gitstore.BranchStep{Task: item.Task, Parent: item.Parent, OldParent: item.OldParent, Message: msg})
	}
	return spec
}

func (item branchChange) checkpoint(p *proposal, operation string) Checkpoint {
	return Checkpoint{Task: item.Task, Number: item.Number, Tree: item.Tree,
		ParentTask: item.Parent, Base: p.Base, Source: item.Source, Paths: item.Paths, Action: p.Action,
		Operation: operation, Message: fmt.Sprintf("Restack task %d on task %d", item.Task, item.Parent), Worker: p.Worker}
}

func (a *App) planBranch(s *State, anchors []int, p *proposal) error {
	if len(anchors) == 0 {
		return bad("name at least one restack parent")
	}
	changes, err := s.branchChanges(anchors)
	if err != nil {
		return err
	}
	if err = s.branchReady(anchors, changes); err != nil {
		return err
	}
	anchor := anchors[0]
	if len(anchors) > 1 {
		p.Anchors = anchors
	}
	p.Task, p.Current, p.Branch = anchor, s.Tasks[anchor].Tip, changes
	trees, err := a.repo.PreviewBranch(p.branchReplay(s, "preview"))
	if err != nil {
		if errors.Is(err, gitstore.ErrConflict) || errors.Is(err, gitstore.ErrUnsupportedCheckout) {
			return conflict("%v. Integration unchanged. Review the individual contributions", err)
		}
		return err
	}
	for i, item := range p.Branch {
		paths, e := a.repo.DiffPaths(item.OldParent, item.Source)
		if e != nil {
			return e
		}
		p.Branch[i].Paths = paths
		p.Branch[i].Tree = trees[item.Task]
		p.Affected = append(p.Affected, item.Task)
	}
	return p.validate(s)
}

func (a *App) buildBranch(s *State, it *intent) error {
	p := &it.Plan
	start := time.Now()
	result, err := a.repo.BuildBranch(p.branchReplay(s, it.ID))
	if err != nil {
		return err
	}
	it.Timings["replay_and_compose"] = time.Since(start).Milliseconds()
	start = time.Now()
	for _, item := range p.Branch {
		if result.Trees[item.Task] != item.Tree {
			return conflict("replayed tree changed for task %d", item.Task)
		}
		t := s.Tasks[item.Task]
		t.ParentTip = s.Tasks[t.Parent].Tip
		t.Tip = result.Commits[t.ID]
		if err := a.repo.Pin(t.Tip); err != nil {
			return err
		}
		cp := item.checkpoint(p, it.ID)
		cp.Commit, cp.Previous, cp.Parent = t.Tip, t.ParentTip, t.ParentTip
		cp.At, cp.Members = now(), taskMembers(s, t.ID)
		it.Restacked = append(it.Restacked, cp)
		fault("restack-member-pinned")
	}
	it.Integration = result.Integration
	if err := a.repo.Pin(it.Integration); err != nil {
		return err
	}
	it.Timings["pin"] = time.Since(start).Milliseconds()
	return nil
}

// Replay membership in memory from the original snapshot. Later children
// must include the new commit of every parent already in this approval.
func (it *intent) validBranchEntries(s *State) bool {
	if len(it.Restacked) != len(it.Plan.Branch) {
		return false
	}
	tips := s.members()
	for i, cp := range it.Restacked {
		item := it.Plan.Branch[i]
		if cp.Task != item.Task || cp.Number != item.Number || cp.Source != item.Source || cp.Tree != item.Tree ||
			cp.Action != "restack" || cp.Worker != it.Plan.Worker || cp.Session != "" || cp.At <= 0 || cp.Commit == "" || cp.Parent != tips[item.Parent] ||
			cp.Message != fmt.Sprintf("Restack task %d on task %d", item.Task, item.Parent) ||
			cp.Operation != it.ID || cp.Base != it.Plan.Base || cp.ParentTask != item.Parent || cp.Parent != cp.Previous || !slices.Equal(cp.Paths, item.Paths) {
			return false
		}
		tips[cp.Task] = cp.Commit
		ancestors := s.ancestors(cp.Task)
		if len(ancestors) != len(cp.Members) {
			return false
		}
		for _, id := range ancestors {
			if cp.Members[id] != tips[id] {
				return false
			}
		}
	}
	return true
}

// After checking retention, compare each replayed commit to the branch
// plan and verify that the combined contents have stayed the same.
func (a *App) verifyBranch(s *State, it *intent) error {
	if !it.validBranchEntries(s) {
		return conflict("inconsistent branch checkpoint journal")
	}
	for _, cp := range it.Restacked {
		tree, err := a.repo.Tree(cp.Commit)
		if err != nil {
			return err
		}
		chain, err := a.repo.FirstParentChain(cp.Parent, cp.Commit)
		if err != nil || len(chain) != 1 || tree != cp.Tree {
			return conflict("branch commit for task %d differs from reviewed tree or parent", cp.Task)
		}
	}
	paths, err := a.repo.DiffPaths(it.Plan.Integration, it.Integration)
	if err != nil {
		return err
	}
	if len(paths) != 0 {
		return conflict("branch restack changed the integration at %q", paths[0])
	}
	return nil
}

func (a *App) installBranch(tx *sql.Tx, s *State, it *intent) error {
	for _, cp := range it.Restacked {
		t := s.Tasks[cp.Task]
		if s.Tasks[t.Parent].Tip != cp.Parent {
			return conflict("task %d parent changed", cp.Task)
		}
		t.Tip, t.ParentTip, t.Number, t.Done = cp.Commit, cp.Parent, cp.Number, false
		if !maps.Equal(taskMembers(s, cp.Task), cp.Members) {
			return conflict("task %d ancestry changed", cp.Task)
		}
		if _, err := tx.Exec("INSERT INTO checkpoints VALUES(?,?,?,?)", cp.Task, cp.Number, cp.Commit, encode(cp)); err != nil {
			return err
		}
		if err := a.event(tx, "restacked", t.ID, fmt.Sprintf("Task %d restacked as %d.%d. Review and check this checkpoint again.", t.ID, t.ID, t.Number), t.Owner); err != nil {
			return err
		}
		fault("restack-member-in-transaction")
	}
	// An uncheckpointed child has no contribution to replay. Its existing
	// edge still needs separate approval before work can begin.
	for _, id := range s.taskIDs() {
		child := s.Tasks[id]
		if !child.Landed && child.Tip == "" && slices.Contains(it.Plan.Affected, child.Parent) {
			if err := a.event(tx, "parent-moved", id, fmt.Sprintf("Review atc depends %d %d --preview", id, child.Parent), child.Owner); err != nil {
				return err
			}
		}
	}
	return nil
}
