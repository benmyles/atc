package atc

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/restoreio"
)

type Checkpoint struct {
	Task       int            `json:"task"`
	Number     int            `json:"number"`
	Commit     string         `json:"commit"`
	Tree       string         `json:"tree"`
	Previous   string         `json:"previous"`
	Parent     string         `json:"parent_tip"`
	ParentTask int            `json:"parent_task,omitempty"`
	Base       string         `json:"base"`
	Worker     string         `json:"worker"`
	Session    string         `json:"session,omitempty"`
	Operation  string         `json:"operation"`
	Message    string         `json:"message"`
	Action     string         `json:"action"`
	Source     string         `json:"source,omitempty"`
	Paths      []string       `json:"paths"`
	At         int64          `json:"at"`
	Members    map[int]string `json:"members"`
}

// Keep the private commit format identical during publication and recovery.
// A branch replay has always omitted the session trailer.
func (cp Checkpoint) gitMessage() string {
	message := fmt.Sprintf("%s\n\nATC-Task: %d.%d\nATC-Worker: %s", cp.Message, cp.Task, cp.Number, cp.Worker)
	if cp.Action != "restack" {
		message += "\nATC-Session: " + cp.Session
	}
	return message + "\nATC-Operation: " + cp.Operation
}

type proposal struct {
	Action           string                       `json:"action"`
	Identity         string                       `json:"identity"`
	Worker           string                       `json:"worker"`
	Session          string                       `json:"session,omitempty"`
	Generation       int64                        `json:"generation"`
	Base             string                       `json:"base"`
	Index            string                       `json:"index"`
	Integration      string                       `json:"integration"`
	Task             int                          `json:"task,omitempty"`
	Current          string                       `json:"current,omitempty"`
	Parent           int                          `json:"parent,omitempty"`
	ParentTip        string                       `json:"parent_tip,omitempty"`
	PinnedAncestors  map[int]string               `json:"pinned_ancestors,omitempty"`
	Via              string                       `json:"via,omitempty"`
	CurrentParentTip string                       `json:"current_parent_tip,omitempty"`
	FollowUp         string                       `json:"follow_up,omitempty"`
	Source           string                       `json:"source,omitempty"`
	Paths            []string                     `json:"paths,omitempty"`
	Leases           map[string]int64             `json:"leases,omitempty"`
	MoveSources      map[string][]draftOrigin     `json:"move_sources,omitempty"`
	Before           map[string]gitstore.Captured `json:"before,omitempty"`
	Proposed         map[string]gitstore.Captured `json:"proposed,omitempty"`
	Affected         []int                        `json:"affected,omitempty"`
	Anchors          []int                        `json:"anchors,omitempty"`
	Branch           []branchChange               `json:"branch,omitempty"`
	Reconcile        *reconciliation              `json:"reconcile,omitempty"`
}

type intent struct {
	ID          string           `json:"id"`
	Plan        proposal         `json:"plan"`
	Message     string           `json:"message"`
	NewTip      string           `json:"new_tip,omitempty"`
	Integration string           `json:"new_integration,omitempty"`
	Checkpoint  *Checkpoint      `json:"checkpoint,omitempty"`
	Restacked   []Checkpoint     `json:"checkpoints,omitempty"`
	Timings     map[string]int64 `json:"timings"`
}

func (o options) signature() string {
	flags := map[string][]string{}
	for k, v := range o.flags {
		if k != "json" && k != "request-id" && k != "as" {
			flags[k] = v
		}
	}
	return digest([]any{o.cmd, o.pos, flags})
}
func (a *App) previous(id string, o options) (M, error) {
	if id == "" {
		return nil, nil
	}
	var action, worker, args, phase string
	var saved, raw []byte
	err := a.db.QueryRow("SELECT action,worker,args,phase,intent,result FROM operations WHERE id=?", id).Scan(&action, &worker, &args, &phase, &saved, &raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if action != o.cmd || worker != a.worker || args != o.signature() {
		return nil, conflict("request ID %s was used with different arguments or worker", id)
	}
	if phase == "aborted" {
		if action == "export" || action == "publish" {
			return nil, conflict("%s request ID %s was retired. Inspect the actual target and do not retry automatically. Any further action requires separate approval", action, id)
		}
		return nil, conflict("%s request ID %s was retired. Inspect the current state and review a fresh preview before using a new request ID", action, id)
	}
	if phase != "done" {
		return nil, conflict("operation %s is %s. Inspect atc recover --preview before any further action", id, phase)
	}
	var result M
	if json.Unmarshal(raw, &result) != nil || result["operation"] != id {
		return nil, inconsistent("incomplete saved result for operation " + id + ". Do not retry automatically")
	}
	if action == "export" || action == "publish" {
		err = a.checkDeliveryReply(id, action, saved, raw)
	} else {
		err = a.checkHistoryReply(id, o, saved, raw)
	}
	if err != nil {
		return nil, err
	}
	if action == "restore" {
		if err = restoreio.Finish(a.repo, digest(id)); err != nil {
			return result, err
		}
	}
	return result, nil
}
func (a *App) reserve(o options, snapshot *State, id string, data any, paths []string, validate func(*State) error) error {
	return a.change(func(tx *sql.Tx, s *State) error {
		if err := s.blocked(); err != nil {
			return err
		}
		if s.Generation != snapshot.Generation || s.Integration != snapshot.Integration || s.Project.Index != snapshot.Project.Index {
			return conflict("stale generation or protected index")
		}
		if err := validate(s); err != nil {
			return err
		}
		s.Pending = id
		s.Reserved = paths
		s.Epoch++
		_, err := tx.Exec("INSERT INTO operations(id,action,worker,args,phase,intent,at) VALUES(?,?,?,?,'intent',?,?)", id, o.cmd, a.worker, o.signature(), encode(data), now())
		return err
	})
}
func (a *App) phase(id, phase string, data any) error {
	res, err := a.db.Exec("UPDATE operations SET phase=?,intent=? WHERE id=? AND phase NOT IN ('done','aborted')", phase, encode(data), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return conflict("operation reservation changed")
	}
	return nil
}
func endOperation(tx *sql.Tx, s *State, id, phase string, result M) error {
	if s.Pending != id {
		return conflict("operation reservation changed")
	}
	res, err := tx.Exec("UPDATE operations SET phase=?,result=? WHERE id=? AND phase NOT IN ('done','aborted')", phase, encode(result), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return conflict("operation changed during publication")
	}
	s.Pending = ""
	s.Reserved = nil
	s.Epoch++
	return nil
}
func (a *App) abort(id string, cause error) error {
	err := a.change(func(tx *sql.Tx, s *State) error {
		if err := endOperation(tx, s, id, "aborted", M{"aborted": true}); err != nil {
			return err
		}
		return a.record(tx, "aborted", 0, id)
	})
	if err != nil {
		return fmt.Errorf("operation %s needs recovery after %v: %w", id, cause, err)
	}
	return cause
}

// This command already holds the history lock and reserved this exact ID.
// A concurrent stop can invalidate its session. It must still close its
// own rejected intent after a known failure before publication. This
// never admits work, modifies leases or decides an ambiguous recovery.
func (a *App) discardPreparation(id string, cause error) error {
	journal := *a
	journal.session = ""
	return journal.abort(id, cause)
}
func (a *App) historyCommand(o options) (M, error) {
	if o.cmd == "checkpoint" {
		if o.has("preview") && o.has("apply") {
			return nil, bad("choose --preview or --apply")
		}
		if !o.has("preview") && strings.TrimSpace(o.get("message")) == "" {
			if o.has("apply") {
				return nil, bad("provide a checkpoint message with -m MESSAGE on the --apply command. Repeat the same paths you previewed")
			}
			return nil, bad("use checkpoint --preview --json to review, or provide a checkpoint message with -m MESSAGE to save")
		}
	} else if err := o.approval(); err != nil {
		return nil, err
	}
	if len(o.get("message")) > 4096 {
		return nil, bad("message exceeds 4096 bytes")
	}
	l, err := a.historyLock()
	if err != nil {
		return nil, err
	}
	defer l.close()
	if !o.has("preview") {
		if m, err := a.previous(o.get("request-id"), o); err != nil || m != nil {
			return m, err
		}
	}
	s, err := a.load()
	if err != nil {
		return nil, err
	}
	if err = s.blocked(); err != nil {
		return nil, err
	}
	if err = a.verifyHistory(s); err != nil {
		return nil, err
	}
	if o.cmd != "reconcile" {
		if err = a.checkBase(s); err != nil {
			return nil, err
		}
	}
	p := proposal{Action: o.cmd, Identity: s.Project.Identity, Worker: a.worker, Generation: s.Generation, Base: s.Project.Base, Index: s.Project.Index, Integration: s.Integration}
	switch o.cmd {
	case "checkpoint":
		err = a.planCheckpoint(s, o, &p)
	case "depends":
		err = a.planDepends(s, o, &p)
	case "restack":
		err = a.planRestack(s, o, &p)
	case "restore":
		err = a.planRestore(s, o, &p)
	case "reconcile":
		err = a.planReconcile(s, o, &p)
	}
	if err != nil {
		return nil, err
	}
	if p.Action == "checkpoint" || p.Action == "restore" || p.Action == "depends" && s.Tasks[p.Task].Tip != "" {
		if err := a.checkStaleComposition(s, &p); err != nil {
			return nil, err
		}
	}
	key := digest(p)
	if o.has("preview") {
		return M{"plan": key, "review": p}, nil
	}
	if o.has("apply") && o.get("apply") != key {
		if o.cmd == "checkpoint" {
			return nil, conflict("stale checkpoint preview. Review atc --as %s diff --mine, then save and review a fresh checkpoint --preview --json. Use the same paths and worker on both preview and apply", a.worker)
		}
		return nil, conflict("stale %s preview. Repeat the same worker and arguments with --preview --json and review the new plan before applying", o.cmd)
	}
	id := first(o.get("request-id"), uuid())
	it := &intent{ID: id, Plan: p, Message: first(o.get("message"), historyMessage(p)), Timings: map[string]int64{}}
	var reserve []string
	if p.Action == "restore" || p.Action == "checkpoint" {
		reserve = p.reviewedPaths()
	}
	if err = a.reserve(o, s, id, it, reserve, p.validate); err != nil {
		return nil, err
	}
	fault("history-intent")
	if err = a.build(s, it); err != nil {
		if errors.Is(err, gitstore.ErrConflict) {
			err = conflict("%v; integration unchanged, inspect contributions", err)
		}
		return nil, a.discardPreparation(id, err)
	}
	if err = a.phase(id, "pinned", it); err != nil {
		return nil, pendingOperationError(id, false, err)
	}
	fault("history-pinned")
	return a.commitIntent(it, false)
}

func historyMessage(p proposal) string {
	switch p.Action {
	case "restack":
		if len(p.Anchors) > 1 {
			return fmt.Sprintf("Restack descendants of tasks %v", p.Anchors)
		}
		return fmt.Sprintf("Restack descendants of task %d", p.Task)
	case "depends":
		if p.Via != "" {
			return fmt.Sprintf("Restack task %d through checkpoint %s", p.Task, p.Via)
		}
		return fmt.Sprintf("Restack task %d on task %d", p.Task, p.Parent)
	case "restore":
		return "Restore " + p.Source
	}
	return "Reconcile live base and index"
}
func (p *proposal) validate(s *State) error {
	return p.validateAt(s, false)
}

// A restore already writing live files must be able to finish the journal
// when a planning prerequisite is reopened. Further work will see that
// blocker. Until the live write starts we can still reject the candidate.
func (p *proposal) validateAt(s *State, writing bool) error {
	if p.Generation != s.Generation || p.Base != s.Project.Base || p.Integration != s.Integration || p.Index != s.Project.Index || p.Identity != s.Project.Identity {
		return conflict("stale history generation")
	}
	if p.Action == "reconcile" {
		if len(s.Claims) != 0 {
			return conflict("release all claims before reconciliation")
		}
		if p.Reconcile != nil && p.Reconcile.DraftVersion != s.draftVersion() {
			return conflict("draft ownership changed during reconciliation")
		}
		return nil
	}
	t := s.Tasks[p.Task]
	if t == nil || t.head() != p.Current {
		return conflict("task changed during review")
	}
	switch p.Action {
	case "restack":
		return p.validateBranch(s)
	case "checkpoint":
		se := s.Sessions[p.Worker]
		if se == nil || se.ID != p.Session || se.Task != p.Task || !t.allowed(p.Worker) {
			return conflict("worker session changed")
		}
		if b := s.blocker(t); b != "" {
			return conflict("%s", b)
		}
		for path, gen := range p.Leases {
			c := s.Claims[path]
			if c == nil || c.Generation != gen || c.Session != p.Session || c.Task != p.Task || c.Expires <= now() || c.Baseline != p.Before[path].Entry || c.MoveGroup != 0 {
				return conflict("claim expired or changed on %q", path)
			}
			for _, origin := range p.MoveSources[path] {
				if !origin.ownedBy(c) || !slices.Contains(s.DraftOrigins[path], origin) {
					return conflict("moved draft ownership changed at %q. Review both paths again", path)
				}
			}
		}
	case "depends":
		if t.Landed || t.questionOpen() {
			return conflict("%s", s.blocker(t))
		}
		if s.Tasks[p.Parent] == nil || s.Tasks[p.Parent].Tip != first(p.CurrentParentTip, p.ParentTip) || s.depends(p.Parent, p.Task) {
			return conflict("parent changed or cycle detected")
		}
		parent := s.Tasks[p.Parent]
		if p.Via != "" && (p.CurrentParentTip == "" || p.PinnedAncestors == nil || !s.siblingUses(t, p.ParentTip)) {
			return conflict("the reviewed intermediate checkpoint is no longer shared. Preview the dependency again")
		}
		if p.PinnedAncestors != nil {
			if t.Parent != p.Parent || t.Tip == "" || t.ParentTip == p.ParentTip || p.PinnedAncestors[p.Parent] != p.ParentTip || p.PinnedAncestors[t.ID] != "" {
				return conflict("intermediate restack changed. Preview the current dependency again")
			}
			if b := s.directBlocker(parent); b != "" {
				return conflict("parent: %s", b)
			}
		} else if b := s.blocker(parent); b != "" {
			return conflict("parent: %s", b)
		}
	case "restore":
		if !writing {
			if b := s.blocker(t); b != "" {
				return conflict("%s", b)
			}
		}
		for _, path := range p.Paths {
			if held(s, path) != nil || s.Drafts[path] != nil {
				return conflict("live draft or active claim at %q", path)
			}
		}
	}
	return nil
}

func (a *App) planCheckpoint(s *State, o options, p *proposal) error {
	se, err := a.sessionFor(s)
	if err != nil {
		return err
	}
	t := s.Tasks[se.Task]
	if b := s.blocker(t); b != "" {
		return conflict("%s", b)
	}
	paths, err := a.paths(o.pos, nil)
	if err != nil {
		return err
	}
	cs, err := a.owned(s, paths, 0)
	if err != nil {
		return err
	}
	selected := map[string]*Claim{}
	unchanged := map[string]gitstore.Captured{}
	p.Proposed = map[string]gitstore.Captured{}
	p.Before = map[string]gitstore.Captured{}
	p.Leases = map[string]int64{}
	p.Task = t.ID
	p.Session = se.ID
	p.Current = t.head()
	p.Parent = t.Parent
	p.ParentTip = t.ParentTip
	total := 0
	var hasAdd, hasDelete bool
	for _, c := range cs {
		if c.Resource {
			continue
		}
		if c.MoveGroup != 0 {
			return conflict("interrupted move group %d includes %q. Preserve your edits, release the remaining claims in this group, then read and reclaim all its paths with claim --review", c.MoveGroup, c.Path)
		}
		path := c.Path
		if _, ok := s.Project.Preexisting[path]; ok {
			return conflict("protected pre-existing change at %q", path)
		}
		f, e := a.repo.MoveCapture(path, false)
		if e != nil {
			return conflict("%v", e)
		}
		if f.Pointer {
			// Bind an unchanged ordinary source before selecting move
			// leases, even if the destination contains just a pointer.
			if f.OID != c.Baseline.OID && f.LFS.FitsOrdinaryFile() {
				f.Alternate, e = a.repo.PointerMoveOID(*f.LFS)
			} else {
				e = a.repo.CheckLFSPointer(path, *f.LFS)
			}
			if e != nil {
				return conflict("cannot verify pointer at %q: %v", path, e)
			}
		}
		if f.Entry == c.Baseline {
			if len(o.pos) != 0 || len(s.DraftOrigins[path]) != 0 {
				f.Data = nil
				unchanged[path] = f
			}
			continue
		}
		total += len(f.Data)
		if total > 256<<20 {
			return bad("selection exceeds 256 MiB; split the checkpoint")
		}
		if c.Baseline.OID == "" {
			hasAdd = true
		}
		if f.OID == "" {
			hasDelete = true
		}
		selected[path] = c
		p.Paths = append(p.Paths, path)
		p.Proposed[path] = f
		p.Before[path] = gitstore.Captured{Entry: c.Baseline}
		p.Leases[path] = c.Generation
	}
	if err := p.bindMoveSources(s, unchanged, len(o.pos) != 0); err != nil {
		return err
	}
	for path := range p.MoveSources {
		selected[path] = s.Claims[path]
	}
	if len(p.Paths) == 0 {
		if s.dirty(t.ID) {
			return conflict("nothing changed in your active claims. Inspect atc diff --task %d --live. Read and reclaim any released drafts with claim --review before checkpointing", t.ID)
		}
		return conflict("nothing changed in your active claims. Inspect atc --as %s status --mine and claim each file before editing", a.worker)
	}
	if err := a.unselectedMoves(s, p); err != nil {
		return err
	}
	if hasAdd || hasDelete {
		for path, c := range s.Claims {
			if c.Task != t.ID || c.Resource || selected[path] != nil {
				continue
			}
			f, e := a.repo.Capture(path)
			if e != nil {
				return e
			}
			if hasAdd && c.Baseline.OID != "" && f.OID == "" || hasDelete && c.Baseline.OID == "" && f.OID != "" {
				return conflict("ambiguous rename; select both changed paths including %q", path)
			}
		}
		for path, d := range s.Drafts {
			if d.Task == t.ID && (hasAdd && d.Baseline.OID != "" && d.Observed.OID == "" || hasDelete && d.Baseline.OID == "" && d.Observed.OID != "") {
				return conflict("ambiguous rename with draft %q; reclaim both paths", path)
			}
		}
	}
	reviewed := p.reviewedPaths()
	if err = a.repo.CheckPaths(reviewed); err != nil {
		return conflict("%v", err)
	}
	if err = a.repo.CheckIndex(p.Base, reviewed); err != nil {
		return conflict("%v", err)
	}
	local, err := a.repo.Entries(p.Current, reviewed)
	if err != nil {
		return err
	}
	integrated, err := a.repo.Entries(p.Integration, reviewed)
	if err != nil {
		return err
	}
	for _, path := range reviewed {
		if local[path] != integrated[path] || integrated[path] != selected[path].Baseline {
			if id := a.contributingParent(s, p, path, integrated); id != 0 {
				return conflict("different task baseline at %q. Compare atc --as %s diff --mine with atc diff --task %d. If you need that work, ask the lead to review atc depends %d %d --preview. Otherwise hand off the draft or separate the edits", path, p.Worker, id, p.Task, id)
			}
			return conflict("different task baseline at %q. Preserve the draft and review atc --as %s diff --mine and atc history with the lead. Consider a dependency, handoff or separate edits", path, p.Worker)
		}
	}
	// A live rule can make a retained LFS path look ordinary even for
	// a new file. Reject that selection before offering a plan or writing
	// private objects. Selected rules are checked during composition.
	for _, rev := range slices.Compact([]string{p.Current, p.Integration}) {
		if err := a.repo.CheckCheckpointTracking(rev, p.Proposed); err != nil {
			return conflict("review the proposed Git attributes and selection: %v", err)
		}
	}
	return nil
}

// Suggest a first parent only for a new independent task. It must
// contribute the conflicting path and match every selected baseline.
// An existing stack would require reviewing what a replay might drop.
func (a *App) contributingParent(s *State, p *proposal, path string, integrated map[string]gitstore.Entry) int {
	if p.Parent != 0 || s.Tasks[p.Task].Tip != "" {
		return 0
	}
	for name, before := range p.Before {
		if integrated[name] != before.Entry {
			return 0
		}
	}
	paths := p.reviewedPaths()
	for _, id := range s.order() {
		parent := s.Tasks[id]
		if parent.Tip == "" || s.blocker(parent) != "" || s.depends(id, p.Task) {
			continue
		}
		files, err := a.repo.Entries(parent.Tip, paths)
		if err != nil || !maps.Equal(files, integrated) {
			continue
		}
		old, err := a.repo.Entries(parent.ParentTip, []string{path})
		if err == nil && old[path] != integrated[path] {
			return id
		}
	}
	return 0
}

func (a *App) build(s *State, it *intent) error {
	p := &it.Plan
	if p.Action == "reconcile" {
		return a.buildReconcile(s, it)
	}
	if p.Action == "restack" {
		return a.buildBranch(s, it)
	}
	t := s.Tasks[p.Task]
	cp := &Checkpoint{Task: p.Task, Number: t.Number + 1, Base: p.Base, Parent: p.ParentTip, ParentTask: p.Parent,
		Worker: p.Worker, Session: p.Session, Operation: it.ID, Message: it.Message, Action: p.Action, Source: p.Source,
		Paths: p.Paths, At: now(), Previous: p.Current}
	message := cp.gitMessage()
	var err error
	started := time.Now()
	if p.Action == "depends" {
		if t.Tip != "" {
			it.NewTip, err = a.repo.Replay(t.ParentTip, t.Tip, p.ParentTip, message)
			cp.Previous = p.ParentTip
			cp.Source = t.Tip
		}
	} else {
		it.NewTip, err = a.repo.Commit(p.Current, p.Proposed, message)
	}
	if err != nil {
		return err
	}
	it.Timings["commit"] = time.Since(started).Milliseconds()
	t.Tip = it.NewTip
	started = time.Now()
	it.Integration, err = a.repo.Compose(p.Base, s.tips())
	if err != nil {
		return err
	}
	it.Timings["compose"] = time.Since(started).Milliseconds()
	if p.Action == "depends" {
		paths, e := a.repo.DiffPaths(p.Integration, it.Integration)
		if e != nil {
			return e
		}
		if len(paths) != 0 {
			return conflict("restack changes the live projection at %q; explicit reconciliation required", paths[0])
		}
	} else if err = a.repo.Validate(p.Integration, it.Integration, p.Proposed); err != nil {
		return conflict("unexpected integration scope: %v", err)
	}
	if p.Action == "restore" && it.Integration != it.NewTip {
		if err = a.checkRestoreProjection(it.Integration, p.Proposed); err != nil {
			return err
		}
	}
	started = time.Now()
	if it.NewTip != "" {
		if err = a.repo.Pin(it.NewTip); err != nil {
			return err
		}
		cp.Commit = it.NewTip
		cp.Tree, err = a.repo.Tree(it.NewTip)
		if err != nil {
			return err
		}
		switch {
		case p.PinnedAncestors != nil:
			cp.Members = maps.Clone(p.PinnedAncestors)
		case p.Action == "depends":
			cp.Members = taskMembers(s, p.Parent)
		default:
			cp.Members = taskMembers(s, p.Task)
		}
		cp.Members[p.Task] = it.NewTip
		it.Checkpoint = cp
	}
	if it.Integration != it.NewTip {
		if err = a.repo.Pin(it.Integration); err != nil {
			return err
		}
	}
	it.Timings["pin"] = time.Since(started).Milliseconds()
	return nil
}
func taskMembers(s *State, id int) map[int]string {
	members := map[int]string{}
	for _, task := range s.ancestors(id) {
		members[task] = s.Tasks[task].Tip
	}
	return members
}

func (it *intent) preparedPins() []string {
	ids := []string{it.Integration}
	if it.NewTip != "" {
		ids = append(ids, it.NewTip)
	}
	for _, cp := range it.Restacked {
		ids = append(ids, cp.Commit)
	}
	return ids
}

func (p *proposal) restoreChanges() []restoreio.Change {
	changes := make([]restoreio.Change, 0, len(p.Paths))
	for _, path := range p.Paths {
		changes = append(changes, restoreio.Change{Path: path, Before: p.Before[path], After: p.Proposed[path].Entry, LFS: p.Proposed[path].LFS})
	}
	return changes
}

// A Git blob can be literal text in one tree and an LFS pointer in another.
// Verify the representation and payload metadata used on each side of a
// restore, including when a prepared operation is read back from SQLite.
func (a *App) checkRestoreProjection(rev string, files map[string]gitstore.Captured) error {
	objects, err := a.repo.LFSObjects(rev)
	if err != nil {
		return err
	}
	for path, f := range files {
		o, tracked := objects[path]
		if tracked != (f.LFS != nil) || tracked && *f.LFS != o {
			return conflict("Git LFS tracking or payload differs from the retained revision at %q. Review the asset and .gitattributes", path)
		}
	}
	return nil
}

func (a *App) checkUnwrittenRestore(p *proposal) error {
	if err := a.repo.CheckPaths(p.Paths); err != nil {
		return conflict("restore preconditions changed: %v", err)
	}
	if err := a.repo.CheckRestoreTracking(p.Proposed, false); err != nil {
		return conflict("restore preconditions changed: %v", err)
	}
	if err := a.repo.CheckIndex(p.Base, p.Paths); err != nil {
		return conflict("restore index changed: %v", err)
	}
	for _, path := range p.Paths {
		live, err := a.repo.Capture(path)
		before := p.Before[path]
		if err != nil || live.Identity != before.Identity || versionOf(live) != versionOf(before) {
			return conflict("restore input %q changed after review", path)
		}
	}
	return nil
}

// Check the old and proposed roots in the same traversal. The proposed
// tips are deliberately absent from SQLite's visible membership until
// the generation transaction. A reachable object without its own pin
// is insufficient, even if another candidate also retains it.
func (a *App) verifyPublication(s *State, it *intent) error {
	if err := a.verifyHistory(s, it.preparedPins()...); err != nil {
		return err
	}
	if err := a.checkIdentity(); err != nil {
		return err
	}
	if it.Plan.Action == "reconcile" {
		return a.checkReconcile(s, &it.Plan)
	}
	return a.checkBase(s)
}

func pendingOperationError(id string, liveWrite bool, cause error) error {
	if liveWrite {
		return fmt.Errorf("restore %s may have changed live files. Preserve both versions and inspect atc recover --preview before any further action. %w", id, cause)
	}
	return fmt.Errorf("operation %s was not acknowledged. Inspect atc recover --preview and the current state before any further action. %w", id, cause)
}

func (a *App) commitIntent(it *intent, recovery bool) (M, error) {
	p := &it.Plan
	writing := false
	reject := func(err error) (M, error) {
		if writing || recovery {
			return nil, pendingOperationError(it.ID, writing, err)
		}
		return nil, a.discardPreparation(it.ID, err)
	}
	s, err := a.load()
	if err != nil {
		if exit(err) == coordination {
			return reject(err)
		}
		return nil, err
	}
	if s.Pending != it.ID {
		return nil, conflict("pending operation changed")
	}
	if recovery && p.Action == "restore" {
		writing, err = restoreio.Uncommitted(a.repo, digest(it.ID))
		if err != nil {
			return nil, err
		}
	}
	if err = p.validateAt(s, writing); err != nil {
		return reject(err)
	}
	if p.Action == "restack" {
		if e := a.verifyBranch(s, it); e != nil {
			return reject(e)
		}
	}
	if p.Action == "restore" {
		if err = a.phase(it.ID, "writing", it); err != nil {
			return nil, pendingOperationError(it.ID, writing, err)
		}
		fault("restore-before-write")
		current, e := a.load()
		if e != nil {
			return reject(e)
		}
		if e := p.validateAt(current, writing); e != nil {
			return reject(e)
		}
		if e := a.verifyPublication(current, it); e != nil {
			return reject(e)
		}
		if !writing {
			if err = a.checkUnwrittenRestore(p); err != nil {
				return reject(err)
			}
		} else if err = a.repo.CheckRestoreTracking(p.Proposed, false); err != nil {
			return reject(conflict("restore preconditions changed: %v", err))
		}
		writing = true
		if err = restoreio.Apply(a.repo, digest(it.ID), p.restoreChanges()); err != nil {
			if pending, e := restoreio.Uncommitted(a.repo, digest(it.ID)); e == nil && !pending {
				return nil, a.discardPreparation(it.ID, conflict("restore refused before any write: %v", err))
			}
			return nil, conflict("restore paused: %v; inspect atc recover", err)
		}
		fault("restore-after-write")
	}
	fault("history-before-transaction")
	draftVersions, err := a.reconcileDraftVersions(p)
	if err != nil {
		return reject(err)
	}
	if err = a.verifyPublication(s, it); err != nil {
		return reject(err)
	}
	var moveVersion string
	var witnesses moveWitnesses
	var attributeVersions map[string]string
	var restore *restoreio.Inspection
	var releasedClaims []*Claim
	if p.Action == "checkpoint" || p.Action == "restore" {
		reviewed := p.reviewedPaths()
		attributeVersions, err = a.repo.AttributeVersions(reviewed)
		if err != nil {
			return reject(conflict("cannot inspect Git attributes. %v", err))
		}
		if p.Action == "checkpoint" {
			if err = a.repo.CheckPaths(reviewed); err != nil {
				return reject(conflict("%v", err))
			}
			// Other workers can record draft observations while Git runs.
			// Check the latest provenance and bind it to the final transaction.
			s, err = a.load()
			if err != nil {
				return reject(err)
			}
			if err = a.observeMoves(s, p, &witnesses); err != nil {
				return reject(err)
			}
			// Recovery can reconstruct alternate object IDs during inspection.
			moveVersion = p.moveVersion(s)
		}
		if err = a.repo.CheckIndex(p.Base, reviewed); err != nil {
			return reject(conflict("%v", err))
		}
		if p.Action == "restore" {
			if err = a.repo.CheckRestoreTracking(p.Proposed, true); err != nil {
				return reject(conflict("restore paused. %v", err))
			}
			restore, err = restoreio.InspectForCommit(a.repo, digest(it.ID), p.restoreChanges())
			if err != nil {
				return nil, conflict("restore paused. Inspect both versions with atc recover --preview. %v", err)
			}
			if restore == nil {
				return nil, conflict("restore journal incomplete. Inspect atc recover --preview")
			}
		} else {
			for _, path := range reviewed {
				f, e := a.repo.Capture(path)
				if e != nil {
					return reject(conflict("%v", e))
				}
				wanted := p.reviewedEntry(path)
				if versionOf(f) != versionOf(wanted) || f.Identity != wanted.Identity {
					return reject(conflict("stale preview at %q; inspect current draft", path))
				}
			}
		}
	}
	m := M{"operation": it.ID, "generation": p.Generation + 1, "integration": it.Integration, "timings": it.Timings}
	if p.FollowUp != "" {
		m["follow_up"] = p.FollowUp
	}
	err = a.changeChecked(func(tx *sql.Tx, s *State) error {
		if err := p.validateAt(s, writing); err != nil {
			return err
		}
		if p.Action == "checkpoint" && p.moveVersion(s) != moveVersion {
			return conflict("draft ownership changed during checkpoint. Review the current diff and both ends of any move")
		}
		if p.Action == "reconcile" {
			a.applyReconcile(s, p)
		} else if p.Action == "restack" {
			if e := a.installBranch(tx, s, it); e != nil {
				return e
			}
			m["checkpoints"] = it.Restacked
			m["guidance"] = "Run fresh checks for the updated task tips. Earlier receipts remain historical."
		} else {
			t := s.Tasks[p.Task]
			t.Parent = p.Parent
			t.ParentTip = p.ParentTip
			t.Tip = it.NewTip
			t.Done = false
			if cp := it.Checkpoint; cp != nil {
				t.Number = cp.Number
				if _, err := tx.Exec("INSERT INTO checkpoints VALUES(?,?,?,?)", cp.Task, cp.Number, cp.Commit, encode(cp)); err != nil {
					return err
				}
				m["checkpoint"] = fmt.Sprintf("%d.%d", cp.Task, cp.Number)
				m["commit"] = cp.Commit
				m["tree"] = cp.Tree
			}
			for path := range p.Leases {
				c := s.Claims[path]
				releasedClaims = append(releasedClaims, c)
				if err := a.freeVersion(tx, s, c, versionOf(p.reviewedEntry(path)), "checkpointed"); err != nil {
					return err
				}
				s.retireClaimOrigins(c)
			}
			if p.Action == "restore" {
				for _, path := range p.Paths {
					if err := a.notifyVersions(tx, s, path, versionOf(p.Proposed[path]), ""); err != nil {
						return err
					}
				}
				m["guidance"] = "Restore saved. Read restored files again before claiming them."
			}
			if p.Action == "checkpoint" {
				remaining := []string{}
				for path, c := range s.Claims {
					if c.Session == p.Session {
						remaining = append(remaining, path)
					}
				}
				slices.Sort(remaining)
				m["released"] = p.reviewedPaths()
				m["remaining_claims"] = remaining
				m["guidance"] = "Checkpoint saved. Its files are already released. Claim them again before further edits."
				if len(remaining) > 0 {
					m["guidance"] = fmt.Sprintf("Checkpoint saved and included files released. Inspect %d remaining claims with atc --as %s status --mine.", len(remaining), p.Worker)
				}
			}
			for _, child := range s.Tasks {
				if child.Parent == p.Task && child.ParentTip != it.NewTip {
					if err := a.event(tx, "parent-moved", child.ID, fmt.Sprintf("Review atc depends %d %d --preview", child.ID, p.Task), child.Owner); err != nil {
						return err
					}
				}
			}
		}
		s.Integration = it.Integration
		s.Generation++
		if err := a.generation(tx, s, it.ID); err != nil {
			return err
		}
		if err := a.record(tx, p.Action, p.Task, it.ID); err != nil {
			return err
		}
		fault("history-in-transaction")
		return endOperation(tx, s, it.ID, "done", m)
	}, func() error {
		if draftVersions != nil {
			current, e := a.reconcileDraftVersions(p)
			if e != nil || !maps.Equal(draftVersions, current) {
				return conflict("draft files or Git attributes changed during reconciliation. Review atc reconcile --preview again before retiring draft origins")
			}
		}
		if attributeVersions != nil {
			current, e := a.repo.AttributeVersions(p.reviewedPaths())
			if e != nil || !maps.Equal(attributeVersions, current) {
				return conflict("Git attributes changed or became inaccessible during %s. Inspect the current rules before continuing", p.Action)
			}
		}
		if restore != nil {
			if e := restore.Recheck(); e != nil {
				return conflict("restore paused. Inspect both versions with atc recover --preview. %v", e)
			}
		}
		if p.Action == "checkpoint" {
			if err := witnesses.recheck(a.repo); err != nil {
				return err
			}
			for _, path := range p.reviewedPaths() {
				if e := a.repo.CheckFileVersion(path, p.reviewedEntry(path).Identity); e != nil {
					return conflict("checkpoint refused. %v. Review the current diff before retrying", e)
				}
			}
		}
		return checkLeases(releasedClaims)
	})
	restore.Close()
	// Coordination conflicts are raised before SQLite commits the
	// selection. Storage errors can leave the outcome unknown.
	if err != nil && exit(err) == coordination {
		return reject(err)
	}
	if err != nil {
		return nil, pendingOperationError(it.ID, writing, err)
	}
	fault("history-committed")
	if p.Action == "restore" {
		if err = restoreio.Finish(a.repo, digest(it.ID)); err != nil {
			return m, fmt.Errorf("checkpoint recorded; restore journal retained: %w", err)
		}
	}
	return m, nil
}
func (a *App) planRestore(s *State, o options, p *proposal) error {
	if err := o.count(1, 1); err != nil {
		return err
	}
	cp, err := a.checkpoint(o.pos[0])
	if err != nil {
		return err
	}
	t, err := s.task(cp.Task)
	if err != nil {
		return err
	}
	if t.Tip == "" || t.ParentTip != cp.Parent {
		return conflict("restore requires matching ancestry; review the original contribution after restacking")
	}
	if b := s.blocker(t); b != "" {
		return conflict("%s", b)
	}
	paths, err := a.repo.DiffPaths(t.Tip, cp.Commit)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return conflict("already at the requested contents")
	}
	slices.Sort(paths)
	if err = a.repo.CheckPaths(paths); err != nil {
		return conflict("%v", err)
	}
	if err = a.repo.CheckIndex(s.Project.Base, paths); err != nil {
		return conflict("%v", err)
	}
	prev, err := a.repo.Entries(t.Tip, paths)
	if err != nil {
		return err
	}
	expected, err := a.repo.Entries(s.Integration, paths)
	if err != nil {
		return err
	}
	target, err := a.repo.Entries(cp.Commit, paths)
	if err != nil {
		return err
	}
	if err = a.repo.Verify(cp.Commit); err != nil {
		return missing("restore source unavailable: %v", err)
	}
	objects, err := a.repo.LFSObjects(cp.Commit)
	if err != nil {
		return err
	}
	p.Source = o.pos[0]
	p.Task = t.ID
	p.Current = t.Tip
	p.Parent = t.Parent
	p.ParentTip = t.ParentTip
	p.Paths = paths
	p.Before = map[string]gitstore.Captured{}
	p.Proposed = map[string]gitstore.Captured{}
	total := 0
	for _, path := range paths {
		if _, ok := s.Project.Preexisting[path]; ok {
			return conflict("protected pre-existing change at %q", path)
		}
		live, e := a.repo.Capture(path)
		if e != nil {
			return e
		}
		if live.Entry != expected[path] || expected[path] != prev[path] {
			return conflict("restore would overwrite unrelated work at %q", path)
		}
		live.Data = nil
		p.Before[path] = live
		f := gitstore.Captured{Entry: target[path]}
		if object, ok := objects[path]; ok {
			f.LFS = &object
		}
		if f.OID != "" {
			f.Data, e = a.repo.Blob(f.OID)
			if e != nil {
				return e
			}
		}
		total += len(f.Data)
		if total > 256<<20 {
			return bad("restore exceeds 256 MiB")
		}
		p.Proposed[path] = f
	}
	if err = a.checkRestoreProjection(p.Integration, p.Before); err != nil {
		return err
	}
	if err = a.repo.CheckRestoreTracking(p.Proposed, false); err != nil {
		return conflict("restore preconditions changed: %v", err)
	}
	if err = p.validate(s); err != nil {
		return err
	}
	if err = restoreio.Preflight(a.repo, p.restoreChanges()); err != nil {
		return conflict("restore preflight failed. %v", err)
	}
	return nil
}
