package runner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
)

// Store raw command output only in a bounded private file. Never copy
// arbitrary source snippets or process output into notices or receipts.
type commandLog struct {
	file         *os.File
	left         int64
	truncated    bool
	redacted     bool
	err          error
	line, action int
	prefix       []byte
}

func newLog(state, name string, limit int64) (*commandLog, error) {
	dir := filepath.Join(state, "logs")
	if filepath.Dir(name) != dir || name != filepath.Clean(name) {
		return nil, errors.New("expected a fresh log path under state/logs")
	}
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if _, err := dirID(dir); err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = defaultLog
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	return &commandLog{file: f, left: limit, line: 1}, nil
}

// Keep absolute log line numbers, but never attribute a later failure to
// an earlier successful installer's diagnostics.
func (l *commandLog) beginCommand() {
	l.action = 0
	l.prefix = l.prefix[:0]
}

func (l *commandLog) Write(p []byte) (int, error) {
	total := len(p)
	if int64(total) > l.left {
		l.truncated = true
		p = p[:l.left]
	}
	if len(p) == 0 || l.err != nil {
		return total, nil
	}
	n, err := l.file.Write(p)
	if err != nil {
		l.err = err
	}
	l.left -= int64(n)
	// Continue draining after disk exhaustion so an installer cannot hang
	// on a full pipe. Close reports the error and denies evidence.
	p = p[:n]
	for len(p) > 0 && l.action == 0 {
		line, tail, found := bytes.Cut(p, []byte{'\n'})
		l.prefix = append(l.prefix, line[:min(len(line), 512-len(l.prefix))]...)
		if !found {
			break
		}
		l.inspect()
		l.line++
		l.prefix = l.prefix[:0]
		p = tail
	}
	if l.action != 0 {
		l.line += bytes.Count(p, []byte{'\n'})
	}
	return total, nil
}

func (l *commandLog) inspect() {
	if l.action != 0 {
		return
	}
	line := bytes.ToLower(l.prefix)
	for _, needle := range []string{"error", "fail", "panic", "fatal", "missing", "exception", "assert", "invalid"} {
		if bytes.Contains(line, []byte(needle)) {
			l.action = l.line
			return
		}
	}
}

func (l *commandLog) close() error {
	l.inspect()
	err := errors.Join(l.err, l.file.Sync(), l.file.Close())
	if err != nil {
		return fmt.Errorf("persist verification log: %w", err)
	}
	return nil
}

var sensitive = regexp.MustCompile(`(?i)(^|_)(auth|authorization|cookie|credential[s]?|dsn|key|password|passwd|secret|token|database_url)(_|$)`)

// Preserve raw diagnostics except for literal sensitive settings explicitly
// passed to a trusted command. Match across writes and prefer the longest
// value when one secret is a prefix of another.
type protectedOutput struct {
	log     *commandLog
	values  map[byte][][]byte
	pending []byte
}

// The installer and check share a log and an installation, even when they
// receive different settings. Protect values from all phases without adding
// any of those settings to another command's environment.
func (r Recipe) protectLog(log *commandLog) *protectedOutput {
	settings := map[string]string{}
	add := func(names []string) {
		for _, name := range names {
			settings[name] = os.Getenv(name)
		}
	}
	add(r.Env)
	for _, step := range r.Prepare {
		add(step.Env)
	}
	return protected(log, settings)
}

func protected(log *commandLog, env map[string]string) *protectedOutput {
	w := &protectedOutput{log: log, values: make(map[byte][][]byte)}
	for name, value := range env {
		if value != "" && sensitive.MatchString(name) {
			key := value[0]
			w.values[key] = append(w.values[key], []byte(value))
		}
	}
	for _, list := range w.values {
		sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	}
	return w
}

func (w *protectedOutput) Write(p []byte) (int, error) {
	if len(w.values) == 0 {
		return w.log.Write(p)
	}
	w.pending = append(w.pending, p...)
	w.emit(false)
	return len(p), nil
}

func (w *protectedOutput) flush() { w.emit(true) }

func (w *protectedOutput) emit(final bool) {
	p := w.pending
	start, i := 0, 0
next:
	for i < len(p) {
		for _, value := range w.values[p[i]] {
			if !final && len(p)-i < len(value) && bytes.HasPrefix(value, p[i:]) {
				break next
			}
			if bytes.HasPrefix(p[i:], value) {
				_, _ = w.log.Write(p[start:i])
				_, _ = w.log.Write([]byte("[redacted]"))
				w.log.redacted = true
				i += len(value)
				start = i
				continue next
			}
		}
		i++
	}
	_, _ = w.log.Write(p[start:i])
	w.pending = append(w.pending[:0], p[i:]...)
}
