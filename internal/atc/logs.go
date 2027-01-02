package atc

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/runner"
)

func (a *App) jobLog(job int64, attempt int) string {
	return filepath.Join(a.dir, "logs", fmt.Sprintf("%d-%d.log", job, attempt))
}

// Reserving a name precedes dispatch. The runner creates the file only
// after the dispatch marker is durable. A restored queue that lost that
// marker must not silently reissue a command with a surviving log.
func (a *App) checkAttemptLog(job int64, attempt int, path, status string, dispatched bool) error {
	fresh := status == "queued" && attempt == 0 && path == ""
	if !fresh && (attempt <= 0 || path != a.jobLog(job, attempt)) {
		return inconsistent(fmt.Sprintf("job %d has a mismatched log path", job))
	}
	if !dispatched {
		return a.unusedJobLogs(job)
	}
	return nil
}

func (a *App) unusedJobLogs(job int64) error {
	// A restore can roll back the attempt count too.
	for attempt := 1; attempt <= maxJobAttempts; attempt++ {
		_, err := os.Lstat(a.jobLog(job, attempt))
		if err == nil {
			return inconsistent(fmt.Sprintf("job %d attempt %d has a log without a dispatch record", job, attempt))
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Plain output streams the requested range. JSON materializes one page,
// which can stop in the middle of a UTF-8 sequence. Preserve the exact
// bytes in that case too.
func (a *App) logs(id int64, o options) (M, error) {
	var offset int64
	var err error
	if o.has("offset") {
		offset, err = strconv.ParseInt(o.get("offset"), 10, 64)
		if err != nil || offset < 0 {
			return nil, bad("use a nonnegative byte offset")
		}
	}
	limit := int64(runner.MaxLogBytes)
	if a.json {
		limit = 64 << 20
	}
	if o.has("limit") {
		n, err := strconv.ParseInt(o.get("limit"), 10, 64)
		if err != nil || n < 1 || n > limit {
			return nil, bad("log limit must be between 1 and %d bytes", limit)
		}
		limit = n
	}
	var path, recorded sql.NullString
	var status string
	var job int64
	var attempt int
	var r Request
	var truncated, withdrawn, executing bool
	// A valid job path alone cannot establish which request it belongs
	// to. Read the receipt and attempt from the same read-only snapshot.
	err = a.tx(func(tx *sql.Tx) error {
		var e error
		r, e = scanRequest(tx.QueryRow(requestRecords+" WHERE r.id=?", id))
		if e != nil {
			return e
		}
		job, withdrawn = r.Job, r.Status == "canceled"
		return tx.QueryRow(`SELECT attempts,log,status,json_extract(result,'$.result.log'),
			coalesce(json_extract(result,'$.result.truncated'),0),coalesce(json_extract(result,'$.phase')='executing',0)
			FROM jobs WHERE id=?`, job).Scan(&attempt, &path, &status, &recorded, &truncated, &executing)
	})
	if err == sql.ErrNoRows {
		return nil, a.unknownRequest(id)
	}
	if err != nil {
		return nil, err
	}
	canceledLog := func() error {
		return missing("request %d was canceled. No log is available for job %d. Inspect atc --as %s receipt %d", id, job, a.worker, id)
	}
	noLog := !path.Valid || !executing && recorded.String == ""
	if withdrawn && (status == "queued" || noLog) {
		return nil, canceledLog()
	}
	if status == "queued" || status == "running" && noLog {
		return nil, a.pendingRequest(r)
	}
	if noLog {
		return nil, missing("no log recorded for request %d. Inspect atc --as %s receipt %d", id, a.worker, id)
	}
	if attempt <= 0 || path.String != a.jobLog(job, attempt) || recorded.Valid && recorded.String != path.String {
		return nil, inconsistent(fmt.Sprintf("log record disagrees with verification job %d attempt %d", job, attempt))
	}
	if err = private(path.String, false); err != nil {
		if withdrawn && errors.Is(err, os.ErrNotExist) {
			return nil, canceledLog()
		}
		if status == "running" && errors.Is(err, os.ErrNotExist) {
			return nil, a.pendingRequest(r)
		}
		return nil, missing("log unavailable: %v", err)
	}
	f, err := os.Open(path.String)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size > runner.MaxLogBytes {
		return nil, missing("log exceeds the maximum allowed retained size. Inspect the private log file")
	}
	if offset > size {
		return nil, bad("log offset exceeds the %d retained bytes", size)
	}
	n := min(size-offset, limit)
	page := io.NewSectionReader(f, offset, n)
	m := M{"request": id, "job": job, "canceled": withdrawn, "retained_bytes": size, "offset": offset, "bytes": n, "truncated": truncated}
	var notice string
	if withdrawn {
		notice = fmt.Sprintf("Request %d was canceled. Showing the execution log for job %d.\n", id, job)
	} else if size == 0 {
		if status == "running" {
			notice = fmt.Sprintf("Request %d has no output yet. Follow it with atc --as %s wait %d\n", id, a.worker, id)
		} else {
			notice = fmt.Sprintf("Request %d has an empty log. Inspect the result with atc --as %s receipt %d\n", id, a.worker, id)
		}
	}
	if truncated {
		notice += "Log truncated during capture at runner.log_bytes.\n"
	}
	if offset+n < size {
		m["next_offset"] = offset + n
		notice += fmt.Sprintf("More output available. Continue with atc --as %s logs %d --offset %d --limit %d\n", a.worker, id, offset+n, limit)
	}
	if !a.json {
		if _, err = io.CopyN(os.Stdout, page, n); err != nil {
			return nil, err
		}
		return M{"_text": "", "_notice": notice}, nil
	}
	data := make([]byte, n)
	if _, err = io.ReadFull(page, data); err != nil {
		return nil, err
	}
	if utf8.Valid(data) {
		m["log"] = string(data)
	} else {
		m["log_base64"] = data
	}
	return m, nil
}
