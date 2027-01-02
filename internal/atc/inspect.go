package atc

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/runner"
)

func display(s string) string {
	if strings.IndexFunc(s, func(c rune) bool { return !unicode.IsPrint(c) }) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

type LiveChange struct {
	alternate string
	pointer   *gitstore.LFSObject
	Path      string         `json:"path"`
	State     string         `json:"state"`
	Task      int            `json:"task,omitempty"`
	Worker    string         `json:"worker,omitempty"`
	Review    bool           `json:"needs_review"`
	Expected  gitstore.Entry `json:"expected"`
	Current   gitstore.Entry `json:"current"`
	Error     string         `json:"error,omitempty"`
}

// Compare against the selected integration, including paths changed in Git
// but reverted by a worker, and ATC additions now missing from the checkout.
func (a *App) liveChanges(s *State) ([]LiveChange, error) {
	xy, err := a.repo.ChangesFrom(s.Project.Base)
	if errors.Is(err, gitstore.ErrUnsupportedCheckout) {
		return nil, conflict("cannot list all live edits. Inspect atc doctor or compare individual files with atc diff FILE. %v", err)
	}
	if err != nil {
		return nil, err
	}
	paths, err := a.repo.DiffPaths(s.Project.Base, s.Integration)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, path := range paths {
		wanted[path] = true
	}
	for p := range xy {
		wanted[p] = true
	}
	for p := range s.Claims {
		if !resource(p) {
			wanted[p] = true
		}
	}
	for p := range s.Drafts {
		wanted[p] = true
	}
	for p := range s.Project.Original {
		wanted[p] = true
	}
	list := slices.Sorted(maps.Keys(wanted))
	changes := []LiveChange{}
	if len(list) == 0 {
		return changes, nil
	}
	expected, err := a.repo.Entries(s.Integration, list)
	if err != nil {
		return nil, err
	}
	view, err := a.repo.ComparisonView(s.Integration, list, expected)
	if err != nil {
		return nil, err
	}
	for _, path := range list {
		f, err := view.MoveCapture(path, true)
		e := f.Entry
		c, d := s.Claims[path], s.Drafts[path]
		firstSeen, protected := s.Project.Original[path]
		if err == nil && e == expected[path] && d == nil && !(protected && firstSeen != e) {
			continue
		}
		item := LiveChange{alternate: f.Alternate, Path: path, Expected: expected[path], Current: e, State: "external", Review: true}
		if f.Pointer {
			item.pointer = f.LFS
		}
		if _, ok := s.Project.Preexisting[path]; ok {
			item.State = "pre-existing"
		}
		if d != nil {
			item.State = "draft"
			item.Worker = d.Worker
			item.Task = d.Task
			item.Review = d.needsLiveReview(s.Sessions[a.worker], f)
		} else if c != nil {
			item.State = "editing"
			item.Worker = c.Worker
			item.Task = c.Task
			item.Review = c.Expires <= now()
			if item.Review {
				item.State = "expired"
			}
		}
		if err != nil {
			item.Error = err.Error()
			item.Review = true
		}
		changes = append(changes, item)
	}
	return changes, nil
}
func (a *App) inspect(o options) (M, error) {
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	switch o.cmd {
	case "history":
		if err = o.count(0, 0); err != nil {
			return nil, err
		}
		n, e := limit(o)
		if e != nil {
			return nil, e
		}
		var task int
		where := " WHERE 1"
		var params []any
		if o.has("task") {
			task, e = o.num("task")
			if e != nil {
				return nil, e
			}
			if _, e = s.task(task); e != nil {
				return nil, e
			}
			where += " AND c.task=?"
			params = append(params, task)
		}
		if o.has("before") {
			cursor, e := a.checkpoint(o.get("before"))
			if e != nil {
				return nil, e
			}
			if task != 0 && task != cursor.Task {
				return nil, bad("--before must name a checkpoint on task %d", task)
			}
			// Resolve the stable task label in the same statement. A new
			// checkpoint between pages cannot shift an offset into the list.
			where += " AND c.rowid < (SELECT rowid FROM checkpoints WHERE task=? AND number=?)"
			params = append(params, cursor.Task, cursor.Number)
		}
		rows, e := a.db.Query(checkpointRecords+where+" ORDER BY c.rowid DESC LIMIT ?", append(params, n+1)...)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		history := []Checkpoint{}
		var b strings.Builder
		result := M{"more": false}
		for rows.Next() {
			if len(history) == n {
				last := history[n-1]
				label := fmt.Sprintf("%d.%d", last.Task, last.Number)
				result["more"], result["before"] = true, label
				cmd := "atc history"
				if task != 0 {
					cmd += fmt.Sprintf(" --task %d", task)
				}
				fmt.Fprintf(&b, "More checkpoints. Continue with %s --before %s --limit %d\n", cmd, label, n)
				break
			}
			cp, e := scanCheckpoint(rows)
			if e != nil {
				return nil, e
			}
			history = append(history, cp)
			fmt.Fprintf(&b, "%d.%-3d %s  %-10s %-12s %s\n", cp.Task, cp.Number, short(cp.Commit), display(cp.Worker), cp.Action, display(cp.Message))
		}
		result["checkpoints"], result["_text"] = history, b.String()
		return result, rows.Err()
	case "show":
		if err = o.count(1, 1); err != nil {
			return nil, err
		}
		cp, e := a.checkpoint(o.pos[0])
		if e != nil {
			return nil, e
		}
		if e = a.repo.Verify(cp.Commit); e != nil {
			return nil, e
		}
		m, e := a.diffResult(M{"checkpoint": cp}, cp.Previous, cp.Commit, nil, o.has("stat"))
		if e != nil {
			return nil, e
		}
		m["_text"] = fmt.Sprintf("%d.%d %s  %s\n%s", cp.Task, cp.Number, cp.Commit, display(cp.Message), m["_text"])
		return m, nil
	}
	if o.has("mine") && o.has("task") {
		return nil, bad("choose diff --mine for your edits or diff --task ID --live for the task's edits")
	}
	if o.has("live") && !o.has("task") {
		return nil, bad("use diff --task ID --live for a task or diff --mine for your own edits")
	}
	resolve := a.repo.Path
	if o.has("task") && !o.has("live") {
		resolve = a.repo.RevisionPath
	}
	paths, err := a.resolvePaths(o.pos, nil, resolve)
	if err != nil {
		return nil, err
	}
	if o.has("mine") || o.has("live") {
		return a.scopedDiff(s, o, paths)
	}
	if o.has("task") {
		id, err := o.num("task")
		if err != nil {
			return nil, err
		}
		t, err := s.task(id)
		if err != nil {
			return nil, err
		}
		if t.Tip == "" {
			return nil, missing("no checkpoint on task %d. Use atc diff --task %d --live for its edits or atc --as %s diff --mine for yours", id, id, a.worker)
		}
		if _, err = a.taskCheckpoint(t); err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			paths = nil
		} else {
			// Even a literal Git pathspec can include every descendant.
			// Check the two saved trees before handing Git a file filter.
			changed, e := a.repo.DiffPaths(t.ParentTip, t.Tip)
			if e != nil {
				return nil, e
			}
			for _, p := range paths {
				prefix := p + "/"
				if i, _ := slices.BinarySearch(changed, prefix); i < len(changed) && strings.HasPrefix(changed[i], prefix) {
					return nil, bad("%q names a directory in the saved change. Select individual files or use atc diff --task %d --stat to list them", p, id)
				}
			}
		}
		m := M{"task": id, "parent_tip": t.ParentTip, "commit": t.Tip}
		return a.diffResult(m, t.ParentTip, t.Tip, paths, o.has("stat"))
	}
	if len(paths) == 0 {
		changes, err := a.liveChanges(s)
		if err != nil {
			return nil, err
		}
		for _, d := range changes {
			paths = append(paths, d.Path)
		}
	}
	return a.diffResult(M{"integration": s.Integration}, s.Integration, "", paths, o.has("stat"))
}

// Filter by ownership before reading bytes. An empty selection must stay
// empty, even when another worker or the developer has edited live files.
func (a *App) scopedDiff(s *State, o options, paths []string) (M, error) {
	var task int
	result := M{"integration": s.Integration, "live": true}
	if o.has("mine") {
		if a.session != "" {
			if _, err := a.sessionFor(s); err != nil {
				return nil, err
			}
		}
		result["worker"] = a.worker
	} else {
		id, err := o.num("task")
		if err != nil {
			return nil, err
		}
		if _, err = s.task(id); err != nil {
			return nil, err
		}
		task = id
		result["task"] = id
	}
	selected := a.diffOwners(s, task)
	all := len(paths) == 0
	if all {
		paths = slices.Sorted(maps.Keys(selected))
	} else {
		for _, p := range paths {
			if _, ok := selected[p]; !ok {
				return nil, conflict("%q is outside the selected claims and drafts. Inspect atc status or use atc diff FILE to review a specific live file", p)
			}
		}
	}
	m, err := a.diffResult(result, s.Integration, "", paths, o.has("stat"))
	if err != nil || len(paths) == 0 {
		return m, err
	}
	// No SQLite lock is held across filesystem and Git work. Before
	// emitting any bytes, verify the scope at the other end of the read.
	latest, err := a.load()
	if err != nil {
		return nil, err
	}
	current := a.diffOwners(latest, task)
	changed := latest.Generation != s.Generation || latest.Integration != s.Integration ||
		all && len(current) != len(selected)
	if o.has("mine") {
		before, after := s.Sessions[a.worker], latest.Sessions[a.worker]
		changed = changed || (before == nil) != (after == nil) ||
			before != nil && (before.ID != after.ID || before.Generation != after.Generation)
	}
	for _, path := range paths {
		owner, ok := current[path]
		if changed || !ok || selected[path] != owner {
			return nil, conflict("ownership or integration changed during diff. Inspect atc --as %s status and review the current selection again", a.worker)
		}
	}
	// Explain why a reviewed source can be absent from the patch. Keep
	// notices out of patch bytes, and never name a path outside the request.
	var moves []M
	var notice strings.Builder
	for _, path := range paths {
		link := latest.activeMove(latest.Claims[path])
		if d := latest.Drafts[path]; d != nil {
			link = d.Move
		}
		if link != nil && link.From == path && slices.Contains(paths, link.To) {
			moves = append(moves, M{"from": path, "to": link.To})
			fmt.Fprintf(&notice, "Moved draft %q to %q. Diff shows net changes. Include both paths in the checkpoint.\n", path, link.To)
		}
	}
	if len(moves) != 0 {
		m["moves"], m["_notice"] = moves, notice.String()
	}
	return m, nil
}

// Claim generations survive renewal, but never a release and re-claim.
// A draft has its own provenance even under the same worker label.
type diffOwner struct {
	worker, session string
	generation      int64
	task            int
	draft, expired  bool
}

func (a *App) diffOwners(s *State, task int) map[string]diffOwner {
	selected := make(map[string]diffOwner)
	include := func(path string, owner diffOwner) {
		if task != 0 {
			if owner.task != task {
				return
			}
		} else if owner.worker != a.worker || !owner.draft && a.session != "" && owner.session != a.session {
			return
		}
		selected[path] = owner
	}
	at := now()
	for path, c := range s.Claims {
		if !c.Resource {
			include(path, diffOwner{worker: c.Worker, session: c.Session, generation: c.Generation, task: c.Task, expired: c.Expires <= at})
		}
	}
	for path, d := range s.Drafts {
		// A handed-off draft retains its original session for review.
		// The recipient must be able to inspect it from their new session.
		include(path, diffOwner{worker: d.Worker, session: d.Session, generation: d.Generation, task: d.Task, draft: true})
	}
	return selected
}

func expectsPath(scopes []string, path string) bool {
	if resource(path) {
		return false
	}
	for _, expected := range scopes {
		if expected == path || strings.HasSuffix(expected, "/") && strings.HasPrefix(path, expected) {
			return true
		}
	}
	return false
}

type Evidence struct {
	Request    int64          `json:"request"`
	Job        int64          `json:"job"`
	Task       int            `json:"task,omitempty"`
	Profile    string         `json:"profile"`
	Commit     string         `json:"commit"`
	Members    map[int]string `json:"members"`
	Final      bool           `json:"final"`
	Outcome    string         `json:"outcome"`
	Valid      bool           `json:"valid"`
	Current    bool           `json:"current"`
	Passed     bool           `json:"passed"`
	Diagnostic string         `json:"diagnostic,omitempty"`
	Outdated   string         `json:"outdated,omitempty"`
	NewerDraft bool           `json:"newer_draft"`
	Log        string         `json:"log,omitempty"`
}

type pendingCheck struct {
	task           int
	commit, recipe string
}

// Read active request IDs with the status snapshot. The most useful
// handle is the caller's own live request. A different requester may
// have canceled their share of this very same execution.
func pendingChecks(q query, worker, base string) (map[pendingCheck]int64, error) {
	rows, err := q.Query(`SELECT json_extract(j.input,'$.task'),json_extract(j.input,'$.commit'),
        json_extract(j.input,'$.recipe.digest'),
        coalesce(min(CASE WHEN r.worker=? THEN r.id END),min(r.id))
        FROM jobs j JOIN requests r ON r.job=j.id
        WHERE j.status IN ('queued','running') AND r.receipt IS NULL
          AND json_extract(j.input,'$.selector')='task' AND json_extract(j.input,'$.base')=?
        GROUP BY 1,2,3`, worker, base)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := map[pendingCheck]int64{}
	for rows.Next() {
		var k pendingCheck
		var id int64
		if err := rows.Scan(&k.task, &k.commit, &k.recipe, &id); err != nil {
			return nil, err
		}
		active[k] = id
	}
	return active, rows.Err()
}

func latest(q query) ([]Receipt, error) {
	// Enumerate groups from the compact expression index, then seek the
	// most recent ordinary result in each. Export or historical checks
	// can share a group. The workspace has a NULL task, so use IS.
	rows, err := q.Query(jobEvidence + `WHERE j.id IN (
        SELECT (SELECT id FROM jobs WHERE status='finished'
                AND json_extract(input,'$.task') IS g.task
                AND json_extract(input,'$.recipe.profile') IS g.profile
                AND json_extract(input,'$.final') IS g.final
                AND json_extract(input,'$.selector') IN ('task','workspace')
                ORDER BY id DESC LIMIT 1)
        FROM (SELECT json_extract(input,'$.task') AS task,
                     json_extract(input,'$.recipe.profile') AS profile,
                     json_extract(input,'$.final') AS final
              FROM jobs INDEXED BY task_evidence WHERE status='finished' GROUP BY 1,2,3) g)
        ORDER BY j.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Receipt
	for rows.Next() {
		r, err := scanJobEvidence(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	return all, rows.Err()
}
func evidence(s *State, r Receipt, drift string, dirty map[int]bool, cfg runner.Config) Evidence {
	in := r.Input
	e := Evidence{Request: r.Request, Job: r.Job, Task: in.Task, Profile: in.Recipe.Profile, Commit: in.Commit, Members: in.Members, Final: in.Final,
		Outcome: r.Result.Outcome, Valid: r.Result.Valid, Diagnostic: r.Result.Diagnostic, Log: r.Result.Log}
	e.Outdated = first(r.Stale, drift, current(s, in))
	if e.Outdated == "" {
		if cfg.Digest != in.Recipe.ConfigDigest {
			e.Outdated = "configuration changed"
		} else if err := in.Recipe.Validate(); err != nil {
			e.Outdated = err.Error()
		}
	}
	if in.Selector == "workspace" {
		e.NewerDraft = len(dirty) > 0
	} else {
		for id := range in.Members {
			if dirty[id] {
				e.NewerDraft = true
				break
			}
		}
	}
	e.Current = e.Outdated == ""
	e.Passed = e.Current && r.passed()
	return e
}
func (e Evidence) label() string {
	result := outcomeLabel(e.Outcome, e.Valid, e.Final && !e.Current)
	if e.Final {
		result = "FINAL " + result
	}
	if !e.Current && !e.Final {
		result += " (historical)"
	}
	if e.NewerDraft && e.Passed && e.Task != 0 {
		result += " (" + newerDraftNote + ")"
	} else if e.NewerDraft {
		result += " +draft"
	}
	return result
}

func (e Evidence) inspect(worker string) string {
	command := "receipt"
	if e.Current && e.Valid && !e.Passed && e.Log != "" {
		command = "logs"
	}
	return fmt.Sprintf("atc --as %s %s %d", worker, command, e.Request)
}

type TaskView struct {
	*Task
	Diff         string     `json:"diff,omitempty"`
	DiffBase64   []byte     `json:"diff_base64,omitempty"`
	Claims       []string   `json:"claims"`
	Drafts       []string   `json:"drafts"`
	Evidence     []Evidence `json:"evidence"`
	PathWarnings []string   `json:"path_warnings,omitempty"`
	Blocker      string     `json:"blocker,omitempty"`
	Ready        bool       `json:"ready_for_review"`
	Unblocks     int        `json:"unblocks"`
	Next         string     `json:"next"`
}

func (a *App) status(o options) (M, error) {
	var only int
	var err error
	if o.cmd == "explain" {
		only, err = o.one()
	} else if err = o.count(0, 0); err == nil && o.has("task") {
		only, err = o.num("task")
	}
	if err != nil {
		return nil, err
	}
	var s *State
	var seq int64
	var receipts []Receipt
	var jobs []M
	var activeJobs int
	var pending map[pendingCheck]int64
	// A bounded database snapshot, closed before any environment or Git
	// inspection. Watching must never expire claims or acknowledge notices.
	err = a.tx(func(tx *sql.Tx) error {
		var e error
		if s, e = a.read(tx); e != nil {
			return e
		}
		if e = checkActiveEvidence(tx); e != nil {
			return e
		}
		if receipts, e = latest(tx); e != nil {
			return e
		}
		if pending, e = pendingChecks(tx, a.worker, s.Project.Base); e != nil {
			return e
		}
		if jobs, e = jobsView(tx, 12, a.worker, jobsByStatus); e != nil {
			return e
		}
		if e = tx.QueryRow("SELECT count(*) FROM jobs WHERE status IN ('queued','running','canceling')").Scan(&activeJobs); e != nil {
			return e
		}
		return tx.QueryRow("SELECT coalesce(max(seq),0) FROM events").Scan(&seq)
	})
	if err != nil {
		return nil, err
	}
	if only != 0 {
		if _, err = s.task(only); err != nil {
			return nil, err
		}
	}
	head, headRef, err := a.liveHead()
	var drift string
	if err != nil {
		drift = err.Error()
	} else if err = a.checkCheckoutState(s, head, headRef); err != nil {
		drift = err.Error()
	}
	changes, err := a.liveChanges(s)
	if err != nil {
		drift = first(drift, err.Error())
	}
	// An in-progress save prevents a new review decision. It does
	// not change which committed inputs a normal receipt describes.
	operation := a.pendingGuidance(s.Pending)
	dirty := map[int]bool{}
	for _, d := range changes {
		dirty[d.Task] = true
	}
	for _, d := range s.Drafts {
		dirty[d.Task] = true
	}
	cfg, configErr := runner.Load(a.repo.Root)
	workspace := []Evidence{}
	views := map[int]*TaskView{}
	checkpointIssues := map[int]string{}
	unblocks := s.dependentCounts()
	for _, t := range s.Tasks {
		v := &TaskView{Task: t, Claims: []string{}, Drafts: []string{}, Evidence: []Evidence{}, Blocker: s.blocker(t)}
		// The workspace can still name a retained tip after losing the
		// record of the parent that its author reviewed. Never display
		// that patch as the task's own contribution.
		review := o.cmd == "review" && (only == 0 || only == t.ID)
		if t.Tip != "" && (!t.Landed || review) {
			if _, e := a.taskCheckpoint(t); e != nil {
				if review {
					return nil, e
				}
				checkpointIssues[t.ID] = e.Error()
				v.Blocker = first(v.Blocker, e.Error())
			}
		}
		for _, c := range s.Claims {
			if c.Task == t.ID {
				v.Claims = append(v.Claims, c.Path)
				if c.Expires <= now() {
					v.Blocker = first(v.Blocker, fmt.Sprintf("expired lease for %s. Review the draft with its owner", c.Worker))
				}
			}
			if !t.Done && c.Task != t.ID && expectsPath(t.Paths, c.Path) {
				v.PathWarnings = append(v.PathWarnings, fmt.Sprintf("%s held by %s", c.Path, c.Worker))
			}
		}
		for _, d := range changes {
			if d.Task == t.ID {
				v.Drafts = append(v.Drafts, d.Path)
			}
		}
		slices.Sort(v.Claims)
		slices.Sort(v.PathWarnings)
		v.Unblocks = unblocks[t.ID]
		views[t.ID] = v
	}
	selected := s.historyPins()
	for _, r := range receipts {
		selected = append(selected, r.Input.Commit)
	}
	broken, err := a.repo.AuditPins(selected)
	if err != nil {
		drift = first(drift, err.Error())
	}
	if len(broken) > 0 {
		for _, v := range views {
			if !v.Landed && (slices.Contains(broken, v.Tip) || slices.Contains(broken, v.ParentTip)) {
				v.Blocker = first(v.Blocker, "Missing retained revision. Inspect atc recover --preview before checking the task")
			}
		}
	}
	for _, r := range receipts {
		e := evidence(s, r, drift, dirty, cfg)
		for id, issue := range checkpointIssues {
			if e.Members[id] != "" {
				e.Outdated = first(e.Outdated, issue)
			}
		}
		if slices.Contains(broken, r.Input.Commit) {
			e.Outdated = "missing private pin or objects"
		}
		if e.Current && r.Input.Final {
			fp, e2 := a.finalFingerprint(s, r.Input)
			if e2 != nil {
				e.Outdated = e2.Error()
			} else if fp != r.Input.Fingerprint {
				e.Outdated = "final fingerprint changed"
			} else {
				e.NewerDraft = false
			}
		}
		if e.Outdated != "" {
			e.Current = false
			e.Passed = false
		}
		if e.Task == 0 {
			workspace = append(workspace, e)
		} else if t := views[e.Task]; t != nil {
			t.Evidence = append(t.Evidence, e)
		}
	}
	order := s.order()
	for _, id := range order {
		v := views[id]
		v.Next = first(v.Blocker, drift, operation)
		if !v.Landed && v.questionOpen() {
			// The worker can read notices and record an authorized decision
			// before starting. Keep both commands under the caller's label.
			v.Next = fmt.Sprintf("Task %[1]d is blocked. Open question %[2]q. Before starting, read atc --as %[3]s inbox. "+
				"If authorized, use atc --as %[3]s task answer %[1]d TEXT. Otherwise wait for the decision.", id, v.Question, a.worker)
		}
		if v.Next == "" {
			switch {
			case (len(v.Claims) > 0 || dirty[id] || v.Tip == "") && v.Owner != "" && !v.allowed(a.worker):
				v.Next = fmt.Sprintf("Task %d belongs to %s. Coordinate with atc --as %s task note %d TEXT --to %s.", id, v.Owner, a.worker, id, v.Owner)
			case len(v.Claims) > 0 || dirty[id]:
				v.Next = editingAdvice(s, v, a.worker)
			case v.Tip == "":
				if se := s.Sessions[a.worker]; se != nil && se.Task == id {
					v.Next = fmt.Sprintf("claim files before editing with atc --as %s claim FILE...", a.worker)
				} else if msg := s.switchBlocker(se); msg != "" {
					v.Next = msg
				} else {
					v.Next = fmt.Sprintf("atc --as %s start %d", a.worker, id)
				}
			case v.Parent != 0 && !views[v.Parent].Ready:
				v.Next = fmt.Sprintf("Parent revision matches. Review task %d first with atc --as %s explain %d. Assigned workers can still claim files, edit and checkpoint.", v.Parent, a.worker, v.Parent)
			default:
				v.Next = checkAdvice(v, a.worker, cfg, configErr, s.Project.Trusted, pending)
			}
		}
		if v.Next == "" {
			v.Ready = true
			v.Next = "review the task contribution"
		}
	}
	if o.cmd == "next" {
		slices.SortStableFunc(order, func(x, y int) int {
			l, r := views[x], views[y]
			if (l.Blocker == "") != (r.Blocker == "") {
				if l.Blocker == "" {
					return -1
				}
				return 1
			}
			if l.Unblocks != r.Unblocks {
				return r.Unblocks - l.Unblocks
			}
			return l.ID - r.ID
		})
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ATC  %s   base %s   integration %s   generation %d\n", display(a.repo.Root), short(s.Project.Base), short(s.Integration), s.Generation)
	if o.has("mine") {
		if se := s.Sessions[a.worker]; se != nil && se.Task != 0 {
			fmt.Fprintf(&b, "Active task %d for %s\n", se.Task, a.worker)
		} else {
			fmt.Fprintf(&b, "No active task for %s\n", a.worker)
		}
	}
	if drift != "" {
		fmt.Fprintf(&b, "! %s\n", display(drift))
	}
	if operation != "" {
		fmt.Fprintf(&b, "PENDING     %s\n", display(operation))
	}
	if configErr != nil {
		fmt.Fprintf(&b, "! %s\n", display(configErr.Error()))
	}
	if len(broken) > 0 {
		fmt.Fprintf(&b, "! Missing retained revision %s. Inspect atc recover --preview\n", short(broken[0]))
	}
	list := []*TaskView{}
	for _, id := range order {
		v := views[id]
		if only != 0 && only != id || o.has("mine") && !v.allowed(a.worker) {
			continue
		}
		if o.has("mine") {
			// Compute readiness from the whole task before narrowing the view.
			v.Claims = slices.DeleteFunc(v.Claims, func(p string) bool { return s.Claims[p].Worker != a.worker })
			v.Drafts = slices.DeleteFunc(v.Drafts, func(p string) bool {
				if d := s.Drafts[p]; d != nil {
					return d.Worker != a.worker
				}
				c := s.Claims[p]
				return c == nil || c.Worker != a.worker
			})
		}
		list = append(list, v)
		fmt.Fprintf(&b, "%3d  %-18s %-10s %-12s", v.ID, display(v.Name), first(v.Owner, "unassigned"), first(short(v.Tip), "no revision"))
		if v.Parent != 0 {
			fmt.Fprintf(&b, " on %d@%s", v.Parent, short(v.ParentTip))
		}
		if v.Landed {
			fmt.Fprint(&b, " landed")
		} else if v.Done {
			fmt.Fprint(&b, " done")
		}
		for _, e := range v.Evidence {
			fmt.Fprintf(&b, "  %s %s (request %d)", e.Profile, e.label(), e.Request)
		}
		fmt.Fprintf(&b, "\n     %s\n", display(v.Next))
		for _, overlap := range v.PathWarnings {
			fmt.Fprintf(&b, "     Planning overlap  %s\n", display(overlap))
		}
		if o.cmd == "review" || o.cmd == "explain" {
			fmt.Fprintf(&b, "     Goal  %s\n", display(v.Goal))
			if v.Acceptance != "" {
				fmt.Fprintf(&b, "     Acceptance  %s\n", display(v.Acceptance))
			}
			if v.Note != "" {
				fmt.Fprintf(&b, "     Handoff  %s\n", display(v.Note))
			}
			if v.Question != "" {
				fmt.Fprintf(&b, "     %s  %s\n", display(v.Question), display(v.Answer))
			}
			for _, e := range v.Evidence {
				fmt.Fprintf(&b, "     %s  request %d  job %d  %s  %s  %s %s\n", e.Profile, e.Request, e.Job, short(e.Commit), e.inspect(a.worker), display(e.Diagnostic), display(e.Outdated))
			}
			if o.cmd == "review" && v.Tip != "" {
				patch, e := a.repo.Diff(v.ParentTip, v.Tip, nil)
				if e != nil {
					return nil, e
				}
				if !a.json {
					b.WriteString(patch)
				} else if !utf8.ValidString(patch) {
					v.DiffBase64 = []byte(patch)
				} else {
					v.Diff = patch
				}
			}
		}
	}
	for _, e := range workspace {
		fmt.Fprintf(&b, "WORKSPACE   %s %s   %s   job %d   %s\n", short(e.Commit), e.Profile, e.label(), e.Job, e.inspect(a.worker))
	}
	if len(workspace) == 0 {
		fmt.Fprintln(&b, "WORKSPACE   untested")
	}
	for _, p := range slices.Sorted(maps.Keys(s.Claims)) {
		c := s.Claims[p]
		if o.has("mine") && c.Worker != a.worker {
			continue
		}
		remaining := (c.Expires - now()) / 1000
		name := p
		if c.Resource {
			name = "--resource " + strings.TrimPrefix(p, resourcePrefix)
		}
		fmt.Fprintf(&b, "CLAIM       %s   %s   %ds", c.Worker, display(name), remaining)
		if c.MoveGroup != 0 {
			fmt.Fprintf(&b, "   move group %d", c.MoveGroup)
		}
		b.WriteByte('\n')
	}
	// Project review requirements for this caller. Keep all review bits
	// conservative if inspection failed before visiting the drafts.
	drafts := make(map[string]Draft, len(s.Drafts))
	for path, d := range s.Drafts {
		view := *d
		view.Review = true
		drafts[path] = view
	}
	for _, d := range changes {
		if o.has("mine") && d.Worker != a.worker {
			continue
		}
		label := d.State
		if draft, ok := drafts[d.Path]; ok {
			draft.Review = d.Review
			drafts[d.Path] = draft
			if draft.MoveGroup != 0 {
				label += fmt.Sprintf(" (move group %d)", draft.MoveGroup)
			}
			if d.Review {
				label += " (review required)"
			}
		}
		fmt.Fprintf(&b, "EXCLUDED    %s %s   %s\n", label, d.Worker, display(d.Path))
	}
	hidden := activeJobs
	for _, j := range jobs {
		if j["status"] == "queued" || j["status"] == "running" || j["status"] == "canceling" {
			hidden--
			a.writeJob(&b, j, false)
		}
	}
	if hidden > 0 {
		if hidden == 1 {
			fmt.Fprintln(&b, "1 more active job. Inspect atc jobs")
		} else {
			fmt.Fprintf(&b, "%d more active jobs. Inspect atc jobs\n", hidden)
		}
	}
	m := M{"project": s.Project, "head": head, "head_ref": headRef, "integration": s.Integration, "generation": s.Generation, "membership": s.members(),
		"sessions": s.Sessions, "tasks": list, "claims": s.Claims, "drafts": drafts, "changes": changes, "workspace": workspace,
		"jobs": jobs, "active_jobs": activeJobs, "active_jobs_hidden": hidden, "sequence": seq, "pending": s.Pending, "drift": drift, "trusted": cfg.Digest != "" && cfg.Digest == s.Project.Trusted, "_text": b.String()}
	if configErr != nil {
		m["policy_error"] = configErr.Error()
	}
	if operation != "" {
		m["pending_guidance"] = operation
	}
	if len(broken) > 0 {
		m["broken_pins"] = broken
	}
	if o.has("mine") {
		maps.DeleteFunc(s.Sessions, func(k string, _ *Session) bool { return k != a.worker })
		maps.DeleteFunc(s.Claims, func(_ string, c *Claim) bool { return c.Worker != a.worker })
		maps.DeleteFunc(drafts, func(_ string, d Draft) bool { return d.Worker != a.worker })
		m["changes"] = slices.DeleteFunc(changes, func(c LiveChange) bool { return c.Worker != a.worker })
	}
	return m, nil
}

func checkAdvice(v *TaskView, worker string, cfg runner.Config, configErr error, trusted string, pending map[pendingCheck]int64) string {
	for _, profile := range v.Checks {
		if slices.ContainsFunc(v.Evidence, func(ev Evidence) bool { return ev.Profile == profile && ev.Passed }) {
			continue
		}
		if configErr != nil {
			return "fix the atc.toml error shown by atc doctor"
		}
		if _, ok := cfg.Checks[profile]; !ok {
			name := profile
			if strings.Contains(name, ".") {
				name = strconv.Quote(name)
			}
			return fmt.Sprintf("define [checks.%s] in atc.toml and review the policy with atc doctor", name)
		}
		if cfg.Digest == "" || cfg.Digest != trusted {
			return "review atc.toml with atc doctor before trusting and running its checks"
		}
		recipe, err := cfg.Recipe(profile)
		if err != nil {
			return fmt.Sprintf("Resolve verification setup for %s. %v", profile, err)
		}
		if request := pending[pendingCheck{v.ID, v.Tip, recipe.Digest}]; request != 0 {
			return fmt.Sprintf("atc --as %s wait %d", worker, request)
		}
		for _, e := range v.Evidence {
			if e.Profile == profile && e.Current {
				return e.inspect(worker)
			}
		}
		return fmt.Sprintf("atc --as %s check %s --task %d --wait", worker, profile, v.ID)
	}
	return ""
}

func editingAdvice(s *State, view *TaskView, worker string) string {
	for _, path := range view.Claims {
		if c := s.Claims[path]; c.Worker == worker && c.MoveGroup != 0 {
			return fmt.Sprintf("Interrupted move group %d. Preserve your edits and use atc --as %s release -- FILE... for its remaining claims before reviewing the group", c.MoveGroup, worker)
		}
	}
	if se := s.Sessions[worker]; se != nil && se.Task == view.ID {
		for _, path := range view.Drafts {
			if d := s.Drafts[path]; d != nil && d.Worker == worker && d.MoveGroup != 0 {
				return fmt.Sprintf("Read every file in move group %[1]d with atc --as %[2]s read FILE, then reclaim the group together with atc --as %[2]s claim --review FILE...", d.MoveGroup, worker)
			}
		}
	}
	var heldResource string
	for _, path := range view.Claims {
		if s.Claims[path].Worker == worker {
			if resource(path) {
				heldResource = strings.TrimPrefix(path, resourcePrefix)
				continue
			}
			return fmt.Sprintf("review atc --as %s diff --mine, checkpoint your changes and release unused claims", worker)
		}
	}
	for _, path := range view.Drafts {
		if d := s.Drafts[path]; d != nil && d.Worker == worker {
			if session := s.Sessions[worker]; session == nil || session.Task != view.ID {
				if msg := s.switchBlocker(session); msg != "" {
					return msg
				}
				return fmt.Sprintf("start this task with atc --as %s start %d to review your drafts", worker, view.ID)
			}
			return fmt.Sprintf("review atc --as %s diff --mine, read each draft and reclaim it with claim --review", worker)
		}
	}
	if heldResource != "" {
		return fmt.Sprintf("when the shared tool has finished, run atc --as %s release --resource %s", worker, heldResource)
	}
	return fmt.Sprintf("No claims or drafts for %s. Teammates still have work on task %d. Send updates with atc --as %s task note %d TEXT.", worker, view.ID, worker, view.ID)
}
