package atc

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
)

// Read active recipients and job identity from one SQLite snapshot.
// There must still be an unanswered, uncanceled request before dispatch.
const hasRecipient = `EXISTS(SELECT 1 FROM requests r WHERE r.job=jobs.id AND r.canceled IS NULL AND r.receipt IS NULL)`

// Only a running job can carry the dispatch marker. Never join or
// reopen a restored row containing an unknown or terminal result.
const activeJob = "(" + hasRecipient + " AND jobs.finished IS NULL AND (jobs.result IS NULL OR (jobs.status='running' AND jobs.result='" + dispatchMarker + "')))"

// The evidence indexes contain only finished jobs. If a partial restore
// changes a failed job's status back to queued or running, looking at the
// index alone can resurrect an older pass. Check the active rows before
// relying on that index for review or publication.
func checkActiveEvidence(q query) error {
	var id int64
	err := q.QueryRow("SELECT id FROM jobs WHERE status IN ('queued','running') AND NOT " + activeJob + " LIMIT 1").Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return inconsistent(fmt.Sprintf("job %d has conflicting request or execution records", id))
}

func (in Input) validAttempt(status string, n int) bool {
	limit := maxJobAttempts
	if in.Final {
		limit = 1
	}
	// Queued jobs may have an interrupted attempt, but reserving
	// another attempt must stay inside the same recovery limit.
	return status == "queued" && n >= 0 && n < limit || status == "running" && n > 0 && n <= limit
}

func (in Input) matchesKey(key string, raw []byte) bool {
	// Before task sharing across unrelated generations the key was the
	// digest of the entire frozen JSON input. Preserve those queued jobs.
	return key == in.executionKey() || key == fmt.Sprintf("%x", sha256.Sum256(raw))
}

func activeInput(id int64, raw, key, status string, attempt int, active bool) (Input, error) {
	var in Input
	if !active || json.Unmarshal([]byte(raw), &in) != nil || !in.validAttempt(status, attempt) {
		return Input{}, inconsistent(fmt.Sprintf("job %d lacks a valid attempt, input or active request", id))
	}
	if !in.matchesKey(key, []byte(raw)) {
		return Input{}, inconsistent(fmt.Sprintf("job %d differs from its submitted input", id))
	}
	return in, nil
}

func (a *App) verifyActiveJobs() error {
	rows, err := a.db.Query("SELECT id,input,key,status,attempts,result IS NOT NULL," + activeJob + " FROM jobs WHERE status IN ('queued','running')")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var raw, key, status string
		var attempt int
		var live, dispatched bool
		if err = rows.Scan(&id, &raw, &key, &status, &attempt, &dispatched, &live); err != nil {
			return err
		}
		if _, err = activeInput(id, raw, key, status, attempt, live); err != nil {
			return err
		}
		if dispatched {
			continue
		}
		if issue := a.unusedJobLogs(id); issue != nil {
			// A live runner may have dispatched since the read snapshot.
			// Only report the log if this job still lacks a dispatch marker.
			var same bool
			err = a.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE id=? AND result IS NULL
				AND status IN ('queued','running'))`, id).Scan(&same)
			if err != nil {
				return err
			}
			if same {
				return issue
			}
		}
	}
	return rows.Err()
}

// Requests share executions but keep their own requester, submission time,
// wait duration and cancellation. Read both records in the same statement.
const requestColumns = `coalesce(r.id,0),coalesce(r.worker,''),coalesce(r.submitted,0),
	r.canceled,r.receipt,coalesce(j.id,r.job),coalesce(j.status,''),j.input,j.result,
	coalesce(j.attempts,0),coalesce(j.started,0),coalesce(j.finished,0),coalesce(j.log,''),coalesce(j.key,'')`

const requestRecords = "SELECT " + requestColumns + " FROM requests r LEFT JOIN jobs j ON r.job=j.id"

// Select the job first, then check one of its original uncanceled
// receipts. A missing receipt must not expose an older passing result.
const jobEvidence = `SELECT ` + requestColumns + ` FROM jobs j
	LEFT JOIN requests r ON r.id=(SELECT min(id) FROM requests WHERE job=j.id AND canceled IS NULL) `

func scanJobEvidence(row interface{ Scan(...any) error }) (Receipt, error) {
	r, err := scanRequest(row)
	if err != nil {
		return Receipt{}, err
	}
	if r.Receipt == nil {
		return Receipt{}, inconsistent(fmt.Sprintf("no completed receipt for job %d", r.Job))
	}
	return *r.Receipt, nil
}

func scanRequest(row interface{ Scan(...any) error }) (Request, error) {
	var r Request
	var canceledAt sql.NullInt64
	var raw, input, result []byte
	var submitted, started, finished int64
	var attempts int
	var log, key string
	if err := row.Scan(&r.ID, &r.Worker, &submitted, &canceledAt, &raw, &r.Job, &r.Status, &input, &result, &attempts, &started, &finished, &log, &key); err != nil {
		return Request{}, err
	}
	malformed := func() (Request, error) {
		return Request{}, inconsistent(fmt.Sprintf("verification job %d disagrees with request %d", r.Job, r.ID))
	}
	var in Input
	if r.ID <= 0 || json.Unmarshal(input, &in) != nil {
		return malformed()
	}
	r.setTarget(in)
	if raw == nil {
		if canceledAt.Valid || finished != 0 || !in.validAttempt(r.Status, attempts) ||
			result != nil && (r.Status != "running" || string(result) != dispatchMarker) || !in.matchesKey(key, input) {
			return malformed()
		}
		r.input, r.submitted = &in, submitted
		return r, nil
	}
	var rec Receipt
	if json.Unmarshal(raw, &rec) != nil || rec.Request != r.ID || rec.Worker != r.Worker || rec.Submitted != submitted ||
		rec.Job != r.Job || !reflect.DeepEqual(in, rec.Input) {
		return malformed()
	}
	if canceledAt.Valid {
		// Another requester can still be running. A cancellation has no
		// command outcome of its own to compare with the shared job.
		if rec.Result.Outcome != "canceled" || rec.Result.Valid || rec.Finished != canceledAt.Int64 {
			return malformed()
		}
	} else {
		var execution Receipt
		if r.Status != "finished" || json.Unmarshal(result, &execution) != nil || rec.Attempt != attempts ||
			rec.Started != started || rec.Finished != finished || rec.Result.Log != "" && rec.Result.Log != log {
			return malformed()
		}
		// Strip only per-request fields. A successful check on the same
		// revision under a different profile cannot satisfy this request.
		want := rec
		want.Request, want.Worker, want.Submitted, want.QueueMS = 0, "", 0, 0
		if !reflect.DeepEqual(want, execution) {
			return malformed()
		}
	}
	r.Receipt = &rec
	r.Status = rec.Result.Outcome
	return r, nil
}

func (a *App) verifyReceiptRows() error {
	if err := a.verifyActiveJobs(); err != nil {
		return err
	}
	// An inner join would hide missing rows. Every finished job must
	// also have at least one recipient who did not cancel.
	rows, err := a.db.Query(requestRecords + " UNION ALL SELECT " + requestColumns + `
		FROM jobs j LEFT JOIN requests r ON r.job=j.id AND r.canceled IS NULL
		WHERE j.status='finished' AND r.id IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if _, err := scanRequest(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
