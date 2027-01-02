package atc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/benmyles/atc/internal/runner"
	"golang.org/x/sys/unix"
)

type Request struct {
	// Pending requests keep the original input and submission time for
	// runner wakeup and cancellation. Only receipts expose them publicly.
	input      *Input
	submitted  int64
	reviewNote string
	ID         int64    `json:"id"`
	Job        int64    `json:"job"`
	Worker     string   `json:"worker"`
	Status     string   `json:"status"`
	Commit     string   `json:"commit"`
	Selector   string   `json:"selector"`
	Task       int      `json:"task,omitempty"`
	Checkpoint string   `json:"checkpoint,omitempty"`
	Export     string   `json:"export,omitempty"`
	Profile    string   `json:"profile"`
	Final      bool     `json:"final"`
	Receipt    *Receipt `json:"receipt,omitempty"`
	Applicable bool     `json:"applicable"`
	Outdated   string   `json:"outdated,omitempty"`
}

func (r *Request) setTarget(in Input) {
	r.Commit, r.Selector, r.Task = in.Commit, in.Selector, in.Task
	r.Checkpoint, r.Export = in.Historical, in.Export
	r.Profile, r.Final = in.Recipe.Profile, in.Final
}

const newerDraftNote = "saved checkpoint only, a newer draft blocks review"

func (a *App) assessRequest(s *State, r *Request) {
	r.Outdated = a.applicable(s, *r.Receipt)
	r.Applicable = r.Outdated == ""
	// A pass still describes the saved task while a worker has newer
	// edits. Keep this guidance separate from the immutable receipt.
	if a.json || !r.Applicable || r.Selector != "task" || !r.Receipt.passed() {
		return
	}
	for id := range r.Receipt.Input.Members {
		if s.dirty(id) {
			r.reviewNote = newerDraftNote
			return
		}
		if s.editing(id) {
			r.reviewNote = "saved checkpoint only, active claims block review"
		}
	}
}

func checkTarget(selector string, task int, checkpoint, export string, final bool) string {
	switch selector {
	case "checkpoint":
		selector += " " + checkpoint
	case "export":
		selector += fmt.Sprintf(" %s (task %d)", export, task)
	case "task":
		selector += fmt.Sprintf(" %d", task)
	}
	if final {
		selector += " final"
	}
	return display(selector)
}

type execution struct {
	ID       int64
	Input    Input
	raw, key string
	Start    int64
	Attempt  int
	Log      string
}

func (a *App) checkCommand(o options) (M, error) {
	switch o.cmd {
	case "run":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
		// Opening the workspace already checked the caller's session.
		// A manual runner now owns the same durable requests as a
		// background runner. A later worker stop must not discard a
		// finished command or strand another submitter's receipt.
		coordinator := *a
		coordinator.session = ""
		n, err := coordinator.drain()
		return M{"executions": n}, err
	case "check":
		requests, pending, err := a.enqueue(o)
		if err != nil {
			return M{"untested": pending, "_text": ""}, err
		}
		// Submission has already committed. Include request IDs even when
		// process creation fails. 'atc run' can always drain durable work.
		if err = a.wake(requests[0].input.Recipe.Digest); err != nil {
			return a.requestsReply(requests, pending), missing("requests retained. Run atc run in the submitting environment. %v", err)
		}
		if o.has("wait") || o.has("final") {
			err = a.waitRequests(requests)
		}
		if err == nil && len(pending) > 0 {
			err = missing("some tasks are untested: %s", strings.Join(pending, ", "))
		}
		return a.requestsReply(requests, pending), err
	case "jobs":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
		n, err := limit(o)
		if err != nil {
			return nil, err
		}
		after := jobsByStatus
		if o.has("after") {
			after, err = strconv.ParseInt(o.get("after"), 10, 64)
			if err != nil || after < 0 {
				return nil, bad("--after needs a non-negative job ID. Use --after 0 to start at the first job")
			}
		}
		jobs, err := jobsView(a.db, n+1, a.worker, after)
		if err != nil {
			return nil, err
		}
		more := len(jobs) > n
		if more {
			jobs = jobs[:n]
		}
		m := M{"jobs": jobs, "more": more}
		if after != jobsByStatus {
			m["after"] = after
			if len(jobs) > 0 {
				m["after"] = jobs[len(jobs)-1]["id"]
			}
		} else if more {
			m["guidance"] = fmt.Sprintf("More jobs exist. List all jobs in order with atc --as %s jobs --after 0 --limit %d", a.worker, n)
		}
		if !a.json {
			var b strings.Builder
			if len(jobs) == 0 {
				b.WriteString("No jobs to show.\n")
			}
			for _, j := range jobs {
				a.writeJob(&b, j, true)
			}
			if more && after != jobsByStatus {
				fmt.Fprintf(&b, "Continue with atc --as %s jobs --after %v --limit %d\n", a.worker, m["after"], n)
			} else if more {
				fmt.Fprintln(&b, m["guidance"])
			}
			m["_text"] = b.String()
		}
		return m, nil
	}
	n, err := o.one()
	if err != nil {
		return nil, err
	}
	id := int64(n)
	switch o.cmd {
	case "cancel":
		return a.cancel(id)
	case "wait":
		requests := []Request{{ID: id}}
		err := a.waitRequests(requests)
		if requests[0].Job == 0 {
			return nil, err
		}
		return a.requestsReply(requests, nil), err
	case "logs":
		return a.logs(id, o)
	case "receipt":
		r, err := a.request(id)
		if err != nil {
			return nil, err
		}
		if r.Receipt == nil {
			return M{"request": r, "_text": ""}, a.pendingRequest(r)
		}
		s, err := a.load()
		if err != nil {
			return nil, err
		}
		a.assessRequest(s, &r)
		m := M{"receipt": r.Receipt, "applicable": r.Applicable, "outdated": r.Outdated}
		if !a.json {
			var b strings.Builder
			a.writeRequest(&b, r)
			fmt.Fprintf(&b, "Requested by %s   commit %s\n", display(r.Worker), display(r.Commit))
			if code := r.Receipt.Result.ExitCode; code >= 0 {
				fmt.Fprintf(&b, "Exit %d   ", code)
			}
			fmt.Fprintf(&b, "inputs valid %t   applicable now %t\n", r.Receipt.Result.Valid, r.Applicable)
			fmt.Fprintf(&b, "Full receipt   atc --as %s receipt %d --json\n", a.worker, id)
			m["_text"] = b.String()
		}
		return m, nil
	}
	return nil, bad("unknown queue command")
}

func (a *App) pendingRequest(r Request) error {
	return missing("request %d is %s for job %d. Use atc --as %s wait %d to follow the check", r.ID, r.Status, r.Job, a.worker, r.ID)
}

func (a *App) unknownRequest(id int64) error {
	return bad("unknown request %d. Find request IDs in atc --as %s jobs. Several requests can share one job", id, a.worker)
}

func (a *App) requestsReply(requests []Request, untested []string) M {
	var b strings.Builder
	for _, r := range requests {
		a.writeRequest(&b, r)
	}
	for _, msg := range untested {
		fmt.Fprintln(&b, msg)
	}
	return M{"requests": requests, "untested": untested, "_text": b.String()}
}

func outcomeLabel(outcome string, valid, stale bool) string {
	if !valid && (outcome == "passed" || outcome == "failed") {
		if stale {
			return "STALE (invalid inputs, command " + outcome + ")"
		}
		return "INVALID (command " + outcome + ")"
	}
	if stale && outcome != "canceled" {
		return "STALE (" + outcome + ")"
	}
	return strings.ToUpper(outcome)
}

func (a *App) writeRequest(b *strings.Builder, r Request) {
	name := checkTarget(r.Selector, r.Task, r.Checkpoint, r.Export, r.Final)
	fmt.Fprintf(b, "Request %d  job %d  %s  %s  %s  ", r.ID, r.Job, display(r.Profile), name, short(r.Commit))
	if rec := r.Receipt; rec != nil {
		fmt.Fprint(b, outcomeLabel(rec.Result.Outcome, rec.Result.Valid, r.Final && r.Outdated != ""))
		if rec.Result.TimeoutPhase != "" {
			fmt.Fprintf(b, " during %s", rec.Result.TimeoutPhase)
		}
		if r.reviewNote != "" {
			fmt.Fprintf(b, "  (%s)  atc --as %s explain %d", r.reviewNote, a.worker, r.Task)
		}
		if !rec.Result.Valid && rec.Result.Validation != "" {
			fmt.Fprintf(b, "  %s", display(rec.Result.Validation))
		}
		if r.Final && r.Outdated != "" {
			fmt.Fprintf(b, "  %s", display(r.Outdated))
		} else if r.Outdated != "" {
			fmt.Fprintf(b, "  historical (%s)", display(r.Outdated))
		}
		if rec.Result.Diagnostic != "" && rec.Result.Diagnostic != rec.Result.Validation {
			fmt.Fprintf(b, "  %s", display(rec.Result.Diagnostic))
		}
		if rec.Result.Log != "" {
			fmt.Fprintf(b, "  atc --as %s logs %d", a.worker, r.ID)
			if rec.Result.Truncated {
				b.WriteString(" (log truncated during capture)")
			}
		}
	} else {
		fmt.Fprintf(b, "%s  atc --as %s wait %d", r.Status, a.worker, r.ID)
	}
	b.WriteByte('\n')
}

// A task job runs on its own pinned revision and ancestry. Advancing a
// disjoint task changes the integration generation, but none of this
// job's inputs or freshness rules. Keep the generation in the recorded
// execution and exclude it only from the normal task matching key.
func (in Input) executionKey() string {
	if in.Selector == "task" && !in.Final {
		in.Generation = 0
	}
	return digest(in)
}

func (a *App) enqueue(o options) ([]Request, []string, error) {
	lock, err := a.historyLock()
	if err != nil {
		return nil, nil, err
	}
	defer lock.close()
	s, err := a.load()
	if err != nil {
		return nil, nil, err
	}
	if err = s.blocked(); err != nil {
		return nil, nil, err
	}
	if err = a.checkBase(s); err != nil {
		return nil, nil, err
	}
	inputs, pending, err := a.selectInputs(o, s)
	if err != nil {
		return nil, pending, err
	}
	var requests []Request
	err = a.tx(func(tx *sql.Tx) error {
		current, err := a.read(tx)
		if err != nil {
			return err
		}
		if current.Generation != s.Generation || current.Project.Trusted != s.Project.Trusted || current.Pending != "" {
			return conflict("inputs changed during job admission")
		}
		if o.has("final") && current.Epoch != s.Epoch {
			return failure(stale, "coordination changed during final admission")
		}
		for _, in := range inputs {
			var id int64
			key := in.executionKey()
			status := "queued"
			when := now()
			// A final always runs fresh. Normal requests may join the
			// same immutable execution, without sharing a request ID.
			err = sql.ErrNoRows
			if !in.Final {
				var raw, log string
				var attempt int
				var live, dispatched bool
				err = tx.QueryRow(`SELECT id,status,input,attempts,coalesce(log,''),result IS NOT NULL,`+activeJob+`
					FROM jobs WHERE key=? AND status IN ('queued','running') ORDER BY id LIMIT 1`, key).Scan(&id, &status, &raw, &attempt, &log, &dispatched, &live)
				if err == nil {
					old, e := activeInput(id, raw, key, status, attempt, live)
					if e != nil {
						return e
					}
					if old.executionKey() != key {
						return inconsistent(fmt.Sprintf("job %d differs from the requested execution", id))
					}
					if e = a.checkAttemptLog(id, attempt, log, status, dispatched); e != nil {
						return e
					}
					in = old
				}
			}
			if err == sql.ErrNoRows {
				priority := 2
				if in.Final {
					priority = 0
				} else if in.Task != 0 {
					for _, t := range s.Tasks {
						if t.Parent == in.Task {
							priority = 1
							break
						}
					}
				}
				res, e := tx.Exec("INSERT INTO jobs(key,input,status,submitted,priority) VALUES(?,?,'queued',?,?)", key, encode(in), when, priority)
				if e != nil {
					return e
				}
				if id, e = res.LastInsertId(); e != nil {
					return e
				}
				if e = a.unusedJobLogs(id); e != nil {
					return e
				}
			} else if err != nil {
				return err
			}
			res, e := tx.Exec("INSERT INTO requests(job,worker,submitted) VALUES(?,?,?)", id, a.worker, when)
			if e != nil {
				return e
			}
			rid, e := res.LastInsertId()
			if e != nil {
				return e
			}
			r := Request{ID: rid, Job: id, Worker: a.worker, Status: status, input: &in, submitted: when}
			r.setTarget(in)
			requests = append(requests, r)
			if e = a.record(tx, "check", in.Task, fmt.Sprintf("request %d job %d %s %s", rid, id, in.Recipe.Profile, in.Commit)); e != nil {
				return e
			}
		}
		return nil
	})
	return requests, pending, err
}

// Each admission wakes a short-lived worker. A blocking process lock closes
// the last-dequeue / next-admission race, including after a runner crash.
// There is no daemon holding credentials, a checkout or a transaction open.
func (a *App) wake(recipes ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "run")
	cmd.Dir = a.repo.Root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(os.Environ(), "ATC_STATE_DIR="+filepath.Dir(a.dir), "ATC_AGENT=runner", "ATC_SESSION=", "ATC_RUN_RECIPE="+first(recipes...))
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// A worker can advance an earlier tip, or a retained payload can go
// missing, while a later check is still running. Keep the original
// outcomes and assess the whole reply against one workspace snapshot
// after the last wait.
func (a *App) waitRequests(requests []Request) error {
	var firstErr error
	resolved := make([]Request, len(requests))
	for i, item := range requests {
		r, err := a.wait(item.ID)
		resolved[i] = r
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// Recheck the caller's session before returning any new receipts.
	s, err := a.load()
	if err != nil {
		return err
	}
	for i, item := range resolved {
		if item.ID == 0 {
			continue
		}
		requests[i] = item
		r := &requests[i]
		if r.Receipt == nil {
			continue
		}
		a.assessRequest(s, r)
		// An explicit cancellation is terminal even if later edits
		// also make the input obsolete. Keep drift in the receipt view.
		if r.Receipt.Input.Final && !r.Applicable && r.Receipt.Result.Outcome != "canceled" {
			return failure(stale, "final no longer applies: %s", r.Outdated)
		}
	}
	return firstErr
}

func (a *App) wait(id int64) (Request, error) {
	watch := watchReceipts(a.dir)
	defer watch.close()
	last := time.Now()
	tries := 0
	for {
		r, err := a.request(id)
		if err != nil {
			return Request{}, err
		}
		if r.Receipt != nil {
			return r, r.Receipt.err()
		}
		if time.Since(last) > time.Second {
			// No writer holding the queue lock means the previous process
			// exited or had not yet started. Only wake an idle queue.
			l, e := acquire(filepath.Join(a.dir, "queue.lock"), false)
			if e == nil {
				l.close()
				if r.Status == "queued" {
					var raw string
					e = a.db.QueryRow(`SELECT j.input FROM jobs j JOIN requests r ON j.id=r.job
						WHERE r.id=? AND r.receipt IS NULL AND j.status='queued'`, id).Scan(&raw)
					if e == sql.ErrNoRows {
						continue
					}
					if e != nil {
						return r, e
					}
					var in Input
					if e = json.Unmarshal([]byte(raw), &in); e != nil {
						return r, e
					}
					if e = in.Recipe.Validate(); e != nil {
						return r, requiresEnvironment(r.Job, e)
					}
				}
				if tries >= 2 {
					return r, missing("runner stopped with request %d pending; inspect atc run and atc recover", id)
				}
				if e = a.wake(); e != nil {
					return r, e
				}
				tries++
			} else if !errors.Is(e, unix.EWOULDBLOCK) {
				return r, e
			}
			last = time.Now()
		}
		fault("wait-pending")
		watch.pause()
	}
}
func (a *App) request(id int64) (Request, error) {
	r, err := scanRequest(a.db.QueryRow(requestRecords+" WHERE r.id=?", id))
	if err == sql.ErrNoRows {
		return r, a.unknownRequest(id)
	}
	return r, err
}
func (a *App) cancel(id int64) (M, error) {
	var job int64
	var shared bool
	err := a.tx(func(tx *sql.Tx) error {
		if a.session != "" {
			if _, err := a.read(tx); err != nil {
				return err
			}
		}
		// A missing receipt does not prove the request is still pending.
		// Reclassifying a finished job could hide the latest failure.
		pending, err := scanRequest(tx.QueryRow(requestRecords+" WHERE r.id=?", id))
		if err == sql.ErrNoRows {
			return a.unknownRequest(id)
		}
		if err != nil {
			return err
		}
		if pending.Receipt != nil {
			return conflict("request %d for job %d already finished (%s). Inspect atc --as %s receipt %d", id, pending.Job, pending.Status, a.worker, id)
		}
		if a.worker != pending.Worker && a.worker != "lead" {
			return conflict("request %d for job %d belongs to %s. Only the requester or lead can cancel it. Check request IDs with atc --as %s jobs", id, pending.Job, pending.Worker, a.worker)
		}
		r := Receipt{Request: id, Worker: pending.Worker, Job: pending.Job, Submitted: pending.submitted, Input: *pending.input,
			Finished: now(), Result: runner.Result{Outcome: "canceled", ExitCode: -1, Validation: "request canceled"}}
		job = r.Job
		if _, err = tx.Exec("UPDATE requests SET canceled=?,receipt=? WHERE id=?", r.Finished, encode(r), id); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE jobs SET status=CASE WHEN status='queued' THEN 'canceled' ELSE 'canceling' END,
            finished=CASE WHEN status='queued' THEN ? ELSE finished END
            WHERE id=? AND NOT EXISTS (SELECT 1 FROM requests WHERE job=? AND canceled IS NULL)`, r.Finished, r.Job, r.Job)
		if err != nil {
			return err
		}
		changed, err := res.RowsAffected()
		if err != nil {
			return err
		}
		shared = changed == 0
		return a.record(tx, "cancel", r.Input.Task, fmt.Sprintf("request %d", id))
	})
	if err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("Canceled request %d for job %d.", id, job)
	if shared {
		msg += " The job continues for other requests."
	}
	return M{"canceled": id, "job": job, "shared": shared, "_text": msg + "\n"}, nil
}

const dispatchMarker = `{"phase":"executing"}`

func (a *App) drain() (int, error) {
	lock, err := acquire(filepath.Join(a.dir, "queue.lock"), true)
	if err != nil {
		return 0, err
	}
	defer lock.close()
	// A child subreaper can retain the writer lock after coordinator death.
	// Leave new jobs queued until the old process group has stopped.
	deadline := time.Now().Add(8 * time.Second)
	for {
		guard, e := acquire(filepath.Join(a.dir, "verification.lock"), false)
		if e == nil {
			guard.close()
			break
		}
		if !errors.Is(e, unix.EWOULDBLOCK) {
			return 0, e
		}
		if time.Now().After(deadline) {
			return 0, missing("waiting for verification writers to exit; jobs remain queued")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err = a.resumeQueue(); err != nil {
		return 0, err
	}
	n := 0
	for {
		j, err := a.dequeue()
		if err != nil {
			return n, err
		}
		if j.ID == 0 {
			return n, nil
		}
		fault("runner-dequeued")
		// Mark potential execution before entering the supervisor. If a
		// command could have run, recovery never reissues it automatically.
		res, err := a.db.Exec(`UPDATE jobs SET result=? WHERE id=? AND status='running' AND input=? AND key=?
			AND attempts=? AND started=? AND log=? AND finished IS NULL AND result IS NULL AND `+hasRecipient,
			dispatchMarker, j.ID, j.raw, j.key, j.Attempt, j.Start, j.Log)
		if err != nil {
			return n, err
		}
		if affected, e := res.RowsAffected(); e != nil {
			return n, e
		} else if affected == 0 {
			stopped, e := a.db.Exec("UPDATE jobs SET status='canceled',finished=? WHERE id=? AND status='canceling'", now(), j.ID)
			if e != nil {
				return n, e
			}
			if count, e := stopped.RowsAffected(); e != nil {
				return n, e
			} else if count != 1 {
				return n, inconsistent(fmt.Sprintf("job %d changed before dispatch", j.ID))
			}
			continue
		}
		rec := a.execute(j)
		fault("runner-ambiguous")
		if err = a.complete(j, rec, true); err != nil {
			return n, err
		}
		fault("runner-finished")
		n++
	}
}
func (a *App) resumeQueue() error {
	// The exclusive process lock proves no coordinator is still executing.
	// A survivor in a slot is handled separately by runner's writer lock.
	for {
		var j execution
		var status string
		var dispatched, live bool
		err := a.db.QueryRow(`SELECT id,input,coalesce(started,0),attempts,coalesce(log,''),result IS NOT NULL,status,key,`+activeJob+`
			FROM jobs WHERE status IN ('running','canceling') ORDER BY id LIMIT 1`).Scan(&j.ID, &j.raw, &j.Start, &j.Attempt, &j.Log, &dispatched, &status, &j.key, &live)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		// The last requester can withdraw even after the runner selected
		// this job. Reinspect the state on each pass through recovery.
		if status == "canceling" {
			if _, err := a.db.Exec("UPDATE jobs SET status='canceled',finished=? WHERE id=? AND status='canceling'", now(), j.ID); err != nil {
				return err
			}
			continue
		}
		if j.Input, err = activeInput(j.ID, j.raw, j.key, status, j.Attempt, live); err != nil {
			return err
		}
		if err = a.checkAttemptLog(j.ID, j.Attempt, j.Log, status, dispatched); err != nil {
			return err
		}
		fault("runner-recovery-selected")
		if !j.canReopen(dispatched) {
			result := runner.Result{Outcome: "setup", Validation: "execution interrupted", ExitCode: -1}
			switch {
			case !dispatched:
				result.Diagnostic = "runner stopped before dispatch. Review the inputs before requesting a fresh check"
			case private(j.Log, false) == nil:
				result.Log = j.Log
				result.Diagnostic = "inspect retained log before requesting a fresh check"
			default:
				result.Diagnostic = "execution interrupted with no confirmed log. Inspect the command's effects before requesting another check"
			}
			r := Receipt{Job: j.ID, Attempt: j.Attempt, Input: j.Input, Started: j.Start, Finished: now(),
				Result: result}
			if j.Input.Final {
				r.Stale = "final interrupted; no retry"
			}
			if err = a.complete(j, r, dispatched); err != nil {
				return err
			}
		} else if err = a.tx(func(tx *sql.Tx) error {
			res, err := tx.Exec(`UPDATE jobs SET status='queued' WHERE id=? AND status='running'
				AND input=? AND key=? AND attempts=? AND started=? AND log=? AND result IS NULL AND `+activeJob,
				j.ID, j.raw, j.key, j.Attempt, j.Start, j.Log)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 0 {
				var withdrawing bool
				if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE id=? AND status='canceling')", j.ID).Scan(&withdrawing); err != nil {
					return err
				}
				if withdrawing {
					return nil
				}
				return inconsistent(fmt.Sprintf("job %d changed before recovery", j.ID))
			}
			return a.record(tx, "runner-recovery", j.Input.Task, fmt.Sprintf("reopen original job %d, retained attempt %d", j.ID, j.Attempt))
		}); err != nil {
			return err
		}
	}
}

const maxJobAttempts = 2

func (j execution) canReopen(dispatched bool) bool {
	return !dispatched && !j.Input.Final && j.Attempt < maxJobAttempts
}

func requiresEnvironment(job int64, cause error) error {
	return missing("job %d remains queued. Use atc run in the submitting environment. Inspect atc jobs for request IDs before canceling or resubmitting. %v", job, cause)
}

func (a *App) dequeue() (execution, error) {
	// Each submitting client wakes a worker with its own environment.
	// Skip jobs belonging to an incompatible waiting worker without ever
	// persisting environment values. Runtime validation is outside a tx.
	for {
		var j execution
		pinned := os.Getenv("ATC_RUN_RECIPE")
		var retained error
		rows, err := a.db.Query(`SELECT id,input,attempts,key,coalesce(log,''),`+activeJob+` FROM jobs WHERE status='queued'
            ORDER BY CASE WHEN submitted<? THEN -1 ELSE priority END,id`, now()-300000)
		if err != nil {
			return j, err
		}
		for rows.Next() {
			var c execution
			var live bool
			if err = rows.Scan(&c.ID, &c.raw, &c.Attempt, &c.key, &c.Log, &live); err != nil {
				rows.Close()
				return j, err
			}
			if c.Input, err = activeInput(c.ID, c.raw, c.key, "queued", c.Attempt, live); err != nil {
				rows.Close()
				return j, err
			}
			// The submitting runner must record a stale final if its
			// toolchain changed in the queue. Ordinary jobs still need
			// a compatible runtime before consuming an attempt.
			if c.Input.Final && pinned != "" && pinned == c.Input.Recipe.Digest {
				j = c
				break
			}
			if e := c.Input.Recipe.Validate(); e != nil {
				// Only a foreground recovery needs to report leftover
				// jobs. Other submitters may have a compatible runner
				// already waiting for this lock.
				if pinned == "" && retained == nil {
					retained = requiresEnvironment(c.ID, e)
				}
				continue
			}
			j = c
			break
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return j, err
		}
		if err = rows.Close(); err != nil {
			return j, err
		}
		if j.ID == 0 {
			return j, retained
		}
		if err = a.checkAttemptLog(j.ID, j.Attempt, j.Log, "queued", false); err != nil {
			return j, err
		}
		previousLog := j.Log
		j.Attempt++
		j.Start = now()
		j.Log = a.jobLog(j.ID, j.Attempt)
		res, err := a.db.Exec(`UPDATE jobs SET status='running',started=?,attempts=?,log=? WHERE id=? AND status='queued'
			AND input=? AND key=? AND attempts=? AND coalesce(log,'')=? AND `+activeJob,
			j.Start, j.Attempt, j.Log, j.ID, j.raw, j.key, j.Attempt-1, previousLog)
		if err != nil {
			return j, err
		}
		if count, e := res.RowsAffected(); e != nil || count > 0 {
			return j, e
		}
	}
}
func (a *App) execute(j execution) Receipt {
	in := j.Input
	r := Receipt{Job: j.ID, Input: in, Started: j.Start, Attempt: j.Attempt, Result: runner.Result{Outcome: "setup", ExitCode: -1, Validation: "not run"}}
	if in.Final {
		if r.Stale = a.finalDrift(in); r.Stale != "" {
			r.Finished = now()
			return r
		}
	}
	if err := a.repo.Verify(in.Commit); err != nil {
		r.Result.Diagnostic = err.Error()
		r.Finished = now()
		return r
	}
	s, err := a.load()
	if err != nil || s.Project.Trusted != in.Recipe.ConfigDigest {
		r.Result.Diagnostic = "policy approval unavailable or changed"
		r.Finished = now()
		return r
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var status string
				if err := a.db.QueryRow("SELECT status FROM jobs WHERE id=?", j.ID).Scan(&status); err != nil || status != "running" {
					cancel()
					return
				}
			}
		}
	}()
	r.Result = runner.Run(ctx, runner.Request{Root: a.repo.Root, State: a.dir, Store: a.repo.Store, Format: a.repo.Format,
		Commit: in.Commit, Tree: in.Tree, Log: j.Log, Recipe: in.Recipe, Final: in.Final})
	cancel()
	<-finished
	if in.Final {
		r.Stale = a.finalDrift(in)
		// Exhausting a command's configured time leaves no passing
		// evidence. It does not by itself mean the inputs changed.
		uncertified := r.Result.InputValidationFailed || r.Result.Outcome == "passed" || r.Result.Outcome == "failed"
		if r.Stale == "" && !r.Result.Valid && r.Result.Outcome != "canceled" && uncertified {
			r.Stale = "verification inputs could not be certified"
		}
	}
	r.Finished = now()
	return r
}
func (a *App) complete(j execution, r Receipt, dispatched bool) error {
	return a.tx(func(tx *sql.Tx) error {
		s, err := a.read(tx)
		if err != nil {
			return err
		}
		if r.Input.Final && r.Stale == "" {
			r.Stale = current(s, r.Input)
		}
		rows, err := tx.Query("SELECT id,worker,submitted FROM requests WHERE job=? AND receipt IS NULL ORDER BY id", r.Job)
		if err != nil {
			return err
		}
		var recipients []Receipt
		for rows.Next() {
			item := r
			if err = rows.Scan(&item.Request, &item.Worker, &item.Submitted); err != nil {
				rows.Close()
				return err
			}
			item.QueueMS = max(int64(0), item.Started-item.Submitted)
			recipients = append(recipients, item)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err = rows.Close(); err != nil {
			return err
		}
		// Requesters may join or withdraw during execution. Losing all
		// request rows is different from an explicit last cancellation.
		// Compare the reserved attempt before recording any receipts.
		from, to := "running", "finished"
		if len(recipients) == 0 {
			from, to = "canceling", "canceled"
		}
		var marker any
		if dispatched {
			marker = dispatchMarker
		}
		res, err := tx.Exec(`UPDATE jobs SET status=?,finished=?,result=?
			WHERE id=? AND status=? AND input=? AND key=? AND attempts=? AND started=? AND log=?
			AND finished IS NULL AND result IS ?
			AND EXISTS (SELECT 1 FROM requests WHERE job=jobs.id)
			AND NOT EXISTS (SELECT 1 FROM requests WHERE job=jobs.id AND (receipt IS NULL)<>(canceled IS NULL))`,
			to, r.Finished, encode(r), j.ID, from, j.raw, j.key, j.Attempt, j.Start, j.Log, marker)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return inconsistent(fmt.Sprintf("job %d changed before receipt publication", j.ID))
		}
		historical := current(s, r.Input) != ""
		// Each requester gets its own receipt. Alert the current owner
		// once for a failed job only if they have no receipt already.
		notify := ""
		if t := s.Tasks[r.Input.Task]; t != nil && !r.passed() && !historical && r.Stale == "" && r.Input.Selector != "checkpoint" {
			notify = t.Owner
			for _, item := range recipients {
				if item.Worker == notify {
					notify = ""
					break
				}
			}
		}
		for _, item := range recipients {
			if _, err = tx.Exec("UPDATE requests SET receipt=? WHERE id=? AND receipt IS NULL", encode(item), item.Request); err != nil {
				return err
			}
			msg := fmt.Sprintf("request %d %s %s", item.Request, item.Input.Recipe.Profile, item.Result.Outcome)
			if item.Stale != "" {
				msg += " (stale final)"
			} else {
				if item.Input.Final {
					msg += " (final)"
				}
				if historical {
					msg += " (historical)"
				}
				if !item.Result.Valid {
					msg += " (unverified)"
				}
			}
			if err = a.event(tx, "receipt", item.Input.Task, msg, item.Worker); err != nil {
				return err
			}
			if notify != "" {
				if err = a.event(tx, "check-failure", item.Input.Task, msg, notify); err != nil {
					return err
				}
				notify = ""
			}
		}
		return nil
	})
}

const jobsByStatus int64 = -1

func (a *App) writeJob(b *strings.Builder, j M, showRequests bool) {
	checkpoint, _ := j["checkpoint"].(string)
	export, _ := j["export"].(string)
	target := checkTarget(j["selector"].(string), j["task"].(int), checkpoint, export, j["final"].(bool))
	fmt.Fprintf(b, "JOB         %v  %s   %s  %s  %s", j["id"], j["status"], display(j["profile"].(string)), target, short(j["commit"].(string)))
	if j["status"] == "finished" {
		fmt.Fprintf(b, "   recorded %s", outcomeLabel(j["outcome"].(string), j["valid"].(bool), j["stale"] != ""))
	}
	if showRequests {
		fmt.Fprintf(b, "   requests %s", j["requests"])
		if ids, ok := j["canceled_requests"]; ok {
			fmt.Fprintf(b, "   canceled %s", ids)
		}
	}
	if wait, ok := j["wait_request"]; ok {
		fmt.Fprintf(b, "   atc --as %s wait %v", a.worker, wait)
	} else if receipt, ok := j["receipt_request"]; ok {
		fmt.Fprintf(b, "   atc --as %s receipt %v", a.worker, receipt)
	}
	b.WriteByte('\n')
}

func jobsView(q query, n int, worker string, after int64) ([]M, error) {
	// Keep the current execution ahead of a potentially long backlog.
	// A job ID is not a wait handle, especially after a requester cancels.
	// Use immutable IDs for paging. The status order can change between
	// calls, which would skip work or display it twice with an offset.
	// All active jobs plus the newest n jobs contain the first n
	// results, even if every active job is old. Filter by ID before
	// reading large receipts and request lists from the entire history.
	bound := int64(n)
	order := `WHERE id IN (
            SELECT id FROM jobs WHERE status IN ('running','canceling','queued')
            UNION SELECT id FROM (SELECT id FROM jobs ORDER BY id DESC LIMIT ?)
        ) ORDER BY CASE WHEN status IN ('running','canceling') THEN 0
            WHEN status='queued' THEN 1 ELSE 2 END, id DESC`
	if after != jobsByStatus {
		order = "WHERE id>? ORDER BY id"
		bound = after
	}
	rows, err := q.Query(`SELECT id,status,input,submitted,coalesce(started,0),coalesce(finished,0),attempts,
        coalesce(json_extract(result,'$.result.outcome'),''),coalesce(json_extract(result,'$.stale'),''),
        coalesce(json_extract(result,'$.result.valid'),0),
        (SELECT json_group_array(id ORDER BY id) FROM requests WHERE job=jobs.id),
        (SELECT json_group_array(id ORDER BY id) FROM requests WHERE job=jobs.id AND canceled IS NOT NULL),
        (SELECT coalesce(min(CASE WHEN worker=? THEN id END),min(id),0)
           FROM requests WHERE job=jobs.id AND canceled IS NULL
             AND ((jobs.status IN ('queued','running') AND receipt IS NULL)
               OR (jobs.status='finished' AND receipt IS NOT NULL)))
        FROM jobs `+order+" LIMIT ?", worker, bound, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []M{}
	for rows.Next() {
		var id, submitted, started, finished, request int64
		var raw, status, outcome, stale, requests, canceled string
		var attempts int
		var valid bool
		if err = rows.Scan(&id, &status, &raw, &submitted, &started, &finished, &attempts, &outcome, &stale, &valid, &requests, &canceled, &request); err != nil {
			return nil, err
		}
		var in Input
		if err = json.Unmarshal([]byte(raw), &in); err != nil {
			return nil, err
		}
		row := M{"id": id, "status": status, "requests": json.RawMessage(requests), "submitted": submitted, "started": started, "finished": finished, "attempts": attempts,
			"selector": in.Selector, "task": in.Task, "commit": in.Commit, "profile": in.Recipe.Profile, "final": in.Final, "outcome": outcome, "valid": valid, "stale": stale}
		if in.Historical != "" {
			row["checkpoint"] = in.Historical
		}
		if in.Export != "" {
			row["export"] = in.Export
		}
		if canceled != "[]" {
			row["canceled_requests"] = json.RawMessage(canceled)
		}
		if request != 0 {
			if status == "finished" {
				row["receipt_request"] = request
			} else {
				row["wait_request"] = request
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
