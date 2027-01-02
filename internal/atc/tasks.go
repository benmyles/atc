package atc

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/runner"
)

func (s *State) ancestors(id int) []int {
	var ids []int
	seen := map[int]bool{}
	for id > 0 && s.Tasks[id] != nil && !seen[id] {
		seen[id] = true
		ids = append(ids, id)
		id = s.Tasks[id].Parent
	}
	slices.Reverse(ids)
	return ids
}
func (s *State) depends(id, other int) bool {
	return s.walkDependencies(id, map[int]int{}, func(i int) bool { return i == other })
}

// Visit each prerequisite once for a given root, even when both code
// and planning edges reach it. A shared seen map uses the positive
// starting task as its mark, avoiding a new allocation per traversal.
func (s *State) walkDependencies(root int, seen map[int]int, match func(int) bool) bool {
	var visit func(int) bool
	visit = func(id int) bool {
		if id == 0 || seen[id] == root || s.Tasks[id] == nil {
			return false
		}
		seen[id] = root
		if match(id) {
			return true
		}
		t := s.Tasks[id]
		if visit(t.Parent) {
			return true
		}
		for _, p := range t.Needs {
			if visit(p) {
				return true
			}
		}
		return false
	}
	return visit(root)
}

// Count the unfinished tasks that depend on each item. A terminal
// snapshot needs one traversal per unfinished task, not one per pair.
func (s *State) dependentCounts() map[int]int {
	seen := make(map[int]int, len(s.Tasks))
	counts := make(map[int]int, len(s.Tasks))
	for id, t := range s.Tasks {
		if t.Done {
			continue
		}
		s.walkDependencies(id, seen, func(parent int) bool {
			if parent != id {
				counts[parent]++
			}
			return false
		})
	}
	return counts
}

func (t *Task) questionOpen() bool { return t.Question != "" && t.Answer == "" }

// Keep the owner first and notify a label only once, including on tasks
// saved before repeated collaborators were normalized.
func distinctLabels(except string, labels []string) []string {
	seen := map[string]bool{"": true, except: true}
	result := []string{}
	for _, label := range labels {
		if !seen[label] {
			result = append(result, label)
			seen[label] = true
		}
	}
	return result
}

func (t *Task) recipients(except string, extra ...string) []string {
	return distinctLabels(except, slices.Concat([]string{t.Owner}, t.Collaborators, extra))
}

// Even without an inbox recipient, retain the event for the project.
func (a *App) taskEvent(tx *sql.Tx, action string, id int, detail string, recipients []string) error {
	if len(recipients) == 0 {
		return a.record(tx, action, id, detail)
	}
	for _, label := range recipients {
		if err := a.event(tx, action, id, detail, label); err != nil {
			return err
		}
	}
	return nil
}

func questionGuidance(id int) string {
	return fmt.Sprintf("Task %[1]d is blocked. Workers cannot start it, claim files, checkpoint or finish. "+
		"Use atc explain %[1]d to review the question and atc task answer %[1]d TEXT to resolve it. "+
		"For nonblocking messages use atc task note %[1]d TEXT.", id)
}

func questionSummary(id int, action string) string {
	verb := "opened"
	if action == "answer" {
		verb = "answered"
	}
	return fmt.Sprintf("Question %s on task %d. Review the current decision and blockers with atc explain %d.", verb, id, id)
}

func (s *State) directBlocker(t *Task) string {
	if t.Landed {
		return "task has already landed"
	}
	if t.questionOpen() {
		return fmt.Sprintf("Open question %q. %s", t.Question, questionGuidance(t.ID))
	}
	for _, p := range t.Needs {
		if !s.Tasks[p].Done {
			return fmt.Sprintf("finish prerequisite task %d", p)
		}
	}
	return ""
}
func (s *State) blocker(t *Task) string {
	if b := s.directBlocker(t); b != "" {
		return b
	}
	return s.ancestryBlocker(t)
}

func (s *State) ancestryBlocker(t *Task) string {
	for _, id := range s.ancestors(t.ID) {
		p := s.Tasks[id]
		if p.Parent != 0 && p.ParentTip != s.Tasks[p.Parent].Tip {
			return fmt.Sprintf("Task %d has a newer parent revision available. Review atc depends %d %d --preview", id, id, p.Parent)
		}
	}
	return ""
}
func (s *State) editing(id int) bool {
	for _, c := range s.Claims {
		if c.Task == id {
			return true
		}
	}
	return false
}
func (s *State) dirty(id int) bool {
	for _, d := range s.Drafts {
		if d.Task == id {
			return true
		}
	}
	return false
}
func (a *App) taskCommand(o options) (M, error) {
	// Inspection and messages must never expire a lease or invalidate
	// verification. Only editing and task mutations process expiry.
	if o.cmd == "task" && len(o.pos) > 0 {
		switch o.pos[0] {
		case "note":
			return a.taskNote(o)
		case "list":
			if err := o.count(1, 1); err != nil {
				return nil, err
			}
			s, err := a.load()
			if err != nil {
				return nil, err
			}
			return M{"tasks": s.Tasks}, nil
		}
	}
	if err := a.expire(); err != nil {
		return nil, err
	}
	switch o.cmd {
	case "start":
		id, err := o.one()
		if err != nil {
			return nil, err
		}
		return a.start(id, o)
	case "stop":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
		return a.release(nil, 0, true)
	case "done":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
		return a.done()
	case "handoff":
		id, err := o.one()
		if err != nil {
			return nil, err
		}
		return a.assign(id, o.get("to"), o.get("note"), true)
	}
	if err := o.count(1, -1); err != nil {
		return nil, err
	}
	switch o.pos[0] {
	case "add":
		if err := o.count(2, 2); err != nil {
			return nil, err
		}
		return a.addTask(o)
	case "assign":
		if err := o.count(2, 2); err != nil {
			return nil, err
		}
		id, err := number(o.pos[1])
		if err != nil {
			return nil, err
		}
		return a.assign(id, first(o.get("to"), o.get("owner")), "", false)
	case "ask", "answer":
		if err := o.count(3, 3); err != nil {
			return nil, err
		}
		id, err := number(o.pos[1])
		if err != nil {
			return nil, err
		}
		text := o.pos[2]
		if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
			return nil, bad("supply nonempty UTF-8 text")
		}
		asking := o.pos[0] == "ask"
		recipients := []string{}
		guidance := fmt.Sprintf("Question on task %d answered. Use atc --as %s explain %d to check for other blockers.", id, a.worker, id)
		if asking {
			guidance = questionGuidance(id)
		}
		err = a.change(func(tx *sql.Tx, s *State) error {
			t, e := s.activeTask(id)
			if e != nil {
				return e
			}
			if asking {
				if t.questionOpen() {
					if t.Question == text {
						guidance += fmt.Sprintf(" This question is already open. The original asker is unchanged and no new notice was sent. Follow up with atc --as %s task note %d TEXT --to LABEL.", a.worker, id)
						return nil
					}
					return conflict("the existing question cannot be replaced. %s", s.blocker(t))
				}
				t.Question = text
				t.AskedBy = a.worker
				t.Answer = ""
				t.Done = false
			} else {
				if !t.questionOpen() {
					return bad("task %d has no open question. Run atc explain %d or send a nonblocking message with atc task note %d TEXT", id, id, id)
				}
				t.Answer = text
			}
			s.Epoch++
			// The author may be outside the team or have handed off
			// the task. Older questions have no recorded author.
			recipients = t.recipients(a.worker, t.AskedBy)
			detail := questionSummary(id, o.pos[0])
			if len(recipients) != 0 {
				guidance += " Notified " + strings.Join(recipients, ", ") + "."
			} else if asking {
				guidance += fmt.Sprintf(" No other assignees were notified. Request a decision with atc --as %s task note %d TEXT --to LABEL.", a.worker, id)
			} else {
				guidance += " No other recipients were notified."
			}
			if !asking && len(recipients) != 0 {
				// The next question replaces both fields on the task. Keep
				// the decision with each recipient's notice.
				detail += fmt.Sprintf(" Question %q  Answer %q", t.Question, t.Answer)
			}
			return a.taskEvent(tx, o.pos[0], id, detail, recipients)
		})
		if err != nil {
			return nil, err
		}
		return M{"id": id, "worker": a.worker, "recipients": recipients,
			"question_open": asking, "guidance": guidance, "_text": guidance + "\n"}, nil
	}
	return nil, bad("task requires add, assign, note, ask, answer or list")
}

// Notes are attributed events. The inbox for a label exists independently of
// any session, so a replacement worker can read a note before starting.
func (a *App) taskNote(o options) (M, error) {
	if err := o.count(3, 3); err != nil {
		return nil, bad("use atc task note ID TEXT [--to LABEL], quoting the message as one argument")
	}
	id, err := number(o.pos[1])
	if err != nil {
		return nil, err
	}
	text, to := o.pos[2], o.get("to")
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return nil, bad("supply nonempty UTF-8 text")
	}
	if o.has("to") && !safeLabel(to) {
		return nil, bad("supply a valid worker label with --to")
	}
	recipients := []string{}
	err = a.tx(func(tx *sql.Tx) error {
		s, err := a.read(tx)
		if err != nil {
			return err
		}
		t, err := s.task(id)
		if err != nil {
			return err
		}
		if a.session != "" {
			if _, err = a.sessionFor(s); err != nil {
				return err
			}
		}
		if to != "" {
			recipients = append(recipients, to)
		} else {
			recipients = t.recipients(a.worker)
		}
		return a.taskEvent(tx, "note", id, text, recipients)
	})
	if err != nil {
		return nil, err
	}
	result := M{"id": id, "worker": a.worker, "recipients": recipients}
	summary := fmt.Sprintf("Task %d note sent to %s.\n", id, strings.Join(recipients, ", "))
	var guidance string
	switch {
	case len(recipients) == 0:
		summary = fmt.Sprintf("Task %d note recorded in events only.\n", id)
		guidance = "No inbox received it. Without --to, only other assignees receive notes. Labels are case-sensitive."
		if a.worker == "lead" {
			guidance += fmt.Sprintf(" Notify a worker with atc --as lead task note %d TEXT --to LABEL.", id)
		} else {
			guidance += fmt.Sprintf(" To notify the default lead, use atc --as %s task note %d TEXT --to lead.", a.worker, id)
		}
	case to != "lead" && strings.EqualFold(to, "lead"):
		guidance = fmt.Sprintf("Labels are case-sensitive. %s and lead have separate inboxes. To notify the default lead, use atc --as %s task note %d TEXT --to lead.", to, a.worker, id)
	}
	if guidance != "" {
		result["guidance"] = guidance
		summary += guidance + "\n"
	}
	result["_text"] = summary
	return result, nil
}

func (a *App) addTask(o options) (M, error) {
	name := strings.TrimSpace(o.pos[1])
	if name == "" || len(name) > 200 || strings.ContainsAny(name, "\r\n") {
		return nil, bad("invalid task name")
	}
	if o.has("question") && strings.TrimSpace(o.get("question")) == "" {
		return nil, bad("supply a nonempty question")
	}
	owner := o.get("owner")
	checks := o.flags["check"]
	if len(checks) == 0 {
		checks = []string{"all"}
	}
	if owner != "" && !safeLabel(owner) {
		return nil, bad("invalid owner")
	}
	for _, w := range o.flags["collaborator"] {
		if !safeLabel(w) {
			return nil, bad("invalid collaborator %q", w)
		}
	}
	for _, profile := range checks {
		if !runner.ValidProfileName(profile) {
			return nil, bad("invalid --check %q. Start with a letter or digit and use up to 128 ASCII letters, digits, dots, underscores or hyphens", profile)
		}
	}
	task := Task{Name: name, Owner: owner, Goal: first(o.get("goal"), name), Acceptance: o.get("acceptance"),
		Collaborators: distinctLabels(owner, o.flags["collaborator"]), Checks: checks, Created: now(), Question: o.get("question")}
	if task.questionOpen() {
		task.AskedBy = a.worker
	}
	for _, arg := range o.flags["path"] {
		p, err := a.repo.PlanningPath(a.cwd, arg)
		if err != nil {
			return nil, bad("expected path: %v", err)
		}
		task.Paths = append(task.Paths, p)
	}
	err := a.change(func(tx *sql.Tx, s *State) error {
		if err := s.blocked(); err != nil {
			return err
		}
		for _, other := range s.Tasks {
			if other.Name == name {
				return conflict("task %q already exists as %d", name, other.ID)
			}
		}
		for _, arg := range o.flags["needs"] {
			id, err := number(arg)
			if err != nil {
				return err
			}
			if _, err = s.task(id); err != nil {
				return err
			}
			if !slices.Contains(task.Needs, id) {
				task.Needs = append(task.Needs, id)
			}
		}
		task.ParentTip = s.Project.Base
		task.ID = len(s.Tasks) + 1
		s.Tasks[task.ID] = &task
		s.Epoch++
		detail := fmt.Sprintf("Created task %d %q.", task.ID, task.Name)
		if task.questionOpen() {
			detail += fmt.Sprintf(" Open question. Review it with atc explain %d.", task.ID)
		}
		return a.taskEvent(tx, "task", task.ID, detail, task.recipients(""))
	})
	if err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("Task %d  %s  %s\n", task.ID, display(name), owner)
	m := M{"id": task.ID, "task": task}
	if task.questionOpen() {
		guidance := questionGuidance(task.ID)
		m["guidance"] = guidance
		summary += guidance + "\n"
	}
	m["_text"] = summary
	return m, nil
}

// A manual reservation or a running quick command also keeps the session
// on its task. Give the worker the same advice on the board and at start.
func (s *State) switchBlocker(se *Session) string {
	if se != nil {
		for _, c := range s.Claims {
			if c.Session == se.ID {
				return fmt.Sprintf("Review task %d with atc --as %s status --mine. Checkpoint finished edits and release existing claims before switching sessions. Let active tools finish first.", se.Task, se.Worker)
			}
		}
	}
	return ""
}

func (a *App) start(id int, o options) (M, error) {
	var task *Task
	var session *Session
	var reopened bool
	var trusted, integration string
	var last *Receipt
	drafts := []Draft{}
	claims := []string{}
	err := a.change(func(tx *sql.Tx, s *State) error {
		if s.Tasks[id] == nil {
			return bad("unknown task %d. Find your assignments with atc --as %s next --mine", id, a.worker)
		}
		t, e := s.activeTask(id)
		if e != nil {
			return e
		}
		if s.Pending != "" && t.Owner == "" {
			return s.blocked()
		}
		if t.Owner == "" {
			t.Owner = a.worker
			t.Collaborators = distinctLabels(a.worker, t.Collaborators)
			s.Epoch++
		}
		if !t.allowed(a.worker) {
			return conflict("task %d belongs to %s. Request a handoff with atc --as %s task note %d TEXT --to %s", id, t.Owner, a.worker, id, t.Owner)
		}
		if b := s.blocker(t); b != "" {
			return conflict("%s", b)
		}
		se := s.Sessions[a.worker]
		if a.session != "" && (se == nil || a.session != se.ID) {
			return conflict("stale worker session")
		}
		if se == nil || se.Task != id || o.has("new") {
			if msg := s.switchBlocker(se); msg != "" {
				return conflict("%s", msg)
			}
			if se == nil || o.has("new") {
				pending := ""
				if se != nil {
					pending = replacementPrefix + se.ID
				}
				se = &Session{ID: uuid(), Worker: a.worker, Client: first(o.get("client"), "shell"), Generation: s.serial(), Task: id}
				if _, e = tx.Exec("UPDATE bindings SET session=? WHERE worker=? AND session=?", se.ID, a.worker, pending); e != nil {
					return e
				}
			} else {
				// The same client may move between tasks without transferring
				// its session token to a different client.
				se.Task = id
				se.Generation = s.serial()
			}
			s.Sessions[a.worker] = se
		}
		se.Heartbeat = now()
		if t.Done {
			reopened = true
			t.Done = false
			s.Epoch++
		}
		task, session, trusted = t, se, s.Project.Trusted
		integration = s.Integration
		for path, c := range s.Claims {
			if c.Session == se.ID && c.Task == id {
				claims = append(claims, path)
			}
		}
		for _, d := range s.Drafts {
			if d.Task == id {
				drafts = append(drafts, *d)
			}
		}
		if last, e = latestFailure(tx, t, trusted); e != nil {
			return e
		}
		return a.record(tx, "start", id, "session "+short(se.ID))
	})
	if err != nil {
		return nil, err
	}
	// File and policy inspection belongs outside the SQLite transaction.
	// This is guidance only. The claim and quick commands check again.
	slices.Sort(claims)
	slices.SortFunc(drafts, func(l, r Draft) int { return strings.Compare(l.Path, r.Path) })
	var paths []string
	baselines := map[string]gitstore.Entry{}
	for i, d := range drafts {
		drafts[i].Review = d.needsReview(session, d.Observed)
		if !drafts[i].Review {
			paths = append(paths, d.Path)
			baselines[d.Path] = d.Baseline
		}
	}
	view, viewErr := a.repo.ComparisonView(integration, paths, baselines)
	for i, d := range drafts {
		if d.Review || viewErr != nil {
			drafts[i].Review = true
			continue
		}
		current, e := view.Capture(d.Path, false)
		drafts[i].Review = e != nil || d.needsLiveReview(session, current)
	}
	cfg, err := runner.Load(a.repo.Root)
	quick, issue := quickAvailability(cfg, trusted, err)
	// Both paths are absolute and canonical after discovery. A location
	// hint must never turn an already committed start into a failure.
	subdir, _ := filepath.Rel(a.repo.Root, a.cwd)
	return startSummary(task, session, claims, drafts, last, quick, issue, reopened, subdir), nil
}
func (a *App) assign(id int, to, note string, handoff bool) (M, error) {
	if !safeLabel(to) {
		return nil, bad("supply --to WORKER")
	}
	m := M{}
	err := a.change(func(tx *sql.Tx, s *State) error {
		if err := s.blocked(); err != nil {
			return err
		}
		t, e := s.activeTask(id)
		if e != nil {
			return e
		}
		// An assignment retry does not imply a new handoff. The recipient
		// may already have started, claimed work or completed the task.
		if !handoff && t.Owner == to {
			m["task"] = t
			m["_text"] = fmt.Sprintf("Task %d already belongs to %s. Assignment unchanged.\n", id, to)
			return nil
		}
		if handoff {
			se, e := a.sessionFor(s)
			if e != nil {
				return e
			}
			if se.Task != id || a.worker != t.Owner {
				return conflict("only the active owner can hand off task %d. Review the assignment with atc --as %s explain %d", id, a.worker, id)
			}
			if to == a.worker {
				return conflict("you already own task %d. Hand off to a different worker. To replace your own session, resolve active claims and use atc --as %s start %d --new from a fresh client", id, a.worker, id)
			}
		}
		if s.editing(id) {
			return conflict("release claims on task %d before changing owners. Inspect the whole team's claims with atc --as %s explain %d and ask each holder to finish or release their work", id, a.worker, id)
		}
		old := t.Owner
		t.Owner = to
		t.Note = note
		t.Done = false
		t.Collaborators = slices.DeleteFunc(t.Collaborators, func(w string) bool { return w == to || w == old })
		// A collaborator may already be bound to a native client, even
		// when promoted to owner. Keep that binding, but fence off reads
		// and claim attempts that began under the previous assignment.
		for worker, se := range s.Sessions {
			if se.Task != id {
				continue
			}
			if t.allowed(worker) {
				se.Generation = s.serial()
			} else {
				delete(s.Sessions, worker)
			}
		}
		for _, d := range s.Drafts {
			if d.Task == id {
				d.Review = true
				d.Reason = "handoff"
				d.Generation = s.serial()
				d.Worker = to
			}
		}
		s.Epoch++
		m["task"] = t
		m["_text"] = fmt.Sprintf("Task %d assigned to %s. A notice was sent to their inbox.\n", id, to)
		detail := fmt.Sprintf("Task %d assigned to you", id)
		if old != "" {
			detail += " from " + old
		}
		if s.blocker(t) != "" {
			detail += fmt.Sprintf(". Review blockers with atc --as %s explain %d.", to, id)
		} else if blocked := s.switchBlocker(s.Sessions[to]); blocked != "" {
			detail += ". " + blocked
		} else {
			detail += fmt.Sprintf(". Run atc --as %s start %d.", to, id)
		}
		if s.dirty(id) {
			detail += " After starting, use read FILE once per path, then claim --review FILE... for the group."
		}
		if err := a.event(tx, "handoff", id, detail, to); err != nil {
			return err
		}
		for _, worker := range t.recipients(to, old) {
			if worker == a.worker {
				continue
			}
			notice := fmt.Sprintf("Task %d now belongs to %s. Review the change with atc --as %s explain %d.", id, to, worker, id)
			if err := a.event(tx, "handoff", id, notice, worker); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}
func (a *App) done() (M, error) {
	m := M{}
	err := a.change(func(tx *sql.Tx, s *State) error {
		if err := s.blocked(); err != nil {
			return err
		}
		se, err := a.sessionFor(s)
		if err != nil {
			return err
		}
		t := s.Tasks[se.Task]
		if s.editing(t.ID) || s.dirty(t.ID) {
			return conflict("resolve all claims and drafts on task %d before done. Review the whole task with atc --as %s explain %d. Checkpoint finished edits, release unused claims and coordinate remaining work with teammates", t.ID, a.worker, t.ID)
		}
		if b := s.blocker(t); b != "" {
			return conflict("%s", b)
		}
		if t.Tip == "" {
			return conflict("task %d has no checkpoint. Claim files with atc --as %s claim FILE... before editing, then review and checkpoint your changes. If no edits are needed, tell the lead", t.ID, a.worker)
		}
		m["id"] = t.ID
		m["tip"] = t.Tip
		m["_text"] = fmt.Sprintf("Task %d complete at %s. Review still required.\n", t.ID, short(t.Tip))
		if t.Done {
			return nil
		}
		t.Done = true
		s.Epoch++
		return a.record(tx, "done", t.ID, t.Tip)
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

type Event struct {
	Seq       int64  `json:"seq"`
	At        int64  `json:"at"`
	Worker    string `json:"worker"`
	Action    string `json:"action"`
	Task      int    `json:"task,omitempty"`
	Detail    string `json:"detail"`
	Recipient string `json:"recipient,omitempty"`
}

func limit(o options) (int, error) {
	if !o.has("limit") {
		return 100, nil
	}
	n, e := o.num("limit")
	if e != nil || n > 1000 {
		return 0, bad("limit must be 1..1000")
	}
	return n, nil
}
func (a *App) events(o options) (M, error) {
	if err := o.count(0, 0); err != nil {
		return nil, err
	}
	after := int64(0)
	if o.has("after") {
		var err error
		after, err = strconv.ParseInt(o.get("after"), 10, 64)
		if err != nil || after < 0 {
			return nil, bad("expected a non-negative event sequence")
		}
	}
	n, err := limit(o)
	if err != nil {
		return nil, err
	}
	if o.has("ack") {
		if o.has("after") || o.has("limit") {
			return nil, bad("use inbox --ack SEQ on its own to acknowledge one notice")
		}
		seq, err := o.num("ack")
		if err != nil {
			return nil, err
		}
		err = a.tx(func(tx *sql.Tx) error {
			if _, err := a.read(tx); err != nil {
				return err
			}
			res, err := tx.Exec("UPDATE events SET ack=COALESCE(ack,?) WHERE recipient=? AND seq=?", now(), a.worker, seq)
			if err != nil {
				return err
			}
			if count, err := res.RowsAffected(); err != nil {
				return err
			} else if count != 1 {
				return bad("no notice %d for %s. Use the sequence number in atc --as %s inbox", seq, a.worker, a.worker)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return M{"acknowledged": seq, "_text": fmt.Sprintf("Acknowledged notice %d for %s.\n", seq, a.worker)}, nil
	}
	query := "SELECT seq,at,worker,action,task,detail,recipient FROM events WHERE seq>?"
	params := []any{after}
	if o.cmd == "inbox" {
		query += " AND recipient=? AND ack IS NULL"
		params = append(params, a.worker)
	}
	rows, err := a.db.Query(query+" ORDER BY seq LIMIT ?", append(params, n+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	var b strings.Builder
	more := false
	for rows.Next() {
		if len(events) == n {
			more = true
			break
		}
		var e Event
		if err = rows.Scan(&e.Seq, &e.At, &e.Worker, &e.Action, &e.Task, &e.Detail, &e.Recipient); err != nil {
			return nil, err
		}
		// Only the addressed inbox shows the decision. Keep the project
		// event stream at its previous level of detail.
		if o.cmd == "events" && e.Action == "answer" {
			e.Detail = questionSummary(e.Task, e.Action)
		}
		events = append(events, e)
		after = e.Seq
		detail := display(e.Detail)
		if e.Action == "note" {
			// Keep exact text as data in JSON, and quote all teammate text in the terminal.
			detail = fmt.Sprintf("task %d  %q", e.Task, e.Detail)
			if e.Recipient != "" {
				detail = fmt.Sprintf("task %d to %s  %q", e.Task, display(e.Recipient), e.Detail)
			}
		}
		fmt.Fprintf(&b, "%d  %-12s %-10s %s\n", e.Seq, e.Worker, e.Action, detail)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A replacement may have started since open. Close even a partial
	// page before checking the binding so we see the latest snapshot
	// without holding a writer reservation while listing notices.
	if a.session != "" {
		if _, err := a.load(); err != nil {
			return nil, err
		}
	}
	if more && o.cmd == "inbox" {
		fmt.Fprintf(&b, "More unread messages. Continue with atc --as %s inbox --after %d --limit %d\n", a.worker, after, n)
	}
	if len(events) == 0 && o.cmd == "inbox" {
		fmt.Fprintf(&b, "No unread notices for %s", a.worker)
		if after != 0 {
			fmt.Fprintf(&b, " after sequence %d", after)
		}
		b.WriteString(".\n")
	}
	reply := M{"events": events, "after": after, "more": more, "_text": b.String()}
	if more && o.cmd == "events" && !o.has("watch") {
		reply["_notice"] = fmt.Sprintf("More events available. Continue with atc --as %s events --after %d --limit %d\n", a.worker, after, n)
	}
	return reply, nil
}
