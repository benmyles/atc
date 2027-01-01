package gitstore

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

// BranchReplay replaces only the given existing tips, parent before
// child. Each old parent is the one recorded by the child checkpoint.
type BranchReplay struct {
	Base, Integration string
	Members           map[int]string
	Steps             []BranchStep
}
type BranchStep struct {
	Task, Parent       int
	OldParent, Message string
}
type BranchResult struct {
	Commits, Trees map[int]string
	Integration    string
}

// PreviewBranch returns tree IDs only. Temporary commits use a preview
// message, so their object IDs cannot serve as durable checkpoints.
func (r *Repo) PreviewBranch(p BranchReplay) (map[int]string, error) {
	if err := r.checkStore(false); err != nil {
		return nil, err
	}
	var trees map[int]string
	err := r.withScratch(func(g *Repo) error {
		result, err := g.buildBranch(p)
		trees = result.Trees
		return err
	})
	return trees, err
}

// BuildBranch repeats the same replay and projection checks in the
// retained store. The caller pins the results before publication.
func (r *Repo) BuildBranch(p BranchReplay) (BranchResult, error) {
	if err := r.checkStore(false); err != nil {
		return BranchResult{}, err
	}
	return r.buildBranch(p)
}

func (r *Repo) buildBranch(p BranchReplay) (BranchResult, error) {
	if len(p.Steps) == 0 {
		return BranchResult{}, errors.New("empty branch replay")
	}
	pending := make(map[int]bool, len(p.Steps))
	for _, step := range p.Steps {
		if step.Task == step.Parent || pending[step.Task] || p.Members[step.Task] == "" || p.Members[step.Parent] == "" {
			return BranchResult{}, errors.New("inconsistent branch replay membership")
		}
		pending[step.Task] = true
	}
	tips := maps.Clone(p.Members)
	result := BranchResult{Commits: map[int]string{}, Trees: map[int]string{}}
	for _, step := range p.Steps {
		if pending[step.Parent] {
			return BranchResult{}, errors.New("replay the parent before its children")
		}
		oid, err := r.replay(step.OldParent, tips[step.Task], tips[step.Parent], step.Message)
		if err != nil {
			return BranchResult{}, fmt.Errorf("restack task %d: %w", step.Task, err)
		}
		tree, err := r.Tree(oid)
		if err != nil {
			return BranchResult{}, err
		}
		result.Trees[step.Task] = tree
		result.Commits[step.Task] = oid
		tips[step.Task] = oid
		delete(pending, step.Task)
	}
	integration, err := r.compose(p.Base, orderedTips(tips))
	if err != nil {
		return BranchResult{}, err
	}
	paths, err := r.DiffPaths(p.Integration, integration)
	if err != nil {
		return BranchResult{}, err
	}
	if len(paths) > 0 {
		return BranchResult{}, fmt.Errorf("%w: branch replay would change %q", ErrConflict, paths[0])
	}
	result.Integration = integration
	return result, nil
}

func orderedTips(tips map[int]string) []string {
	ordered := make([]string, 0, len(tips))
	for _, id := range slices.Sorted(maps.Keys(tips)) {
		ordered = append(ordered, tips[id])
	}
	return ordered
}

// VerifyComposition reproduces a prepared generation without retaining
// any objects. Equal trees alone cannot identify a restacked history.
func (r *Repo) VerifyComposition(base string, members map[int]string, want string) error {
	if err := r.checkStore(false); err != nil {
		return err
	}
	return r.withScratch(func(scratch *Repo) error {
		got, err := scratch.compose(base, orderedTips(members))
		if err != nil {
			return err
		}
		if got != want {
			return errors.New("integration does not match the recorded task tips")
		}
		return nil
	})
}
