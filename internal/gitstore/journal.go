package gitstore

import "errors"

// JournalCommit is one unpublished checkpoint. A replay also identifies
// the original contribution by its parent and tip.
type JournalCommit struct {
	Commit, Parent, Tree, Message string
	OldParent, Source             string
}

// VerifyJournalCommits checks the operation, message, ancestry and exact
// file contributions recorded in a prepared journal. Two different saves
// can have the same tree and parent. Reproduce the deterministic commits
// outside the retained store so that inspection leaves no new objects.
func (r *Repo) VerifyJournalCommits(commits []JournalCommit) error {
	if len(commits) == 0 {
		return nil
	}
	if err := r.checkStore(false); err != nil {
		return err
	}
	return r.withScratch(func(scratch *Repo) error {
		for _, c := range commits {
			tree, err := r.Tree(c.Commit)
			if err != nil || tree != c.Tree {
				return errors.New("recorded checkpoint tree differs from the retained commit")
			}
			var got string
			if c.OldParent != "" {
				got, err = scratch.replay(c.OldParent, c.Source, c.Parent, c.Message)
			} else {
				got, err = scratch.commit(c.Tree, c.Message, c.Parent)
			}
			if err != nil {
				return err
			}
			if got != c.Commit {
				return errors.New("recorded checkpoint does not reproduce the retained commit")
			}
		}
		return nil
	})
}
