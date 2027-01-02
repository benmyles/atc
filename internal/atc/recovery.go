package atc

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/restoreio"
	"github.com/benmyles/atc/internal/runner"
)

type reconciliation struct {
	DraftVersion  string                    `json:"draft_version"`
	DraftEntries  map[string]gitstore.Entry `json:"draft_entries,omitempty"`
	RetireOrigins map[string][]draftOrigin  `json:"retire_draft_origins,omitempty"`
	Head          string                    `json:"head"`
	HeadRef       string                    `json:"head_ref,omitempty"`
	Index         string                    `json:"index"`
	Tree          string                    `json:"tree"`
	Protected     map[string]string         `json:"protected"`
	Observed      map[string]gitstore.Entry `json:"observed"`
	Landed        []int                     `json:"landed,omitempty"`
}

// Reinspection never rolls back Git. A different committed base is accepted
// when there are no outstanding task tips, or when its entire tree is the
// inspected integration. Partial or unrelated upstream merges require review
// in a separate checkout. Never infer landing from a branch name.
func (a *App) planReconcile(s *State, o options, p *proposal) error {
	if err := o.count(0, 0); err != nil {
		return err
	}
	if err := p.validate(s); err != nil {
		return err
	}
	r := &reconciliation{Protected: map[string]string{}, Observed: map[string]gitstore.Entry{}}
	r.DraftVersion = s.draftVersion()
	var err error
	r.Head, r.HeadRef, err = a.liveHead()
	if err != nil {
		return err
	}
	if err = a.repo.CheckCheckout(r.Head); err != nil {
		return conflict("checkout requires inspection before reconciliation. %v", err)
	}
	r.Index, err = a.indexDigest(coordination)
	if err != nil {
		return err
	}
	r.Tree, err = a.repo.LiveTree(r.Head)
	if err != nil {
		return err
	}
	changes, err := a.repo.Changes()
	if err != nil {
		return err
	}
	busy := make(map[string]bool)
	unresolvedPointer := false
	if r.Head != s.Project.Base {
		if len(s.Drafts) > 0 {
			return conflict("base moved with outstanding drafts; preserve them and reconcile in a separate checkout")
		}
		if len(s.tips()) > 0 {
			tree, err := a.repo.Tree(s.Integration)
			if err != nil {
				return err
			}
			if tree != r.Tree {
				return conflict("new base is not the reviewed integration tree; preserve this checkout and reconcile divergent history separately")
			}
			for _, id := range s.taskIDs() {
				t := s.Tasks[id]
				if !t.Landed && t.Tip != "" {
					r.Landed = append(r.Landed, id)
				}
			}
		}
		r.Protected = changes
	} else {
		if len(s.Drafts) > 0 {
			drafts := slices.Sorted(maps.Keys(s.Drafts))
			if e := a.repo.CheckIndex(s.Project.Base, drafts); e != nil {
				return conflict("new staging overlaps a draft: %v", e)
			}
			r.DraftEntries = map[string]gitstore.Entry{}
		}
		remaining, err := a.liveChanges(s)
		if err != nil {
			return err
		}
		for _, d := range remaining {
			if s.Drafts[d.Path] != nil {
				if d.Error != "" {
					return conflict("cannot inspect draft %q during reconciliation. %s", d.Path, d.Error)
				}
				// liveChanges checks every draft against the retained rules.
				// The original name may have used the opposite LFS rule.
				r.DraftEntries[d.Path] = d.Current
				busy[d.Current.OID] = true
				busy[d.alternate] = true
				if d.pointer != nil && d.pointer.FitsOrdinaryFile() && len(s.DraftOrigins) != 0 {
					// A pointer can appear after release. Its Git blob ID
					// alone cannot rule out an ordinary draft source.
					oid, e := a.repo.PointerMoveOID(*d.pointer)
					if e != nil {
						unresolvedPointer = true
					} else {
						busy[oid] = true
					}
				}
				continue
			}
			if d.Expected == d.Current && d.Error == "" {
				continue
			}
			r.Protected[d.Path] = first(changes[d.Path], "external")
		}
		for path, xy := range changes {
			if !strings.HasPrefix(xy, " ") && xy != "??" {
				r.Protected[path] = xy
			}
		}
	}
	fault("reconcile-before-observation")
	paths := slices.Sorted(maps.Keys(r.Protected))
	view, err := a.repo.LiveView(paths)
	if err != nil {
		return err
	}
	for _, path := range paths {
		entry, e := view.LiveEntry(path)
		if e != nil {
			return e
		}
		if r.Protected[path] == "??" && entry.OID == "" {
			return conflict("untracked file %q disappeared during reconciliation. Inspect a fresh preview", path)
		}
		r.Observed[path] = entry
	}
	// Reconciliation protects unowned changes. A draft may still be the
	// other end of a move, so keep every matching or unresolved source.
	for path, d := range s.Drafts {
		busy[d.Observed.OID] = true
		busy[d.ObservedAlternate] = true
		for _, prior := range s.DraftOrigins[path] {
			busy[prior.OID] = true
		}
	}
	for path, origins := range s.DraftOrigins {
		if unresolvedPointer || s.Drafts[path] != nil || slices.ContainsFunc(origins, func(v draftOrigin) bool { return busy[v.OID] }) {
			continue
		}
		if r.RetireOrigins == nil {
			r.RetireOrigins = map[string][]draftOrigin{}
		}
		r.RetireOrigins[path] = origins
	}
	p.Reconcile = r
	return nil
}
func (a *App) checkReconcile(s *State, p *proposal) error {
	copy := *p
	if err := a.planReconcile(s, options{}, &copy); err != nil {
		return err
	}
	if digest(copy) != digest(p) {
		return conflict("base, index or protected changes moved during reconciliation")
	}
	return nil
}

// Reconciliation may retire a source only while the remaining drafts
// still rule out a move. A late save does not change their SQLite rows.
// Bracket the final content inspection with metadata checks, including
// any rule that could change the meaning of a pointer-shaped file.
func (a *App) reconcileDraftVersions(p *proposal) (map[string]string, error) {
	if p.Action != "reconcile" || len(p.Reconcile.RetireOrigins) == 0 || len(p.Reconcile.DraftEntries) == 0 {
		return nil, nil
	}
	v, err := a.repo.DraftVersions(slices.Sorted(maps.Keys(p.Reconcile.DraftEntries)))
	if err != nil {
		return nil, conflict("cannot inspect draft versions during reconciliation. %v", err)
	}
	return v, nil
}

func (a *App) buildReconcile(s *State, it *intent) error {
	rec := it.Plan.Reconcile
	it.Integration = s.Integration
	if rec.Head != s.Project.Base {
		if err := a.repo.Import(a.repo.Root, rec.Head); err != nil {
			return err
		}
		it.Integration = rec.Head
	}
	return a.repo.Verify(it.Integration)
}
func (a *App) applyReconcile(s *State, p *proposal) {
	rec := p.Reconcile
	if rec.Head != s.Project.Base {
		for _, t := range s.Tasks {
			if t.Tip != "" {
				t.Landed = true
				t.Done = true
			} else {
				t.Parent = 0
				t.ParentTip = rec.Head
			}
		}
		s.Sessions = map[string]*Session{}
	}
	s.Project.Base = rec.Head
	s.Project.HeadRef = rec.HeadRef
	s.Project.Index = rec.Index
	s.Project.Preexisting = rec.Protected
	s.Project.Original = rec.Observed
	for path := range rec.RetireOrigins {
		delete(s.DraftOrigins, path)
	}
}

func (a *App) recover(o options) (M, error) {
	if err := o.count(0, 0); err != nil {
		return nil, err
	}
	if o.has("preview") && o.has("apply") {
		return nil, bad("choose --preview or --apply")
	}
	l, err := a.historyLock()
	if err != nil {
		return nil, err
	}
	defer l.close()
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	if s.Pending == "" {
		return a.audit(s, o)
	}
	var action, worker, phase, raw string
	if err = a.db.QueryRow("SELECT action,worker,phase,intent FROM operations WHERE id=?", s.Pending).Scan(&action, &worker, &phase, &raw); err == sql.ErrNoRows {
		return nil, conflict("missing operation journal for %s. Preserve the checkout and inspect the private state", s.Pending)
	} else if err != nil {
		return nil, err
	}
	if action == "export" || action == "publish" {
		return a.recoverDelivery(s, o, action, phase, raw)
	}
	var it intent
	if json.Unmarshal([]byte(raw), &it) != nil || !it.validJournal(s, action, worker, phase) {
		return nil, conflict("inconsistent operation journal for %s. Preserve the checkout and private state. Inspect a verified backup before deciding how to recover", s.Pending)
	}
	decision := "finish pinned generation"
	reason := ""
	p := it.Plan
	var writing bool
	if p.Action == "restore" {
		writing, err = restoreio.Uncommitted(a.repo, digest(it.ID))
		if err != nil {
			return nil, conflict("cannot verify the restore journal. %v", err)
		}
		if writing && phase != "writing" {
			return nil, conflict("restore journal shows live writes before the recorded writing phase")
		}
	}
	switch phase {
	case "intent":
		decision = "abandon incomplete candidate"
	case "pinned", "writing":
		if err = p.validateAt(s, writing); err != nil {
			reason = err.Error()
		}
		if e := a.verifyHistory(s, it.preparedPins()...); e != nil {
			reason = e.Error()
		} else if e := a.verifyJournalObjects(s, &it); e != nil {
			return nil, e
		}
		if p.Action == "restack" {
			if e := a.verifyBranch(s, &it); e != nil {
				reason = e.Error()
			}
		}
		if p.Action == "restore" {
			if writing {
				complete, e := restoreio.Inspect(a.repo, digest(it.ID), p.restoreChanges())
				if e != nil {
					return nil, conflict("interrupted restore needs inspection. %v", e)
				}
				if e = a.repo.CheckRestoreTracking(p.Proposed, complete); e != nil {
					return nil, conflict("interrupted restore needs inspection. %v", e)
				}
			} else if e := a.checkUnwrittenRestore(&p); e != nil {
				reason = e.Error()
			}
		}
		if p.Action == "checkpoint" {
			reviewed := p.reviewedPaths()
			if e := a.repo.CheckPaths(reviewed); e != nil {
				reason = e.Error()
			}
			if e := a.repo.CheckIndex(p.Base, reviewed); e != nil {
				reason = e.Error()
			}
			if e := a.unselectedMoves(s, &p); e != nil {
				reason = e.Error()
			}
			for _, path := range reviewed {
				f, e := a.repo.Capture(path)
				wanted := p.reviewedEntry(path)
				if e != nil || versionOf(f) != versionOf(wanted) || f.Identity != wanted.Identity {
					reason = fmt.Sprintf("live draft changed at %q", path)
					break
				}
			}
		}
		if p.Action != "reconcile" {
			if err = a.checkBase(s); err != nil {
				reason = err.Error()
			}
		} else if err = a.checkReconcile(s, &p); err != nil {
			reason = err.Error()
		}
		if reason != "" {
			if p.Action == "restore" {
				if pending, e := restoreio.Uncommitted(a.repo, digest(it.ID)); e != nil || writing || pending {
					return nil, conflict("interrupted live write needs manual reconciliation: %s", reason)
				}
			}
			decision = "abandon stale candidate"
		} else if p.Action == "restore" {
			decision = "resume checked restore and finish pinned generation"
		}
	default:
		return nil, conflict("ambiguous operation phase %q; inspect the private journal", phase)
	}
	review := M{"operation": s.Pending, "phase": phase, "decision": decision, "reason": reason, "proposal": it.Plan, "commit": it.NewTip, "integration": it.Integration}
	if it.Checkpoint != nil {
		review["checkpoint"] = it.Checkpoint
	}
	if p.Action == "restack" {
		review["checkpoints"] = it.Restacked
	}
	key := digest(review)
	if !o.has("apply") {
		return M{"plan": key, "review": review}, nil
	}
	if key != o.get("apply") {
		return nil, conflict("recovery plan changed. Run atc recover --preview --json and review the current decision before applying")
	}
	if decision == "abandon incomplete candidate" || decision == "abandon stale candidate" {
		if err = a.abort(s.Pending, nil); err != nil {
			return nil, err
		}
		result := M{"aborted": s.Pending, "preserved": "all live files"}
		if p.Action == "checkpoint" {
			result["guidance"] = fmt.Sprintf("Checkpoint request retired. Inspect atc --as %s status --mine and atc --as %s diff --mine. Review a fresh preview before using a new request ID.", p.Worker, p.Worker)
		}
		return result, nil
	}
	return a.commitIntent(&it, true)
}

// Identify the work a recovery would wake without exposing command text
// or environment values. The input digest also covers the full recipe.
type recoveryJob struct {
	ID               int64  `json:"id"`
	Status           string `json:"status"`
	Attempt          int    `json:"attempt"`
	Commit           string `json:"commit"`
	Profile          string `json:"profile"`
	InputDigest      string `json:"input_digest"`
	Dispatched       bool   `json:"dispatched"`
	CanResume        bool   `json:"can_resume"`
	NeedsEnvironment bool   `json:"requires_environment,omitempty"`
}

func (a *App) recoveryJobs() ([]recoveryJob, error) {
	rows, err := a.db.Query("SELECT id,status,attempts,input,result IS NOT NULL FROM jobs WHERE status IN ('queued','running','canceling') ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []recoveryJob{}
	toCheck := map[int]runner.Recipe{}
	for rows.Next() {
		var job recoveryJob
		var raw string
		if err = rows.Scan(&job.ID, &job.Status, &job.Attempt, &raw, &job.Dispatched); err != nil {
			return nil, err
		}
		var in Input
		if err = json.Unmarshal([]byte(raw), &in); err != nil {
			return nil, err
		}
		job.Commit, job.Profile, job.InputDigest = in.Commit, in.Recipe.Profile, digest(raw)
		j := execution{Input: in, Attempt: job.Attempt}
		if job.Status == "queued" || job.Status == "running" && j.canReopen(job.Dispatched) {
			toCheck[len(jobs)] = in.Recipe
		}
		jobs = append(jobs, job)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// Inspect tools only after closing the database cursor. No
	// environment values are persisted or included in the review.
	for i, recipe := range toCheck {
		jobs[i].CanResume = recipe.Validate() == nil
		jobs[i].NeedsEnvironment = !jobs[i].CanResume
	}
	return jobs, nil
}

func (a *App) audit(s *State, o options) (M, error) {
	if _, err := a.exportRows("", 0); err != nil {
		return nil, err
	}
	if err := a.verifyReceiptRows(); err != nil {
		return nil, err
	}
	if err := a.verifyCheckpointRows(s, true); err != nil {
		return nil, err
	}
	rows, err := a.db.Query(`SELECT base FROM generations UNION SELECT integration FROM generations
        UNION SELECT commit_id FROM checkpoints UNION SELECT json_extract(input,'$.commit') FROM jobs
        UNION SELECT json_extract(data,'$.commit') FROM exports`)
	if err != nil {
		return nil, err
	}
	refs := map[string]bool{}
	for rows.Next() {
		var oid string
		if err = rows.Scan(&oid); err != nil {
			rows.Close()
			return nil, err
		}
		refs[oid] = true
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	broken, err := a.repo.AuditPins(slices.Sorted(maps.Keys(refs)))
	if err != nil {
		return nil, err
	}
	var incomplete []string
	rows, err = a.db.Query("SELECT id FROM operations WHERE action='restore' AND phase='done' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		pending, e := restoreio.Pending(a.repo, digest(id))
		if e != nil {
			return nil, e
		}
		if pending {
			incomplete = append(incomplete, id)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	jobs, err := a.recoveryJobs()
	if err != nil {
		return nil, err
	}
	resumable := 0
	var retained []int64
	for _, job := range jobs {
		if job.CanResume {
			resumable++
		}
		if job.NeedsEnvironment {
			retained = append(retained, job.ID)
		}
	}
	describeQueue := func(m M) {
		if len(retained) > 0 {
			m["requires_environment"] = retained
			m["guidance"] = "Some jobs require a different runtime. Use atc run in the submitting environment and atc jobs to inspect remaining requests."
		}
	}
	review := M{"identity": s.Project.Identity, "base": s.Project.Base, "integration": s.Integration,
		"generation": s.Generation, "retained": len(refs), "retained_digest": digest(slices.Sorted(maps.Keys(refs))),
		"repair_pins": broken, "resume_jobs": resumable, "jobs": jobs}
	describeQueue(review)
	review["finish_restores"] = incomplete
	key := digest(review)
	if !o.has("apply") {
		m := M{"plan": key, "review": review}
		if len(broken) > 0 {
			return m, missing("missing retained revisions; restore absent objects from backup before approving pin repairs")
		}
		if err = a.repo.Fsck(); err != nil {
			return m, missing("private objects need repair: %v", err)
		}
		return m, nil
	}
	if o.get("apply") != key {
		return nil, conflict("recovery plan changed. Run atc recover --preview --json and review the current audit before applying")
	}
	for _, oid := range broken {
		// Pin is create-only. Existing mismatched refs remain a hard stop.
		if err = a.repo.Pin(oid); err != nil {
			return nil, missing("cannot repair %s; restore private objects from backup: %v", oid, err)
		}
	}
	for _, id := range incomplete {
		if err = restoreio.Finish(a.repo, digest(id)); err != nil {
			return nil, err
		}
	}
	if err = a.repo.Fsck(); err != nil {
		return nil, err
	}
	if len(jobs) > 0 {
		current, e := a.recoveryJobs()
		if e != nil {
			return nil, e
		}
		if !slices.Equal(current, jobs) {
			return nil, conflict("pending jobs changed during recovery. Inspect atc jobs and review a fresh recovery plan")
		}
		if err = a.wake(); err != nil {
			return nil, err
		}
	}
	result := M{"restored_pins": broken, "resumed_jobs": resumable, "finished_restores": incomplete}
	describeQueue(result)
	return result, nil
}

// Operations that affect another store use a separate review protocol.
func (a *App) finishDelivery(id string, task int, action string, result M, export *exportRecord) error {
	// The external write has already been confirmed. Recording it is
	// required even if the initiating session has stopped. This closes
	// the exact pending operation only and grants no further authority.
	journal := *a
	journal.session = ""
	err := journal.change(func(tx *sql.Tx, s *State) error {
		if s.Pending != id {
			return conflict("delivery reservation changed")
		}
		if export != nil {
			if _, err := tx.Exec("INSERT INTO exports VALUES(?,?,?,?)", export.Data.PlanID, export.Task, export.Tip, encode(export.Data)); err != nil {
				return err
			}
		}
		if err := a.record(tx, action, task, id); err != nil {
			return err
		}
		return endOperation(tx, s, id, "done", result)
	})
	if err != nil {
		return confirmedDeliveryError(action, id, err)
	}
	return nil
}

func confirmedDeliveryError(action, id string, cause error) error {
	return fmt.Errorf("operation %s reached the %s target confirmed by Git. The local record is uncertain, so do not retry. Inspect atc recover --preview and the destination. %w", id, action, cause)
}
