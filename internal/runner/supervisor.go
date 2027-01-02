package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type invocation struct {
	// Filesystem paths and environment values can contain non-UTF-8
	// bytes. JSON strings would rewrite them before exec.
	Path, Dir     []byte
	Args          []string
	Env           [][]byte
	CPU, MemoryMB int
	Writer        string
	Guards        int
}

type execution struct {
	ExitCode int
	Signal   syscall.Signal
	// Positive confirmation that no project process was started. A
	// missing supervisor report must never be interpreted as this case.
	NotStarted bool
	Error      string
	Orphans    bool
	ElapsedCPU int64
	PeakKB     int64
}

// Supervise handles one private subprocess of the current executable. Call
// this at the beginning of main (and TestMain). Linux subreaper state is
// process-wide. A separate process lets us reap *only* this invocation's
// children, even when a command double forks or changes process group.
func Supervise() bool {
	if len(os.Args) != 2 || os.Args[1] != "_atc-supervise" || os.Getenv("ATC_SUPERVISOR") != "1" {
		return false
	}
	runtime.LockOSThread()
	stop, out := os.NewFile(3, "stop"), os.NewFile(4, "report")
	if stop == nil || out == nil {
		return true
	}
	defer stop.Close()
	defer out.Close()
	unix.CloseOnExec(3)
	unix.CloseOnExec(4)
	unix.CloseOnExec(5)
	unix.CloseOnExec(6)
	var spec invocation
	if err := json.NewDecoder(os.Stdin).Decode(&spec); err != nil {
		return true
	}
	// The supervisor shares the coordinator's locks until it has reaped
	// the command and its descendants, including after coordinator death.
	// Keep these descriptors private to the supervisor.
	for i := 0; i < spec.Guards; i++ {
		unix.CloseOnExec(7 + i)
	}
	result := supervise(spec, stop)
	if spec.Writer != "" && (result.Error == "" || result.NotStarted) {
		// This file description and its exclusive lock survive the
		// coordinator's death. Mark confirmed shutdown before trying to
		// reply on a potentially disconnected report pipe.
		guard := os.NewFile(7, "verification guard")
		defer guard.Close()
		if _, err := guard.WriteAt([]byte(spec.Writer), 0); err != nil {
			result.Error = err.Error()
		} else if err := guard.Sync(); err != nil {
			result.Error = err.Error()
		}
	}
	if len(result.Error) > 2048 {
		result.Error = result.Error[:2048]
	}
	// A filesystem error or the length cap can leave invalid UTF-8.
	// Normalize it before encoding so the report round-trips exactly.
	result.Error = strings.ToValidUTF8(result.Error, "\ufffd")
	// Missing/invalid reports are infrastructure failures to the caller.
	_ = json.NewEncoder(out).Encode(result)
	return true
}

func supervise(spec invocation, stop *os.File) execution {
	r := execution{ExitCode: -1, NotStarted: true}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		r.Error = fmt.Sprintf("enable child supervision: %v", err)
		return r
	}
	if spec.CPU > 0 {
		var available, chosen unix.CPUSet
		if err := unix.SchedGetaffinity(0, &available); err != nil {
			r.Error = err.Error()
			return r
		}
		for i := 0; i < 1024 && chosen.Count() < spec.CPU; i++ {
			if available.IsSet(i) {
				chosen.Set(i)
			}
		}
		if err := unix.SchedSetaffinity(0, &chosen); err != nil {
			r.Error = err.Error()
			return r
		}
	}
	args := append([]string{string(spec.Path)}, spec.Args...)
	if spec.MemoryMB > 0 {
		// Apply the address-space limit only to the child. Applying it to
		// this Go process could disable the reaper during an allocation.
		args = append([]string{"/usr/bin/prlimit", fmt.Sprintf("--as=%d", int64(spec.MemoryMB)<<20), "--"}, args...)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = string(spec.Dir)
	cmd.Env = make([]string, len(spec.Env))
	for i, pair := range spec.Env {
		cmd.Env[i] = string(pair)
	}
	cmd.Stdout, cmd.Stderr = os.NewFile(5, "stdout"), os.NewFile(6, "stderr")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		r.Error = err.Error()
		return r
	}
	r.NotStarted = false
	done, stopped := make(chan error, 1), make(chan struct{})
	go func() { done <- cmd.Wait() }()
	go func() { var b [1]byte; _, _ = stop.Read(b[:]); close(stopped) }()
	var err error
	select {
	case err = <-done:
	case <-stopped: // cancellation or the coordinator was killed
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		err = <-done
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			r.Error = err.Error()
		}
	}
	if cmd.ProcessState != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			r.Signal = status.Signal()
		}
		r.ElapsedCPU = (cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()).Milliseconds()
		r.PeakKB = cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
	}
	r.Orphans, err = reap()
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

// Only the dedicated supervisor waits on these adopted children. Their
// PIDs cannot be reused between reading /proc and signaling them because
// we don't reap a zombie until the next loop iteration.
func reap() (bool, error) {
	surviving := false
	// Some runtimes (notably Erlang) use small helpers which finish
	// immediately after the parent. Allow a short, bounded drain period.
	grace := time.Now().Add(50 * time.Millisecond)
	deadline := time.Now().Add(5 * time.Second)
	for {
		pid, err := unix.Wait4(-1, nil, unix.WNOHANG, nil)
		if err == unix.ECHILD {
			return surviving, nil
		}
		if err == unix.EINTR || pid > 0 {
			continue
		}
		if err != nil {
			return true, err
		}
		if time.Now().Before(grace) {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		surviving = true
		if time.Now().After(deadline) {
			return true, errors.New("could not confirm all descendants exited")
		}
		paths, err := filepath.Glob("/proc/self/task/*/children")
		if err != nil {
			return true, err
		}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return true, err
			}
			for _, s := range strings.Fields(string(data)) {
				child, err := strconv.Atoi(s)
				if err != nil || child <= 1 {
					return true, errors.New("invalid child process ID")
				}
				if err := unix.Kill(child, unix.SIGKILL); err != nil && err != unix.ESRCH {
					return true, err
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Use dedicated command output descriptors. Diagnostics emitted by the Go
// supervisor itself (including coverage reports) must never enter raw logs.
type stream struct {
	read, write *os.File
	drained     chan error
}

func pipeOutput(w io.Writer) (*stream, error) {
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	if w == nil {
		w = io.Discard
	}
	s := &stream{read, write, make(chan error, 1)}
	go func() {
		_, err := io.Copy(w, read)
		read.Close()
		s.drained <- err
	}()
	return s, nil
}

func (s *stream) drain() error {
	s.write.Close()
	// A killed supervisor may have left an unclosed pipe.
	_ = s.read.SetReadDeadline(time.Now().Add(time.Second))
	return <-s.drained
}

func invoke(ctx context.Context, spec invocation, timeout int, stdout, stderr io.Writer, guards ...*os.File) (execution, error) {
	result := execution{ExitCode: -1, NotStarted: true}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	self, err := os.Executable()
	if err != nil {
		return result, err
	}
	spec.Guards = len(guards)
	data, err := json.Marshal(spec)
	if err != nil {
		return result, err
	}
	stop, cancelPipe, err := os.Pipe()
	if err != nil {
		return result, err
	}
	defer stop.Close()
	defer cancelPipe.Close()
	report, send, err := os.Pipe()
	if err != nil {
		return result, err
	}
	defer report.Close()
	defer send.Close()
	out, err := pipeOutput(stdout)
	if err != nil {
		return result, err
	}
	errout := out
	if stdout == nil || !reflect.TypeOf(stdout).Comparable() || stdout != stderr {
		errout, err = pipeOutput(stderr)
		if err != nil {
			_ = out.drain()
			return result, err
		}
	}
	cmd := exec.Command(self, "_atc-supervise")
	cmd.Env = []string{"ATC_SUPERVISOR=1", "GORACE=atexit_sleep_ms=0"}
	cmd.ExtraFiles = []*os.File{stop, send, out.write, errout.write}
	cmd.ExtraFiles = append(cmd.ExtraFiles, guards...)
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = time.Second
	if timeout == 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	if err := cmd.Start(); err != nil {
		_ = out.drain()
		if errout != out {
			_ = errout.drain()
		}
		return result, err
	}
	// The supervisor may now have started a process. Only a complete
	// report can establish otherwise.
	result.NotStarted = false
	_ = stop.Close()
	_ = send.Close()
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = cancelPipe.Close()
		case <-done:
		}
	}()
	// Drain the bounded report while the supervisor can still write.
	// Waiting for exit first can stall on a long serialized diagnostic.
	reported, reportErr := readSupervisorReport(report)
	_ = report.Close()
	err = cmd.Wait()
	close(done)
	err = errors.Join(err, out.drain())
	if errout != out {
		err = errors.Join(err, errout.drain())
	}
	if err != nil {
		return result, fmt.Errorf("supervisor failed: %w", err)
	}
	if reportErr != nil {
		return result, fmt.Errorf("missing supervisor report: %w", reportErr)
	}
	result = reported
	if result.Error != "" {
		return result, errors.New(result.Error)
	}
	return result, ctx.Err()
}

func readSupervisorReport(r io.Reader) (execution, error) {
	unknown := execution{ExitCode: -1}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return unknown, err
	}
	if len(data) > limit {
		return unknown, errors.New("oversized report")
	}
	var reported execution
	if err := json.Unmarshal(data, &reported); err != nil {
		return unknown, err
	}
	// This private pipe uses the same executable on both ends. Require
	// its complete encoding, including zero-valued fields. A partial or
	// duplicate status must never establish success or authorize cleanup.
	encoded, err := json.Marshal(reported)
	if err != nil || !bytes.Equal(bytes.TrimSpace(data), encoded) {
		return unknown, errors.New("incomplete supervisor report")
	}
	if reported.ExitCode < -1 || reported.ExitCode > 255 || reported.ElapsedCPU < 0 || reported.PeakKB < 0 ||
		reported.NotStarted && (reported.Error == "" || reported.ExitCode != -1 || reported.Orphans || reported.ElapsedCPU != 0 || reported.PeakKB != 0) ||
		reported.Signal < 0 || reported.Signal != 0 && (reported.NotStarted || reported.ExitCode != -1) ||
		reported.ExitCode == -1 && reported.Signal == 0 && reported.Error == "" {
		return unknown, errors.New("incomplete or inconsistent process status")
	}
	return reported, nil
}

type CommandError struct {
	ExitCode int
	Signal   syscall.Signal
}

func exitDiagnostic(command string, code int, signal syscall.Signal) string {
	if signal != 0 {
		return fmt.Sprintf("%s terminated by signal %d (%s)", command, signal, signal)
	}
	return fmt.Sprintf("%s exited %d", command, code)
}

func (e *CommandError) Error() string { return exitDiagnostic("quick command", e.ExitCode, e.Signal) }

// CheckQuick inspects the configured live command without running any
// project code. Quick resolves it again when the worker actually runs it.
func CheckQuick(root string, cfg Config) error {
	_, _, err := quickCommand(root, cfg.Quick)
	return err
}

func quickCommand(root string, p Profile) (string, string, error) {
	if err := p.validate("quick"); err != nil {
		return "", "", fmt.Errorf("configure [quick] in atc.toml: %w", err)
	}
	dir, err := workdir(root, p.Cwd)
	if err != nil {
		return "", "", fmt.Errorf("check [quick] cwd %q in the live checkout: %w", p.Cwd, err)
	}
	path := p.Command[0]
	if !filepath.IsAbs(path) && strings.Contains(path, "/") {
		path = commandPath(dir, path)
	}
	path, err = exec.LookPath(path)
	if err != nil {
		return "", "", commandLookupError(p.Command[0], err)
	}
	return dir, path, nil
}

// Quick deliberately uses the development environment. It makes no receipt,
// takes no verification lock, and never touches the private checkout.
func Quick(ctx context.Context, root string, cfg Config, stdout, stderr io.Writer, guards ...*os.File) error {
	p := cfg.Quick
	dir, path, err := quickCommand(root, p)
	if err != nil {
		return err
	}
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") && !strings.HasPrefix(v, "PWD=") && !strings.HasPrefix(v, "ATC_") {
			env = append(env, v)
		}
	}
	env = append(env, "PWD="+dir, "GIT_OPTIONAL_LOCKS=0")
	result, err := invoke(ctx, invocation{Path: []byte(path), Args: p.Command[1:], Dir: []byte(dir), Env: envBytes(env)}, p.Timeout, stdout, stderr, guards...)
	if err != nil {
		return err
	}
	if result.Orphans {
		return errors.New("quick command left background processes running")
	}
	if result.ExitCode != 0 {
		return &CommandError{ExitCode: result.ExitCode, Signal: result.Signal}
	}
	return nil
}

// Keep the original components for exec. Cleaning alias/../tool before
// following a directory link can select an entirely different program.
func commandPath(dir, relative string) string {
	return dir + string(filepath.Separator) + relative
}

func workdir(root, cwd string) (string, error) {
	dir := filepath.Join(root, cwd)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if !within(real, root) || real != dir {
		return "", fmt.Errorf("unsafe command working directory %q", cwd)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("command working directory %q is not a directory", cwd)
	}
	return dir, nil
}
