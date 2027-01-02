package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/benmyles/atc/internal/gitstore"
)

type Request struct {
	Root, State, Store   string
	Format, Commit, Tree string
	Log                  string
	Recipe               Recipe
	Final                bool
}

type Result struct {
	Outcome               string           `json:"outcome"`
	TimeoutPhase          string           `json:"timeout_phase,omitempty"`
	InputValidationFailed bool             `json:"input_validation_failed,omitempty"`
	ExitCode              int              `json:"exit_code"`
	Valid                 bool             `json:"valid"`
	Validation            string           `json:"validation"`
	Diagnostic            string           `json:"diagnostic,omitempty"`
	Timings               map[string]int64 `json:"timings_ms"`
	CPU                   int64            `json:"cpu_ms"`
	PeakKB                int64            `json:"peak_kb"`
	Log                   string           `json:"log,omitempty"`
	Truncated             bool             `json:"truncated,omitempty"`
	Redacted              bool             `json:"redacted,omitempty"`
	FailureLine           int              `json:"failure_line,omitempty"`
	Environment           string           `json:"environment,omitempty"`
	Installation          string           `json:"installation,omitempty"`
	Prepared              []string         `json:"prepared,omitempty"`
	Reused                []string         `json:"reused,omitempty"`
	Slot                  int              `json:"slot,omitempty"`
}

type job struct {
	ctx                 context.Context
	req                 Request
	result              Result
	pool                *pool
	slot                *slot
	log                 *commandLog
	output              *protectedOutput
	repo, home, gitPath string
	lfsPath             string
	gitEnv, paths       []string
	files               map[string]gitstore.Entry
	lfs                 map[string]gitstore.LFSObject
	keys, identities    map[string]string
	uncertain           bool
}

func (q Request) validate() error {
	if err := validateState(q.State); err != nil {
		return err
	}
	if !filepath.IsAbs(q.Root) || q.Recipe.Root != q.Root || within(q.State, q.Root) {
		return errors.New("verification requires private state outside the selected checkout")
	}
	for _, dir := range []string{q.Root, q.Store} {
		path, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(dir) || path != dir {
			return fmt.Errorf("expected canonical absolute directory %q", dir)
		}
	}
	if within(q.Store, q.Root) {
		return errors.New("verification requires an independent Git store")
	}
	size := map[string]int{"sha1": 40, "sha256": 64}[q.Format]
	for _, oid := range []string{q.Commit, q.Tree} {
		if _, err := hex.DecodeString(oid); err != nil || size == 0 || len(oid) != size || oid != strings.ToLower(oid) {
			return errors.New("invalid full commit or tree ID")
		}
	}
	return q.Recipe.Validate()
}

// Run never retries a failed command. The selector and commit come from the
// caller's durable request. Outcome is what the process did and Valid is the
// integrity of the inputs. An application must require both for a pass.
func Run(ctx context.Context, req Request) Result {
	start := time.Now()
	j := job{ctx: ctx, req: req, keys: make(map[string]string)}
	j.result = Result{Outcome: "setup", ExitCode: -1, Validation: "not completed", Timings: map[string]int64{
		"fetch": 0, "checkout": 0, "prepare": 0, "execution": 0, "validation": 0,
	}, Environment: req.Recipe.Environment}
	if err := j.run(); err != nil {
		j.result.Valid = false
		j.result.Diagnostic = err.Error()
		if errors.Is(err, context.Canceled) {
			j.result.Outcome = "canceled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			j.result.Outcome = "timeout"
		}
	}
	j.result.Timings["total"] = time.Since(start).Milliseconds()
	return j.result
}

func (j *job) run() (err error) {
	if err = j.ctx.Err(); err != nil {
		return err
	}
	if err = j.req.validate(); err != nil {
		return err
	}
	// An interrupted coordinator may have released the queue lock just
	// before its dedicated supervisor finishes reaping child processes.
	until := time.Now().Add(300 * time.Millisecond)
	for {
		j.pool, err = openPool(j.req.State, true)
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(until) {
			break
		}
		select {
		case <-j.ctx.Done():
			return j.ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err != nil {
		return err
	}
	defer j.pool.guard.Close()
	j.log, err = newLog(j.req.State, j.req.Log, j.req.Recipe.Limits.LogBytes)
	if err != nil {
		return err
	}
	j.result.Log = j.req.Log
	j.output = j.req.Recipe.protectLog(j.log)
	defer func() {
		j.output.flush()
		err = errors.Join(err, j.log.close())
		j.result.Truncated = j.log.truncated
		j.result.Redacted = j.log.redacted
		if err != nil || j.result.Outcome != "passed" {
			j.result.FailureLine = j.log.action
		}
		if j.slot != nil && !j.uncertain {
			j.slot.Phase = "quarantine"
			j.slot.Writer = ""
			if err == nil && j.result.Valid {
				j.slot.Phase = "idle"
			}
			err = errors.Join(err, j.pool.save())
		}
		// The command can complete but still lack certifiable evidence,
		// for example if the log could not be persisted. Show that reason
		// in the receipt unless an input check already failed.
		if err != nil && !j.result.InputValidationFailed && (j.result.Outcome == "passed" || j.result.Outcome == "failed") {
			j.result.Validation = err.Error()
		}
		if err != nil && j.result.Diagnostic != "" {
			err = fmt.Errorf("%s; %w", j.result.Diagnostic, err)
		}
	}()
	j.slot, err = j.pool.next()
	if err != nil {
		return err
	}
	j.repo, j.home = j.pool.paths(j.slot)
	j.result.Slot = j.slot.Number
	if err := j.resetHome(); err != nil {
		return err
	}
	if err := j.timed("fetch", j.fetch); err != nil {
		return err
	}
	if err := j.timed("checkout", j.checkout); err != nil {
		return err
	}
	if err := j.validate(); err != nil {
		return err
	}
	validation := j.result.Timings["validation"]
	err = j.timed("prepare", j.prepare)
	j.result.Timings["prepare"] -= j.result.Timings["validation"] - validation
	if err != nil {
		return err
	}
	r := j.req.Recipe
	p := Profile{Command: r.Command, Cwd: r.Cwd, Env: r.Env, Timeout: r.Timeout}
	runErr := j.timed("execution", func() error { return j.execute(p, false) })
	checkErr := j.timed("validation", func() error {
		if err := j.validateSources(); err != nil {
			return err
		}
		if err := j.validateInstall(r.Prepare); err != nil {
			return err
		}
		return r.Validate()
	})
	if checkErr != nil {
		j.result.InputValidationFailed = true
		j.result.Validation = checkErr.Error()
	}
	if runErr != nil || checkErr != nil {
		return errors.Join(runErr, checkErr)
	}
	j.result.Valid = true
	j.result.Validation = "detached HEAD, Git metadata, tracked blob IDs, modes and file identities, declared inputs and installation stamps"
	if len(j.lfs) > 0 {
		j.result.Validation += ", Git LFS payload sizes and SHA-256"
	}
	return nil
}

func (j *job) timed(name string, f func() error) error {
	start := time.Now()
	err := f()
	j.result.Timings[name] += time.Since(start).Milliseconds()
	return err
}

func (j *job) validate() error {
	err := j.timed("validation", j.validateSources)
	if err != nil {
		j.result.InputValidationFailed = true
		j.result.Validation = err.Error()
	}
	return err
}

func (j *job) resetHome() error {
	// The package managers' native caches are private to this slot. Finals
	// start with a clean home, including any cached test-result database.
	root, err := os.OpenRoot(j.home)
	if err != nil {
		return err
	}
	defer root.Close()
	var clean func(string) error
	clean = func(dir string) error {
		entries, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := filepath.Join(dir, entry.Name())
			if !j.req.Final && entry.IsDir() {
				switch name {
				case ".cache", ".cargo", ".npm", "go", ".hex", ".mix", ".local/state/jato":
					continue
				case ".local", ".local/state":
					if err := clean(name); err != nil {
						return err
					}
					continue
				}
			}
			if err := removeScratch(root, name); err != nil {
				return err
			}
		}
		return nil
	}
	if err := clean("."); err != nil {
		return err
	}
	return root.Mkdir("tmp", 0700)
}

func (j *job) execute(p Profile, prepare bool) error {
	j.log.beginCommand()
	if err := j.req.Recipe.Validate(); err != nil {
		return err
	}
	dir, err := workdir(j.repo, p.Cwd)
	if err != nil {
		return fmt.Errorf("check cwd %q in the pinned checkout: %w", p.Cwd, err)
	}
	env, err := environment(j.req.Root, j.home, p.Env)
	if err != nil {
		return err
	}
	env["PWD"] = dir
	path := p.Command[0]
	if !filepath.IsAbs(path) && strings.Contains(path, "/") {
		path = commandPath(dir, path)
		if !within(filepath.Clean(path), j.repo) {
			return errors.New("relative command outside verification checkout")
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return commandLookupError(p.Command[0], fmt.Errorf("cannot resolve command %q in the pinned checkout. Check cwd and ensure the selected revision tracks the executable: %w", p.Command[0], err))
		}
		rel, err := filepath.Rel(j.repo, real)
		if err != nil || !localPath(rel) || j.files[rel].Mode != "100755" {
			return errors.New("relative command must be a tracked executable inside the verification checkout")
		}
	} else {
		path, err = executable(path, env["PATH"], j.req.Root)
		if err != nil {
			return err
		}
	}
	limits := j.req.Recipe.Limits
	var writer [16]byte
	if _, err := rand.Read(writer[:]); err != nil {
		return err
	}
	j.slot.Writer = hex.EncodeToString(writer[:])
	if err := j.pool.save(); err != nil {
		return err
	}
	result, err := invoke(j.ctx, invocation{
		Path: []byte(path), Dir: []byte(dir), Args: p.Command[1:], Env: envBytes(envStrings(env)),
		CPU: limits.CPU, MemoryMB: limits.MemoryMB, Writer: j.slot.Writer,
	}, p.Timeout, j.output, j.output, j.pool.guard)
	j.result.CPU += result.ElapsedCPU
	j.result.PeakKB = max(j.result.PeakKB, result.PeakKB)
	// A successful installer is not the check. If a later setup step
	// fails, the request has no test exit status.
	if !prepare || result.ExitCode != 0 {
		j.result.ExitCode = result.ExitCode
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			j.result.TimeoutPhase = "execution"
			if prepare {
				j.result.TimeoutPhase = "prepare"
			}
		}
		if !result.NotStarted && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			j.uncertain = true
		}
		return err
	}
	if !prepare {
		j.result.Outcome = "passed"
		if result.ExitCode != 0 {
			j.result.Outcome = "failed"
			j.result.Diagnostic = exitDiagnostic("check", result.ExitCode, result.Signal)
		}
	}
	if result.Orphans {
		return errors.New("command left background processes running; descendants terminated")
	}
	if prepare && result.ExitCode != 0 {
		return errors.New(exitDiagnostic("installer", result.ExitCode, result.Signal))
	}
	// Stop before another command. Closing the log reports the original
	// write failure once, including after the check itself.
	if prepare && j.log.err != nil {
		return errors.New("installer output could not be recorded")
	}
	return nil
}
