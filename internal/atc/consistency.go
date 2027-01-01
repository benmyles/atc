package atc

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

func inconsistent(detail string) error {
	return missing("inconsistent ATC workspace. %s. Preserve the checkout and private state and inspect a verified backup before continuing", detail)
}

// SQLite's JSON validity constraint cannot establish relationships inside
// the workspace. Check them before dereferencing a peer or allocating the
// next task ID. The generation row must be from the same read snapshot.
func (s *State) checkConsistency(generation int64, base, integration, members string) error {
	if s.Tasks == nil || s.Sessions == nil || s.Claims == nil || s.Drafts == nil || s.Project.Base == "" || s.Integration == "" {
		return inconsistent("incomplete workspace snapshot")
	}
	if s.Project.Lease < 1 || s.Project.Lease > 86400 {
		return inconsistent("invalid lease duration")
	}
	// Both maps describe the same protected paths. Losing the original
	// blob of an untracked file can make a move look like a new addition.
	if len(s.Project.Preexisting) != len(s.Project.Original) {
		return inconsistent("incomplete pre-existing file observations")
	}
	for path, status := range s.Project.Preexisting {
		entry, ok := s.Project.Original[path]
		if !ok || !entry.ValidObservation(path, s.Project.Format) || status == "" || status == "??" && entry.OID == "" {
			return inconsistent("invalid pre-existing file observation")
		}
	}
	// IDs are append-only. A hole can make len(tasks)+1 overwrite an
	// existing task. Planning edges and code parents share one DAG.
	visited := make(map[int]uint8, len(s.Tasks))
	var visit func(int) bool
	visit = func(id int) bool {
		if visited[id] != 0 {
			return visited[id] == 2
		}
		t := s.Tasks[id]
		if id < 1 || id > len(s.Tasks) || t == nil || t.ID != id {
			return false
		}
		visited[id] = 1
		if t.Parent != 0 && !visit(t.Parent) {
			return false
		}
		for _, other := range t.Needs {
			if !visit(other) {
				return false
			}
		}
		visited[id] = 2
		return true
	}
	for id, t := range s.Tasks {
		if !visit(id) {
			return inconsistent("missing or cyclic task reference")
		}
		if t.Number < 0 || (t.Number == 0) != (t.Tip == "") {
			return inconsistent("invalid checkpoint number or task tip")
		}
		// A task without a first checkpoint uses its parent tip directly.
		// A real pin for a different branch still cannot replace its base.
		if t.ParentTip == "" || t.Parent == 0 && !t.Landed && t.ParentTip != s.Project.Base ||
			t.Parent != 0 && (s.Tasks[t.Parent].Tip == "" || s.Tasks[t.Parent].Landed != t.Landed) {
			return inconsistent("invalid task parent or base")
		}
		if len(t.Checks) == 0 || slices.Contains(t.Checks, "") {
			return inconsistent("missing required task checks")
		}
		if t.Tip == "" && (t.Landed || t.Done) {
			return inconsistent("completed task has no checkpoint")
		}
	}
	sessions := make(map[string]bool, len(s.Sessions))
	for worker, se := range s.Sessions {
		if se == nil || se.ID == "" || sessions[se.ID] || se.Generation < 1 || se.Generation > s.Serial ||
			se.Worker != worker || s.Tasks[se.Task] == nil || s.Tasks[se.Task].Landed || !s.Tasks[se.Task].allowed(worker) {
			return inconsistent("invalid worker session")
		}
		sessions[se.ID] = true
	}
	for path, c := range s.Claims {
		if c == nil || c.Path != path || c.Generation <= 0 || c.Generation > s.Serial || c.Resource != resource(path) {
			return inconsistent("invalid claim record")
		}
		se := s.Sessions[c.Worker]
		if se == nil || se.ID != c.Session || se.Task != c.Task {
			return inconsistent("claim does not match the worker session")
		}
	}
	for path, d := range s.Drafts {
		// The releasing session may be gone, and old drafts can predate
		// generation tracking. A draft must still identify its task.
		if d == nil || d.Path != path || s.Tasks[d.Task] == nil || s.Claims[path] != nil {
			return inconsistent("invalid draft ownership")
		}
	}
	var recorded map[int]string
	if generation != s.Generation || base != s.Project.Base || integration != s.Integration ||
		json.Unmarshal([]byte(members), &recorded) != nil || !maps.Equal(s.members(), recorded) {
		return inconsistent("the latest generation disagrees with the workspace")
	}
	return nil
}

// The operation journal retains the approved checkpoint alongside
// its generation. Consult it in the same statement even for a historical
// task. A missing operation must be visible to the consistency check.
const checkpointFields = `c.task,c.number,c.commit_id,c.data,coalesce(o.action,''),coalesce(o.worker,''),o.intent`
const checkpointOperation = ` LEFT JOIN operations o ON o.phase='done' AND
	o.id=CASE WHEN json_valid(c.data) THEN json_extract(c.data,'$.operation') END `
const checkpointRecords = "SELECT " + checkpointFields + " FROM checkpoints c" + checkpointOperation

func (cp *Checkpoint) recordedBy(raw []byte) bool {
	var saved struct {
		ID         string       `json:"id"`
		Checkpoint *Checkpoint  `json:"checkpoint"`
		Restacked  []Checkpoint `json:"checkpoints"`
	}
	if json.Unmarshal(raw, &saved) != nil || saved.ID != cp.Operation || saved.ID == "" {
		return false
	}
	if cp.Action != "restack" {
		return len(saved.Restacked) == 0 && reflect.DeepEqual(cp, saved.Checkpoint)
	}
	if saved.Checkpoint != nil {
		return false
	}
	found := false
	for i := range saved.Restacked {
		item := &saved.Restacked[i]
		if item.Task == cp.Task {
			if found || !reflect.DeepEqual(cp, item) {
				return false
			}
			found = true
		}
	}
	return found
}

func scanCheckpoint(row interface{ Scan(...any) error }) (Checkpoint, error) {
	var id, number int
	var commit, raw, action, worker string
	var intent []byte
	var cp Checkpoint
	if err := row.Scan(&id, &number, &commit, &raw, &action, &worker, &intent); err != nil {
		return cp, err
	}
	if err := json.Unmarshal([]byte(raw), &cp); err != nil || cp.Task != id || cp.Number != number ||
		cp.Commit != commit || commit == "" || cp.Members[id] != commit ||
		cp.Parent == "" || cp.ParentTask == id || cp.Worker != worker || cp.Action != action || !cp.recordedBy(intent) ||
		cp.ParentTask == 0 && cp.Parent != cp.Base || cp.ParentTask != 0 && cp.Members[cp.ParentTask] != cp.Parent {
		return Checkpoint{}, inconsistent(fmt.Sprintf("invalid checkpoint record %d.%d", id, number))
	}
	return cp, nil
}

func (cp Checkpoint) matches(t *Task) bool {
	return cp.Commit == t.Tip && cp.Parent == t.ParentTip && cp.ParentTask == t.Parent && cp.Number == t.Number && cp.Task == t.ID
}

// Bound the check to revisions named in this workspace snapshot. Newer
// rows can appear during a read-only doctor check. Validate the entire
// prefix for diagnostics, and just the indexed tips on the write path.
func (a *App) verifyCheckpointRows(s *State, all bool) error {
	wanted := map[int]int{}
	for id, t := range s.Tasks {
		if t.Number > 0 && (all || !t.Landed) {
			wanted[id] = t.Number
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	stmt := `SELECT ` + checkpointFields + ` FROM json_each(?) t
		JOIN checkpoints c ON c.task=CAST(t.key AS INTEGER) AND c.number=t.value`
	if all {
		stmt = `SELECT ` + checkpointFields + ` FROM json_each(?) t
		JOIN checkpoints c ON c.task=CAST(t.key AS INTEGER) AND c.number BETWEEN 1 AND t.value`
	}
	rows, err := a.db.Query(stmt+checkpointOperation, encode(wanted))
	if err != nil {
		return err
	}
	defer rows.Close()
	counts := make(map[int]int, len(wanted))
	for rows.Next() {
		cp, err := scanCheckpoint(rows)
		if err != nil {
			return err
		}
		t := s.Tasks[cp.Task]
		if cp.Number == t.Number && (!cp.matches(t) || !t.Landed && cp.Base != s.Project.Base) {
			return inconsistent(fmt.Sprintf("task %d disagrees with checkpoint %d.%d", t.ID, t.ID, t.Number))
		}
		counts[cp.Task]++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// The primary key makes the numbers unique within each task.
	for id, n := range wanted {
		if counts[id] == 0 || all && counts[id] != n {
			return inconsistent(fmt.Sprintf("missing checkpoint on task %d through %d.%d", id, id, n))
		}
	}
	return nil
}
