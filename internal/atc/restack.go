package atc

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

// Restacking a parent replaces its tip. A dependent task can still
// include the earlier parent without sharing that commit's ancestry with
// the new tip. Git may report a conflict even on disjoint contributions.
// Ask for a reviewed restack only when the proposed selection really
// cannot compose. Do not block unrelated edits or rewrite any child.
func (a *App) checkStaleComposition(s *State, p *proposal) error {
	var stale []int
	for _, id := range s.order() {
		t := s.Tasks[id]
		if id != p.Task && !t.Landed && t.Tip != "" && t.Parent != 0 && s.Tasks[t.Parent].Tip != t.ParentTip {
			stale = append(stale, id)
		}
	}
	// A different parent or a selected rule can change how a file is
	// interpreted even when no sibling is outdated. Classify a rejected
	// conversion the same way with or without unrelated stale branches.
	checkAttributes := false
	for path, f := range p.Proposed {
		if f.LFS != nil || path == ".gitattributes" || strings.HasSuffix(path, "/.gitattributes") {
			checkAttributes = true
			break
		}
	}
	if len(stale) == 0 && p.Action != "depends" && !checkAttributes {
		return nil
	}
	compositionErr := a.previewComposition(s, p)
	if compositionErr == nil {
		return nil
	}
	if len(stale) == 0 || !errors.Is(compositionErr, gitstore.ErrConflict) {
		if checkAttributes {
			return conflict("review the proposed Git attributes and selection: %v", compositionErr)
		}
		if errors.Is(compositionErr, gitstore.ErrConflict) || errors.Is(compositionErr, gitstore.ErrUnsupportedCheckout) {
			return conflict("%v. Integration unchanged. Review the parent and child contributions", compositionErr)
		}
		return compositionErr
	}
	slices.Reverse(stale)
	ids, e := a.relatedRestacks(s, p, stale)
	if e != nil {
		return e
	}
	next, e := a.restackAdvice(s, p, ids)
	if e != nil {
		return e
	}
	if next != "" {
		return conflict("%v. Integration unchanged. Keep your edits and ask the lead to review %s first. Preview your changes again after the approved restack", compositionErr, next)
	}
	return conflict("%v. Integration unchanged. Keep your edits. No related restack could be verified. Inspect atc explain %d and atc review --task %d with the lead", compositionErr, p.Task, p.Task)
}

func (a *App) relatedRestacks(s *State, p *proposal, stale []int) ([]int, error) {
	// Updating a stale ancestor can require an older descendant to
	// move first. A list in dependency order can lead users in circles.
	// Prefer the deepest related child, then the subtrees of the
	// proposed and existing parents. Offer only a step independently
	// validated against this exact snapshot.
	var children, target, previous, former []int
	oldParent := s.Tasks[p.Task].Parent
	related := map[int]bool{}
	changed, err := a.changedAncestors(s, p)
	if err != nil {
		return nil, err
	}
	for _, id := range stale {
		line := s.ancestors(id)
		switch {
		case slices.Contains(line, p.Task):
			children = append(children, id)
		case slices.Contains(line, p.Parent):
			target = append(target, id)
		case slices.Contains(line, oldParent):
			previous = append(previous, id)
		default:
			// A bridge can have moved to another branch while its child
			// still contains a previous revision of the file being saved.
			// Inspect immutable membership, then follow the child's
			// current parents if it cannot move by itself.
			t := s.Tasks[id]
			cp, e := a.taskCheckpoint(t)
			if e != nil {
				return nil, e
			}
			matches := slices.ContainsFunc(line, func(i int) bool { return changed[i] })
			for member := range cp.Members {
				if changed[member] {
					matches = true
					break
				}
			}
			if matches {
				for _, ancestor := range line {
					related[ancestor] = true
				}
			}
			if related[id] {
				former = append(former, id)
			}
		}
	}
	return slices.Concat(children, target, previous, former), nil
}

// Replacing an edge can drop an entire former stack. Another stale
// branch may refer to one of those ancestors without containing either
// endpoint of the requested edge. Compare both sides by task and exact
// revision so a shared, unchanged root does not relate every sibling.
func (a *App) changedAncestors(s *State, p *proposal) (map[int]bool, error) {
	changed := map[int]bool{p.Task: true, p.Parent: true, s.Tasks[p.Task].Parent: true}
	if p.Action != "depends" {
		return changed, nil
	}
	old, err := a.taskCheckpoint(s.Tasks[p.Task])
	if err != nil {
		return nil, err
	}
	next := p.PinnedAncestors
	if next == nil {
		next = taskMembers(s, p.Parent)
	}
	for id, oid := range old.Members {
		if next[id] != oid {
			changed[id] = true
		}
	}
	for id, oid := range next {
		if old.Members[id] != oid {
			changed[id] = true
		}
	}
	return changed, nil
}

func (a *App) restackAdvice(s *State, p *proposal, ids []int) (string, error) {
	try := func(id int, via string) (string, error) {
		parent := s.Tasks[id].Parent
		review := proposal{Action: "depends", Worker: p.Worker, Identity: p.Identity, Generation: p.Generation, Base: p.Base, Index: p.Index, Integration: p.Integration}
		o := options{pos: []string{strconv.Itoa(id), strconv.Itoa(parent)}}
		name := fmt.Sprintf("atc depends %d %d", id, parent)
		if via != "" {
			o.flags = map[string][]string{"via": {via}}
			name += " --via " + via
		}
		if e := a.planDepends(s, o, &review); e != nil {
			if exit(e) == coordination {
				return "", nil
			}
			return "", e
		}
		if e := a.previewComposition(s, &review); e != nil {
			if errors.Is(e, gitstore.ErrConflict) || errors.Is(e, gitstore.ErrUnsupportedCheckout) {
				return "", nil
			}
			return "", e
		}
		return name + " --preview", nil
	}
	for _, id := range ids {
		if name, e := try(id, ""); e != nil || name != "" {
			return name, e
		}
	}
	// A different intermediate plan for the requested edge is useful
	// only when its direct update just failed.
	if t := s.Tasks[p.Task]; p.Action == "depends" && p.Via == "" && t.Parent == p.Parent && t.ParentTip != p.ParentTip {
		ids = append([]int{p.Task}, ids...)
	}
	for _, id := range ids {
		child := s.Tasks[id]
		parent := s.Tasks[child.Parent]
		var candidates []int
		for _, other := range s.Tasks {
			if other.Landed || other.Parent != parent.ID || other.Tip == "" || other.ParentTip == child.ParentTip || other.ParentTip == parent.Tip {
				continue
			}
			n, e := a.parentNumber(other)
			if e != nil {
				return "", e
			}
			candidates = append(candidates, n)
		}
		slices.Sort(candidates)
		for _, n := range slices.Backward(slices.Compact(candidates)) {
			if name, e := try(id, fmt.Sprintf("%d.%d", parent.ID, n)); e != nil || name != "" {
				return name, e
			}
		}
	}
	// Some old histories form a conflict in every intermediate order.
	// Only suggest a group approval when that whole replay is clean.
	tryBranch := func(anchors []int) (string, error) {
		plan := proposal{Action: "restack", Worker: p.Worker, Identity: p.Identity, Generation: p.Generation, Base: p.Base, Index: p.Index, Integration: p.Integration}
		if e := a.planBranch(s, anchors, &plan); e != nil {
			if exit(e) == coordination {
				return "", nil
			}
			return "", e
		}
		args := make([]string, len(anchors))
		for i, id := range anchors {
			args[i] = strconv.Itoa(id)
		}
		return "atc restack " + strings.Join(args, " ") + " --preview", nil
	}
	seen := map[int]bool{}
	roots := map[int]bool{}
	for _, id := range append(ids, p.Task) {
		ancestors := s.ancestors(id)
		// The first stale edge determines the narrowest current parent
		// able to refresh this task and its intervening ancestors.
		for _, node := range ancestors {
			t := s.Tasks[node]
			if t.Parent != 0 && t.ParentTip != s.Tasks[t.Parent].Tip {
				roots[t.Parent] = true
				break
			}
		}
		for _, anchor := range slices.Backward(ancestors) {
			t := s.Tasks[anchor]
			if seen[anchor] || s.blocker(t) != "" || t.Tip == "" {
				continue
			}
			seen[anchor] = true
			if name, e := tryBranch([]int{anchor}); e != nil || name != "" {
				return name, e
			}
		}
	}
	// Related frozen histories can intersect even after their declared
	// code parents have diverged. Name every branch in the approval.
	var anchors []int
	for _, id := range s.taskIDs() {
		if roots[id] && !slices.ContainsFunc(s.ancestors(s.Tasks[id].Parent), func(i int) bool { return roots[i] }) {
			anchors = append(anchors, id)
		}
	}
	if len(anchors) > 1 {
		return tryBranch(anchors)
	}
	return "", nil
}

func (a *App) previewComposition(s *State, p *proposal) error {
	tips := make([]string, 0, len(s.Tasks))
	position := -1
	for _, id := range s.taskIDs() {
		t := s.Tasks[id]
		if id == p.Task {
			position = len(tips)
		}
		if id == p.Task || t.Tip != "" && !t.Landed {
			tips = append(tips, t.Tip)
		}
	}
	test := gitstore.CompositionPreview{Base: p.Base, Integration: p.Integration, Parent: p.Current,
		Tips: tips, Replace: position, Selection: p.Proposed}
	if p.Action == "depends" {
		test.ReplayFrom = s.Tasks[p.Task].ParentTip
		test.Parent = p.ParentTip
	}
	return a.repo.PreviewComposition(test)
}

func (a *App) planDepends(s *State, o options, p *proposal) error {
	if err := o.count(2, 2); err != nil {
		return err
	}
	id, err := number(o.pos[0])
	if err != nil {
		return err
	}
	lower, err := number(o.pos[1])
	if err != nil {
		return err
	}
	t, err := s.activeTask(id)
	if err != nil {
		return err
	}
	parent, err := s.task(lower)
	if err != nil {
		return err
	}
	if id == lower {
		return conflict("task cycle. Task %d cannot depend on itself. Use atc depends UPPER LOWER --preview with two different task IDs", id)
	}
	if s.depends(lower, id) {
		return conflict("task cycle. Proposed parent task %d already depends on task %d. Inspect atc explain %d for its code parent and prerequisites", lower, id, lower)
	}
	if parent.Tip == "" {
		return missing("parent task %d has no checkpoint. Check the order in atc depends UPPER LOWER --preview. Inspect atc diff --task %d --live and wait for the lower task's first checkpoint", lower, lower)
	}
	if b := s.directBlocker(parent); b != "" {
		return conflict("parent: %s", b)
	}
	p.ParentTip = parent.Tip
	if o.has("via") {
		if err := a.selectIntermediate(s, t, parent, o.get("via"), p); err != nil {
			return err
		}
	} else if b := s.blocker(parent); b != "" {
		// An older child can prevent replacing its own parent. Allow
		// explicit alignment to that parent's existing immutable tip,
		// without crediting ancestors it has not incorporated.
		if t.Parent != lower || t.Tip == "" || t.ParentTip == parent.Tip {
			return conflict("parent: %s", b)
		}
		frozen, e := a.checkpoint(fmt.Sprintf("%d.%d", parent.ID, parent.Number))
		if e != nil {
			return e
		}
		if frozen.Commit != parent.Tip || frozen.Members[parent.ID] != parent.Tip {
			return missing("parent task %d has inconsistent ancestry", parent.ID)
		}
		p.PinnedAncestors = frozen.Members
		p.FollowUp = fmt.Sprintf("Intermediate restack onto task %d at %s. The stack remains outdated. %s. After updating the parent, review atc depends %d %d --preview again", parent.ID, short(parent.Tip), b, t.ID, lower)
	}
	if t.Parent == lower && t.ParentTip == parent.Tip {
		return conflict("dependency is already current. Task %d follows %d.%d. Use atc explain %d to check for other blockers", id, lower, parent.Number, id)
	}
	p.Task = id
	p.Current = t.head()
	p.Parent = lower
	p.Source = t.ParentTip
	if t.Tip != "" {
		p.Paths, err = a.repo.DiffPaths(t.ParentTip, t.Tip)
		if err != nil {
			return err
		}
	}
	if len(p.Paths) > 0 {
		old, err := a.repo.Entries(t.ParentTip, p.Paths)
		if err != nil {
			return err
		}
		next, err := a.repo.Entries(p.ParentTip, p.Paths)
		if err != nil {
			return err
		}
		for _, path := range p.Paths {
			if old[path] != next[path] {
				return conflict("parent also changed %q; review ownership before restacking", path)
			}
		}
	}
	for _, other := range s.taskIDs() {
		if s.depends(other, id) {
			p.Affected = append(p.Affected, other)
		}
	}
	return p.validate(s)
}

func (s *State) siblingUses(t *Task, tip string) bool {
	for _, sibling := range s.Tasks {
		if sibling.ID != t.ID && !sibling.Landed && sibling.Tip != "" && sibling.Parent == t.Parent && sibling.ParentTip == tip {
			return true
		}
	}
	return false
}

func (a *App) parentNumber(t *Task) (int, error) {
	var number int
	if err := a.db.QueryRow("SELECT number FROM checkpoints WHERE task=? AND commit_id=?", t.Parent, t.ParentTip).Scan(&number); err != nil {
		return 0, missing("task %d has no recorded parent checkpoint for %s. Inspect atc recover", t.ID, short(t.ParentTip))
	}
	return number, nil
}

// Two children can hold different revisions of a parent that was
// subsequently restacked. Updating either directly may conflict. A
// sibling's later revision on the previous history can be a clean
// intermediate step. Never introduce a new edge or go backwards.
func (a *App) selectIntermediate(s *State, t, parent *Task, label string, p *proposal) error {
	if t.Parent != parent.ID || t.Tip == "" || t.ParentTip == parent.Tip {
		return conflict("--via requires a checkpointed child already following an older revision of this parent")
	}
	cp, err := a.checkpoint(label)
	if err != nil {
		return err
	}
	n, err := a.parentNumber(t)
	if err != nil {
		return err
	}
	if cp.Task != parent.ID || cp.Base != s.Project.Base || cp.Number <= n || cp.Number >= parent.Number || !s.siblingUses(t, cp.Commit) {
		return conflict("--via must advance to an intermediate checkpoint of task %d already used by a sibling. Preview atc depends %d %d --preview for guidance", parent.ID, t.ID, parent.ID)
	}
	if err = a.repo.Verify(cp.Commit); err != nil {
		return missing("intermediate checkpoint unavailable: %v", err)
	}
	p.Via = fmt.Sprintf("%d.%d", cp.Task, cp.Number)
	p.CurrentParentTip = parent.Tip
	p.ParentTip = cp.Commit
	p.PinnedAncestors = cp.Members
	p.FollowUp = fmt.Sprintf("Intermediate restack through %s. The stack remains outdated. Review atc depends %d %d --preview again after this step", p.Via, t.ID, parent.ID)
	return nil
}
