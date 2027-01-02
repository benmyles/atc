package atc

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/benmyles/atc/internal/delivery"
)

type exportRecord struct {
	Task int               `json:"task"`
	Tip  string            `json:"tip"`
	Data delivery.Exported `json:"data"`
}
type deliveryIntent struct {
	Task       int                   `json:"task"`
	Tip        string                `json:"tip"`
	Generation int64                 `json:"generation"`
	Index      string                `json:"index"`
	Export     *delivery.ExportPlan  `json:"export,omitempty"`
	Record     *exportRecord         `json:"record,omitempty"`
	Publish    *delivery.PublishPlan `json:"publish,omitempty"`
	Evidence   []int64               `json:"evidence,omitempty"`
}

// Check the two permanent records together. An intact worktree or a
// passing receipt for another destination cannot identify this approval.
const completedExports = `WITH approved AS MATERIALIZED (
	SELECT id, intent, result,
		CASE WHEN json_valid(intent) THEN json_extract(intent,'$.export.id') END AS plan,
		CASE WHEN json_valid(intent) THEN json_extract(intent,'$.task') END AS task
	FROM operations WHERE action='export' AND phase='done'
)
SELECT coalesce(e.id,''),coalesce(e.task,0),coalesce(e.tip,''),e.data,coalesce(o.id,''),o.intent,o.result
FROM approved o FULL OUTER JOIN exports e ON o.plan=e.id `

func (a *App) lookupExport(id string, task int) (delivery.Exported, int, string, error) {
	if id == "" && task == 0 {
		return delivery.Exported{}, 0, "", missing("no matching approved export")
	}
	r, err := a.exportRows(id, task)
	if err == nil && r.Task == 0 {
		if task != 0 {
			err = missing("task %[1]d has no approved export. Review atc export --task %[1]d --preview first", task)
		} else {
			err = missing("no matching approved export. For --export use the full top-level export value from a completed local export. Task numbers go with --task")
		}
	}
	return r.Data, r.Task, r.Tip, err
}

// With no filter this is a read-only audit. Diagnose either missing
// side, including a lost newest export that would expose an older one.
// Historical rows need no live checkout or remote access.
func (a *App) exportRows(id string, task int) (exportRecord, error) {
	q := completedExports
	var args []any
	if id != "" {
		q += "WHERE e.id=?1 OR o.plan=?1 "
		args = []any{id}
	} else if task != 0 {
		q += "WHERE e.task=?1 OR o.task=?1 "
		args = []any{task}
	}
	rows, err := a.db.Query(q+"ORDER BY e.rowid", args...)
	if err != nil {
		return exportRecord{}, err
	}
	defer rows.Close()
	var last exportRecord
	seen := map[string]bool{}
	for rows.Next() {
		var key, op string
		var data, intent, result []byte
		var record exportRecord
		if err = rows.Scan(&key, &record.Task, &record.Tip, &data, &op, &intent, &result); err != nil {
			return exportRecord{}, err
		}
		var approved deliveryIntent
		var saved struct {
			Operation string            `json:"operation"`
			Export    string            `json:"export"`
			Candidate delivery.Exported `json:"candidate"`
		}
		if key == "" || op == "" || seen[key] || json.Unmarshal(data, &record.Data) != nil ||
			json.Unmarshal(intent, &approved) != nil || json.Unmarshal(result, &saved) != nil ||
			saved.Operation != op || saved.Export != key || record.Data.PlanID != key ||
			encode(saved.Candidate) != encode(record.Data) || !record.matchesApproval(approved) {
			return exportRecord{}, inconsistent("export disagrees with its approved operation")
		}
		seen[key] = true
		last = record
	}
	return last, rows.Err()
}

func (rec exportRecord) matchesApproval(it deliveryIntent) bool {
	p := it.Export
	if p == nil || !p.Valid() || it.Publish != nil || it.Record != nil || it.Task != rec.Task || it.Tip != rec.Tip {
		return false
	}
	step := p.Steps[len(p.Steps)-1]
	ex := rec.Data
	return step.Task == rec.Task && step.Tip == rec.Tip && p.ID == ex.PlanID && p.Root == ex.Root &&
		p.RootIdentity == ex.RootIdentity && p.StoreIdentity == ex.StoreIdentity && p.Destination == ex.Destination &&
		p.HeadRef == ex.HeadRef && p.Branch == ex.Branch && p.Base == ex.Base && p.Changes[len(p.Changes)-1].Tree == ex.Tree &&
		len(ex.Commits) == len(p.Steps) && ex.Commits[len(ex.Commits)-1] == ex.Commit && ex.Commit != ""
}

func exportProfiles(s *State, id int) []string {
	var profiles []string
	for _, i := range s.ancestors(id) {
		for _, name := range s.Tasks[i].Checks {
			if !slices.Contains(profiles, name) {
				profiles = append(profiles, name)
			}
		}
	}
	return profiles
}
func latestExportCheck(q query, export, profile string) (Receipt, error) {
	if err := checkActiveEvidence(q); err != nil {
		return Receipt{}, err
	}
	return scanJobEvidence(q.QueryRow(jobEvidence+`WHERE j.status='finished' AND json_extract(j.input,'$.export')=?
		AND json_extract(j.input,'$.recipe.profile')=? ORDER BY j.id DESC LIMIT 1`, export, profile))
}
func exportCheckCommand(name, id string) string {
	return fmt.Sprintf("atc check %s --export %s --wait", name, id)
}
func (a *App) approvedChecks(s *State, id int, ex delivery.Exported) ([]int64, error) {
	var ids []int64
	for _, name := range exportProfiles(s, id) {
		r, err := latestExportCheck(a.db, ex.PlanID, name)
		if err == sql.ErrNoRows {
			return nil, missing("verify the exact export with %s", exportCheckCommand(name, ex.PlanID))
		}
		if err != nil {
			return nil, err
		}
		if r.Input.Selector != "export" || r.Input.Task != id || r.Input.Commit != ex.Commit || r.Input.Tree != ex.Tree {
			return nil, inconsistent(fmt.Sprintf("request %d disagrees with the approved export", r.Request))
		}
		recheck := exportCheckCommand(name, ex.PlanID)
		if r.Input.Final {
			recheck += " --final"
		}
		if reason := a.applicable(s, r); reason != "" {
			return nil, missing("export check %s no longer applies. %s. Inspect atc receipt %d before rerunning %s", name, display(reason), r.Request, recheck)
		}
		if !r.passed() {
			outcome := r.Result.Outcome
			if !r.Result.Valid {
				outcome += " with unverified inputs"
			}
			inspect := fmt.Sprintf("atc receipt %d", r.Request)
			if r.Result.Log != "" {
				inspect += fmt.Sprintf(" and atc logs %d", r.Request)
			}
			return nil, missing("export check %s %s. Inspect %s before rerunning %s", name, display(outcome), inspect, recheck)
		}
		ids = append(ids, r.Job)
	}
	return ids, nil
}

func (plan deliveryIntent) verify(s *State) error {
	if s.Generation != plan.Generation || s.Tasks[plan.Task] == nil || s.Tasks[plan.Task].Tip != plan.Tip || s.Project.Index != plan.Index {
		return conflict("approved delivery has moved")
	}
	for _, x := range s.ancestors(plan.Task) {
		if b := s.blocker(s.Tasks[x]); b != "" {
			return conflict("%s", b)
		}
		if s.dirty(x) || s.editing(x) {
			return conflict("release claims and resolve drafts on task %[1]d before delivery. Review atc diff --task %[1]d --live and atc explain %[1]d", x)
		}
	}
	return nil
}

// The history lock protects tips. Worker sessions, blocking questions,
// runtime inputs and already admitted checks can still change while Git
// is inspecting a remote or running hooks. Recheck before each mutation.
func (a *App) checkDelivery(op string, plan deliveryIntent) error {
	s, err := a.load()
	if err != nil {
		return err
	}
	if s.Pending != op {
		return conflict("delivery reservation changed")
	}
	if err = plan.verify(s); err != nil {
		return err
	}
	if err = a.checkIdentity(); err != nil {
		return err
	}
	if err = a.checkBase(s); err != nil {
		return err
	}
	if err = a.verifyHistory(s); err != nil {
		return err
	}
	if plan.Publish != nil {
		// reserve added exactly one epoch and marked this operation
		// pending. Project away just that transition on a private copy.
		// All other epoch changes continue to invalidate a final.
		before := *s
		before.Pending = ""
		before.Epoch--
		ids, e := a.approvedChecks(&before, plan.Task, plan.Record.Data)
		if e != nil {
			return e
		}
		if !slices.Equal(ids, plan.Evidence) {
			return conflict("export check receipts changed. Review a new publication plan")
		}
	}
	// Re-read the exact job IDs and coordination snapshot together
	// after the filesystem checks. No Git work inside this transaction.
	return a.tx(func(tx *sql.Tx) error {
		latest, e := a.read(tx)
		if e != nil {
			return e
		}
		if latest.Pending != op {
			return conflict("delivery reservation changed")
		}
		if e = plan.verify(latest); e != nil {
			return e
		}
		if plan.Publish == nil {
			return nil
		}
		if latest.Epoch != s.Epoch {
			return conflict("coordination changed during the publication check. Preview again")
		}
		for i, name := range exportProfiles(latest, plan.Task) {
			check, e := latestExportCheck(tx, plan.Record.Data.PlanID, name)
			if e != nil && e != sql.ErrNoRows {
				return e
			}
			if i >= len(plan.Evidence) || check.Job != plan.Evidence[i] || !check.passed() {
				return conflict("export check receipts changed. Review a new publication plan")
			}
		}
		return nil
	})
}
func (a *App) deliver(o options) (M, error) {
	if err := o.approval(); err != nil {
		return nil, err
	}
	if err := o.count(0, 0); err != nil {
		return nil, err
	}
	if o.cmd == "export" && !o.has("task") {
		return nil, bad("export requires --task ID. Start with atc export --task ID --preview")
	}
	if o.cmd == "publish" && o.has("task") == o.has("export") {
		return nil, bad("publish requires either --task ID for the latest approved export of a task or --export ID for one specific export")
	}
	lock, err := a.historyLock()
	if err != nil {
		return nil, err
	}
	defer lock.close()
	if o.has("apply") {
		if m, e := a.previous(o.get("request-id"), o); m != nil || e != nil {
			return m, e
		}
	}
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	if err = s.blocked(); err != nil {
		return nil, err
	}
	if err = a.checkBase(s); err != nil {
		return nil, err
	}
	id := 0
	if o.has("task") {
		id, err = o.num("task")
		if err != nil {
			return nil, err
		}
		if _, err = s.task(id); err != nil {
			return nil, err
		}
	}
	plan := deliveryIntent{Generation: s.Generation, Index: s.Project.Index}
	if o.cmd == "publish" {
		ex, task, tip, e := a.lookupExport(o.get("export"), id)
		if e != nil {
			return nil, e
		}
		id = task
		plan.Record = &exportRecord{Task: id, Tip: tip, Data: ex}
	}
	t, err := s.task(id)
	if err != nil {
		return nil, err
	}
	if t.Tip == "" {
		return nil, missing("task %[1]d has no checkpoint. Review atc diff --task %[1]d --live and coordinate a checkpoint with its owner", id)
	}
	plan.Task = id
	plan.Tip = t.Tip
	if err = plan.verify(s); err != nil {
		return nil, err
	}
	if o.cmd == "export" {
		dest := first(o.get("dest"), fmt.Sprintf("%s-atc-%d", a.repo.Root, id))
		if !filepath.IsAbs(dest) || within(a.dir, dest) {
			return nil, bad("choose a new absolute --dest path outside checkouts, Git stores and private state")
		}
		spec := delivery.ExportSpec{Root: a.repo.Root, Store: a.repo.Store, Base: s.Project.Base, Destination: dest, Branch: first(o.get("branch"), fmt.Sprintf("review/atc-%d", id))}
		for _, x := range s.ancestors(id) {
			task := s.Tasks[x]
			if err = a.repo.Verify(task.Tip); err != nil {
				return nil, err
			}
			spec.Steps = append(spec.Steps, delivery.Step{Task: x, Tip: task.Tip, Message: task.Name})
		}
		preview, e := delivery.PreviewExport(spec)
		if e != nil {
			return nil, conflict("export refused: %v", e)
		}
		plan.Export = &preview
		var prior int
		if e = a.db.QueryRow("SELECT count(*) FROM exports WHERE id=?", preview.ID).Scan(&prior); e != nil {
			return nil, e
		}
		if prior != 0 {
			return nil, conflict("this export plan was already recorded; choose a fresh destination and branch")
		}
	} else {
		ex := plan.Record.Data
		if plan.Record.Tip != t.Tip || ex.Base != s.Project.Base {
			return nil, conflict("task or base changed since export. Inspect atc review --task %d and preview a new export with unused --dest and --branch values", id)
		}
		if plan.Evidence, err = a.approvedChecks(s, id, ex); err != nil {
			return nil, err
		}
		preview, e := delivery.PreviewPublish(ex, first(o.get("remote"), "origin"), first(o.get("branch"), ex.Branch))
		if e != nil {
			return nil, conflict("publication refused: %v", e)
		}
		plan.Publish = &preview
	}
	key := digest(plan)
	if o.has("preview") {
		return M{"plan": key, "review": plan}, nil
	}
	if o.get("apply") != key {
		return nil, conflict("%s approval does not match. Review --preview again with the same options and use its top-level plan for --apply", o.cmd)
	}
	op := first(o.get("request-id"), uuid())
	if err = a.reserve(o, s, op, plan, nil, plan.verify); err != nil {
		return nil, err
	}
	check := func() error { return a.checkDelivery(op, plan) }
	fault("delivery-intent")
	if plan.Export != nil {
		exported, e := delivery.ExportChecked(plan.Export.ExportSpec, plan.Export.ID, check)
		if e != nil {
			if errors.Is(e, delivery.ErrExportUncertain) {
				return nil, conflict("inspect the export destination and atc recover --preview before proceeding. %v", e)
			}
			return nil, a.discardPreparation(op, conflict("export stopped. %v. Inspect the destination for partial work", e))
		}
		fault("export-created")
		return a.recordExport(s, op, plan, exported)
	}
	if err = a.phase(op, "publishing", plan); err != nil {
		return nil, pendingOperationError(op, false, err)
	}
	fault("publish-before")
	pub, err := delivery.PublishChecked(plan.Record.Data, plan.Publish.Remote, plan.Publish.Branch, plan.Publish.ID, check)
	if err != nil {
		if errors.Is(err, delivery.ErrPublishUncertain) {
			return nil, conflict("unconfirmed publication. Inspect the remote and atc recover --preview before proceeding. %v", err)
		}
		return nil, a.discardPreparation(op, conflict("publication stopped. %v", err))
	}
	fault("publish-after")
	m := M{"operation": op, "published": pub}
	return m, a.finishDelivery(op, id, o.cmd, m, nil)
}
func (a *App) recordExport(s *State, op string, plan deliveryIntent, ex delivery.Exported) (M, error) {
	m := M{"operation": op, "export": ex.PlanID, "candidate": ex, "requires_verification": true}
	if err := delivery.PinExport(ex, a.repo.Store); err != nil {
		return m, confirmedDeliveryError("export", op, fmt.Errorf("retained import interrupted: %w", err))
	}
	var commands []string
	for _, name := range exportProfiles(s, plan.Task) {
		commands = append(commands, exportCheckCommand(name, ex.PlanID))
	}
	m["check_commands"] = commands
	record := &exportRecord{Data: ex, Task: plan.Task, Tip: plan.Tip}
	err := a.finishDelivery(op, plan.Task, "export", m, record)
	if err != nil {
		delete(m, "check_commands")
	}
	return m, err
}

// A task blocker can change after a successful external write. Check the
// durable association with the reviewed work, independent of eligibility
// for a new operation. Never turn a broken journal into a retirement plan.
func (a *App) validDeliveryJournal(s *State, it deliveryIntent, action, phase string) bool {
	if s.Generation != it.Generation || it.Index != s.Project.Index || it.Tip == "" ||
		s.Tasks[it.Task] == nil || s.Tasks[it.Task].Tip != it.Tip {
		return false
	}
	if action == "export" {
		p := it.Export
		if phase != "intent" || it.Publish != nil || it.Record != nil || p == nil || !p.Valid() ||
			p.Base != s.Project.Base || p.RootIdentity != s.Project.Identity || p.Store != a.repo.Store {
			return false
		}
		stack := s.ancestors(it.Task)
		if len(stack) != len(p.Steps) {
			return false
		}
		for i, id := range stack {
			if p.Steps[i].Task != id || p.Steps[i].Tip != s.Tasks[id].Tip {
				return false
			}
		}
		return true
	}
	rec := it.Record
	if action != "publish" || phase != "intent" && phase != "publishing" || it.Export != nil ||
		rec == nil || rec.Task != it.Task || rec.Tip != it.Tip || it.Publish == nil ||
		!it.Publish.Identifies(rec.Data) || rec.Data.PlanID == "" {
		return false
	}
	ex, task, tip, err := a.lookupExport(rec.Data.PlanID, 0)
	return err == nil && task == it.Task && tip == it.Tip && encode(ex) == encode(rec.Data)
}

func (a *App) recoverDelivery(s *State, o options, action, phase, raw string) (M, error) {
	var it deliveryIntent
	if json.Unmarshal([]byte(raw), &it) != nil || !a.validDeliveryJournal(s, it, action, phase) {
		return nil, conflict("inconsistent delivery journal for %s. Preserve the saved operation and inspect the destination before proceeding", s.Pending)
	}
	review := M{"operation": s.Pending, "phase": phase, "intent": it}
	var ex delivery.Exported
	decision := "retire intent without retry"
	if action == "export" {
		var err error
		ex, err = delivery.InspectPlannedExport(*it.Export)
		if err == nil {
			decision = "adopt separately verified ordinary branch"
			review["observed"] = ex
		} else {
			review["unconfirmed"] = err.Error()
		}
	} else if phase == "publishing" {
		result, tip, err := delivery.ObservePublication(it.Record.Data, *it.Publish)
		if err != nil {
			return nil, conflict("cannot confirm target: %v; no retry", err)
		}
		review["observed"] = result
		review["observed_tip"] = tip
		if result == "applied" {
			decision = "record observed target; no additional remote operation"
		}
	}
	review["decision"] = decision
	key := digest(review)
	if !o.has("apply") {
		return M{"plan": key, "review": review}, nil
	}
	if o.get("apply") != key {
		return nil, conflict("delivery recovery evidence changed")
	}
	if decision == "retire intent without retry" {
		if err := a.abort(s.Pending, nil); err != nil {
			return nil, err
		}
		return M{"retired": s.Pending, "review": review}, nil
	}
	if action == "export" {
		return a.recordExport(s, s.Pending, it, ex)
	}
	m := M{"operation": s.Pending, "observed": it.Publish.Commit, "recovered": true}
	return m, a.finishDelivery(s.Pending, it.Task, action, m, nil)
}
