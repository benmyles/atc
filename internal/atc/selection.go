package atc

import (
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/delivery"
	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/runner"
)

// Input freezes the selected revision, base and members for one execution.
type Input struct {
	Selector    string         `json:"selector"`
	Task        int            `json:"task,omitempty"`
	Historical  string         `json:"checkpoint,omitempty"`
	Export      string         `json:"export,omitempty"`
	Base        string         `json:"base"`
	Generation  int64          `json:"generation"`
	Commit      string         `json:"commit"`
	Tree        string         `json:"tree"`
	Members     map[int]string `json:"members"`
	Recipe      runner.Recipe  `json:"recipe"`
	Final       bool           `json:"final"`
	Epoch       int64          `json:"epoch,omitempty"`
	Fingerprint string         `json:"fingerprint,omitempty"`
	Sequence    int64          `json:"sequence,omitempty"`
}
type Receipt struct {
	Request   int64         `json:"request"`
	Job       int64         `json:"job"`
	Worker    string        `json:"worker"`
	Submitted int64         `json:"submitted"`
	Started   int64         `json:"started"`
	Finished  int64         `json:"finished"`
	Attempt   int           `json:"attempt"`
	Input     Input         `json:"input"`
	Result    runner.Result `json:"result"`
	QueueMS   int64         `json:"queue_ms"`
	Stale     string        `json:"stale,omitempty"`
}

func (r *Receipt) passed() bool {
	return r.Stale == "" && r.Result.Outcome == "passed" && r.Result.Valid
}
func (r *Receipt) err() error {
	if r.Stale != "" {
		return failure(stale, "final request %d stale: %s", r.Request, r.Stale)
	}
	if r.passed() {
		return nil
	}
	msg := fmt.Sprintf("request %d %s. %s", r.Request, r.Result.Outcome, first(r.Result.Diagnostic, r.Result.Validation))
	switch r.Result.Outcome {
	case "setup":
		return missing("%s", msg)
	case "canceled":
		return failure(canceled, "%s", msg)
	case "timeout":
		if r.Result.TimeoutPhase == "prepare" {
			return missing("request %d timed out during preparation. The check did not start. %s", r.Request, r.Result.Diagnostic)
		}
		if r.Result.InputValidationFailed {
			return failure(invalid, "request %d timed out and input validation failed. %s", r.Request, r.Result.Validation)
		}
		return failure(assertion, "%s", msg)
	}
	if !r.Result.Valid {
		return failure(invalid, "request %d has invalid inputs (command %s). %s", r.Request, r.Result.Outcome, first(r.Result.Validation, r.Result.Diagnostic))
	}
	return failure(assertion, "%s", msg)
}
func (a *App) selectInputs(o options, s *State) ([]Input, []string, error) {
	if err := o.count(1, 1); err != nil {
		return nil, nil, err
	}
	cfg, err := a.policy(s)
	if err != nil {
		return nil, nil, err
	}
	recipe, err := cfg.Recipe(o.pos[0])
	if err != nil {
		return nil, nil, missing("%v", err)
	}
	kind := ""
	for _, k := range []string{"task", "each", "workspace", "stack", "checkpoint", "export"} {
		if o.has(k) {
			if kind != "" {
				return nil, nil, bad("select exactly one check target. Use --%s or --%s separately. See atc help check", kind, k)
			}
			kind = k
		}
	}
	if kind == "" {
		kind = "workspace"
	}
	if o.has("final") && kind != "workspace" && kind != "export" {
		return nil, nil, bad("--final requires --workspace or --export")
	}
	common := Input{Selector: kind, Base: s.Project.Base, Generation: s.Generation, Recipe: recipe, Final: o.has("final")}
	var inputs []Input
	var untested []string
	switch kind {
	case "workspace":
		// The generation records the tips, but not their reviewed parents
		// or operations. Finals check these in verifyHistory below.
		if !common.Final {
			if err = a.verifyCheckpointRows(s, false); err != nil {
				return nil, nil, err
			}
		}
		common.Commit = s.Integration
		common.Members = s.members()
		inputs = append(inputs, common)
	case "checkpoint":
		cp, err := a.checkpoint(o.get(kind))
		if err != nil {
			return nil, nil, err
		}
		common.Commit = cp.Commit
		common.Members = cp.Members
		common.Task = cp.Task
		common.Base = cp.Base
		common.Historical = o.get(kind)
		inputs = append(inputs, common)
	case "export":
		id := o.get("export")
		ex, task, tip, err := a.lookupExport(id, 0)
		if err != nil {
			return nil, nil, err
		}
		t, err := s.task(task)
		if err != nil {
			return nil, nil, err
		}
		if t.Tip != tip || ex.Base != s.Project.Base {
			return nil, nil, conflict("export outdated; preview a new export")
		}
		if b := s.blocker(t); b != "" {
			return nil, nil, conflict("%s", b)
		}
		cp, e := a.taskCheckpoint(t)
		if e != nil {
			return nil, nil, e
		}
		if cp.Commit != tip {
			return nil, nil, conflict("export ancestry differs from the selected checkpoint")
		}
		if err = delivery.InspectExport(ex); err != nil {
			return nil, nil, conflict("export changed: %v", err)
		}
		common.Commit = ex.Commit
		common.Export = ex.PlanID
		common.Task = task
		common.Members = cp.Members
		inputs = append(inputs, common)
	default:
		ids := s.order()
		if kind != "each" {
			id, err := o.num(kind)
			if err != nil {
				return nil, nil, err
			}
			t, e := s.task(id)
			if e != nil {
				return nil, nil, e
			}
			if t.Landed {
				return nil, nil, missing("task %d has landed. Verify the historical revision with atc --as %s check %s --checkpoint %d.%d --wait", id, a.worker, o.pos[0], id, t.Number)
			}
			ids = []int{id}
			if kind == "stack" {
				ids = s.ancestors(id)
			}
		}
		for _, id := range ids {
			t := s.Tasks[id]
			if t.Landed {
				continue
			}
			if t.Tip == "" {
				untested = append(untested, fmt.Sprintf("task %d has no checkpoint", id))
				continue
			}
			// Use the ancestry recorded on the selected checkpoint. A
			// lower task may have acquired a newer tip in the meantime.
			cp, err := a.taskCheckpoint(t)
			if err != nil {
				return nil, nil, err
			}
			if cp.Commit != t.Tip {
				return nil, nil, missing("task %d has inconsistent history", id)
			}
			if kind == "stack" && s.blocker(t) != "" {
				return nil, nil, conflict("%s", s.blocker(t))
			}
			in := common
			in.Selector = "task"
			in.Task = t.ID
			in.Commit = t.Tip
			in.Members = cp.Members
			inputs = append(inputs, in)
		}
	}
	if len(inputs) == 0 {
		if len(untested) > 0 {
			return nil, untested, missing("%s. Checkpoint the intended changes before verification. Inspect atc --as %s status", strings.Join(untested, ", "), a.worker)
		}
		return nil, untested, missing("no checkpointed inputs to verify")
	}
	// Audit a multi-task selection together so a shared Git LFS payload
	// is read once while holding the history lock. Final fingerprints
	// include the selected commit in their own history audit below.
	if !common.Final {
		ids := make([]string, len(inputs))
		for i := range inputs {
			ids[i] = inputs[i].Commit
		}
		broken, err := a.repo.AuditPins(ids)
		if err != nil {
			return nil, nil, missing("pin unavailable: %v", err)
		}
		if len(broken) > 0 {
			// Recover the specific missing-media diagnostic. A repair
			// racing this lookup cannot turn the failed audit into a pass.
			if err := a.repo.Verify(broken[0]); err != nil {
				return nil, nil, missing("pin unavailable: %v", err)
			}
			return nil, nil, missing("pin unavailable during admission: %s", broken[0])
		}
	}
	for i := range inputs {
		in := &inputs[i]
		if in.Tree, err = a.repo.Tree(in.Commit); err != nil {
			return nil, nil, missing("input unavailable: %v", err)
		}
		if in.Final {
			in.Epoch = s.Epoch
			if err = a.db.QueryRow("SELECT coalesce(max(seq),0) FROM events").Scan(&in.Sequence); err != nil {
				return nil, nil, err
			}
			in.Fingerprint, err = a.finalFingerprint(s, *in)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	return inputs, untested, nil
}
func (s *State) order() []int {
	var ids []int
	visited := map[int]bool{0: true}
	var visit func(int)
	visit = func(id int) {
		if visited[id] {
			return
		}
		visited[id] = true
		t := s.Tasks[id]
		visit(t.Parent)
		for _, q := range t.Needs {
			visit(q)
		}
		ids = append(ids, id)
	}
	for _, i := range s.taskIDs() {
		visit(i)
	}
	return ids
}
func current(s *State, in Input) string {
	if s.Project.Base != in.Base {
		return "base changed"
	}
	if in.Recipe.ConfigDigest != s.Project.Trusted {
		return "policy approval changed"
	}
	if in.Final && s.Epoch != in.Epoch {
		return "coordination changed since the final request"
	}
	if in.Selector == "workspace" {
		if s.Generation != in.Generation || in.Commit != s.Integration || !maps.Equal(s.members(), in.Members) {
			return "integration advanced"
		}
	} else {
		t := s.Tasks[in.Task]
		if t == nil || t.Landed || t.Tip == "" || !maps.Equal(taskMembers(s, in.Task), in.Members) {
			return "task or parent changed"
		}
		if b := s.blocker(t); b != "" {
			return b
		}
		if in.Selector != "export" && in.Commit != t.Tip {
			return "task advanced"
		}
	}
	return ""
}
func (a *App) finalFingerprint(s *State, in Input) (string, error) {
	if err := a.verifyHistory(s, in.Commit); err != nil {
		return "", err
	}
	if err := s.blocked(); err != nil {
		return "", err
	}
	if len(s.Claims) > 0 || len(s.Drafts) > 0 {
		return "", conflict("release active claims and resolve drafts before a final. Inspect atc status for outstanding paths and owners")
	}
	if err := a.checkIdentity(); err != nil {
		return "", err
	}
	if err := a.checkBase(s); err != nil {
		return "", err
	}
	if b := current(s, in); b != "" {
		return "", conflict("%s", b)
	}
	cfg, err := a.policy(s)
	if err != nil {
		return "", err
	}
	if cfg.Digest != in.Recipe.ConfigDigest {
		return "", conflict("configuration changed")
	}
	if err = in.Recipe.Validate(); err != nil {
		return "", conflict("runtime changed: %v", err)
	}
	if in.Selector == "export" {
		ex, _, _, e := a.lookupExport(in.Export, 0)
		if e != nil {
			return "", e
		}
		if ex.Commit != in.Commit {
			return "", conflict("export changed")
		}
		if e = delivery.InspectExport(ex); e != nil {
			return "", conflict("%v", e)
		}
	} else {
		for _, id := range s.taskIDs() {
			t := s.Tasks[id]
			if t.Landed {
				continue
			}
			if t.Tip == "" {
				return "", missing("task %d has no checkpoint", id)
			}
			if b := s.blocker(t); b != "" {
				return "", conflict("%s", b)
			}
		}
		if err = a.compareLive(s, in.Recipe); err != nil {
			return "", err
		}
	}
	return digest([]any{s.Epoch, s.Generation, s.Project.Base, s.Project.Index, in.Commit, in.Members, in.Recipe.Digest}), nil
}
func (a *App) compareLive(s *State, recipe runner.Recipe) error {
	expected, err := a.repo.Entries(s.Integration, nil)
	if err != nil {
		return err
	}
	// The full tracked scan below also sees edits hidden by Git's stat cache.
	changes, err := a.repo.ReportedChanges()
	if err != nil {
		return err
	}
	tracked, err := a.repo.DiffPaths(s.Project.Base, s.Integration)
	if err != nil {
		return err
	}
	wanted := map[string]bool{}
	for path := range expected {
		wanted[path] = true
	}
	for _, path := range tracked {
		wanted[path] = true
	}
	for path := range changes {
		wanted[path] = true
	}
	watched := slices.Clone(recipe.Inputs)
	for _, step := range recipe.Prepare {
		watched = append(watched, step.Inputs...)
	}
	if err = runner.ValidateWatched(a.repo.Root, expected, recipe); err != nil {
		return conflict("declared live inputs changed: %v", err)
	}
	// A separately trusted recipe may be local-only. All other untracked
	// source additions count, even when a job has never read them.
	if _, ok := expected["atc.toml"]; !ok && !slices.Contains(tracked, "atc.toml") && !slices.Contains(watched, "atc.toml") {
		delete(wanted, "atc.toml")
	}
	paths := slices.Sorted(maps.Keys(wanted))
	view, err := a.repo.ComparisonView(s.Integration, paths, expected)
	if err != nil {
		return err
	}
	for _, path := range paths {
		f, err := view.Capture(path, true)
		if err != nil {
			return conflict("cannot validate live input %q: %v", path, err)
		}
		if f.Entry != expected[path] {
			return conflict("live input %q differs from integration; resolve drafts or external changes", path)
		}
	}
	return nil
}
func (a *App) finalDrift(in Input) string {
	s, err := a.load()
	if err != nil {
		return err.Error()
	}
	return a.fingerprintDrift(s, in)
}
func (a *App) fingerprintDrift(s *State, in Input) string {
	fingerprint, err := a.finalFingerprint(s, in)
	if err != nil {
		return err.Error()
	}
	if fingerprint != in.Fingerprint {
		return "final fingerprint changed"
	}
	return ""
}
func (a *App) applicable(s *State, r Receipt) string {
	if r.Stale != "" {
		return r.Stale
	}
	if b := current(s, r.Input); b != "" {
		return b
	}
	if r.Input.Final {
		return a.fingerprintDrift(s, r.Input)
	}
	// current has already matched these members to the selected tips.
	// Limit the audit to this input so an unrelated damaged checkpoint
	// does not invalidate independent task evidence.
	selected := &State{Project: s.Project, Tasks: make(map[int]*Task, len(r.Input.Members))}
	for id := range r.Input.Members {
		selected.Tasks[id] = s.Tasks[id]
	}
	if err := a.verifyCheckpointRows(selected, false); err != nil {
		return err.Error()
	}
	if err := a.checkBase(s); err != nil {
		return err.Error()
	}
	if _, err := a.policy(s); err != nil {
		return err.Error()
	}
	if err := r.Input.Recipe.Validate(); err != nil {
		return err.Error()
	}
	if err := a.repo.Verify(r.Input.Commit); err != nil {
		return err.Error()
	}
	if r.Input.Selector == "export" {
		ex, _, _, err := a.lookupExport(r.Input.Export, 0)
		if err != nil {
			return err.Error()
		}
		if ex.Commit != r.Input.Commit {
			return "export changed"
		}
		if err = delivery.InspectExport(ex); err != nil {
			return err.Error()
		}
	}
	return ""
}

// A replacement worker needs the latest unresolved check for this tip.
// Pick the newest task execution per profile before filtering failures,
// so a subsequent pass clears that profile. Return an actual request
// that the worker can use with logs, even for a shared execution.
func latestFailure(q query, task *Task, trusted string) (*Receipt, error) {
	if task.Tip == "" || trusted == "" {
		return nil, nil
	}
	// This lookup runs during session assignment. Find the newest match
	// per profile by walking the index backward from the task's own keys.
	r, err := scanJobEvidence(q.QueryRow(jobEvidence+`WHERE j.id IN (
            SELECT (SELECT id FROM jobs WHERE status='finished'
                AND json_extract(input,'$.task')=?1
                AND json_extract(input,'$.recipe.profile') IS g.profile
                AND json_extract(input,'$.final') IS g.final
                AND json_extract(input,'$.selector')='task'
                AND json_extract(input,'$.commit')=?2
                AND json_extract(input,'$.recipe.config_digest')=?3
                ORDER BY id DESC LIMIT 1)
            FROM (SELECT json_extract(input,'$.recipe.profile') AS profile,
                         json_extract(input,'$.final') AS final
                  FROM jobs INDEXED BY task_evidence WHERE status='finished'
                  AND json_extract(input,'$.task')=?1 GROUP BY 1,2) g)
        AND (json_extract(j.result,'$.result.outcome')<>'passed' OR json_extract(j.result,'$.result.valid')=0)
        ORDER BY j.id DESC LIMIT 1`, task.ID, task.Tip, trusted))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (a *App) taskCheckpoint(t *Task) (Checkpoint, error) {
	cp, err := a.checkpoint(fmt.Sprintf("%d.%d", t.ID, t.Number))
	if exit(err) == usage || err == nil && !cp.matches(t) {
		return Checkpoint{}, inconsistent(fmt.Sprintf("missing or mismatched checkpoint %d.%d", t.ID, t.Number))
	}
	return cp, err
}

func (a *App) checkpoint(label string) (Checkpoint, error) {
	var cp Checkpoint
	left, right, ok := strings.Cut(label, ".")
	if !ok {
		return cp, bad("checkpoint must be TASK.NUMBER")
	}
	id, err := number(left)
	if err != nil {
		return cp, err
	}
	n, err := number(right)
	if err != nil {
		return cp, err
	}
	cp, err = scanCheckpoint(a.db.QueryRow(checkpointRecords+"WHERE c.task=? AND c.number=?", id, n))
	if err == sql.ErrNoRows {
		return cp, bad("no checkpoint %s", label)
	}
	return cp, err
}

func (a *App) captureMatch(expected map[string]gitstore.Entry) error {
	paths := slices.Sorted(maps.Keys(expected))
	view, err := a.repo.LiveView(paths)
	if err != nil {
		return err
	}
	for _, path := range paths {
		got, err := view.LiveEntry(path)
		if err != nil {
			return err
		}
		if got != expected[path] {
			return conflict("source %q changed", path)
		}
	}
	return nil
}
