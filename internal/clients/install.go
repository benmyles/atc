package clients

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/benmyles/atc/skills"
	"golang.org/x/sys/unix"
	"mvdan.cc/sh/v3/syntax"
)

var roles = []string{"atc-lead/SKILL.md", "atc-worker/SKILL.md"}

// Copies outside the installer's normal destinations can be recognized
// only by exact content at a known path. Do not follow links or remove
// personal variants with the same name.
func (p fileRoot) includeGuideCopies(files map[string][]byte, bases ...string) error {
	for _, guide := range append([]string{setupGuide}, roles...) {
		want, err := skills.Files.ReadFile(guide)
		if err != nil {
			return err
		}
		for _, base := range bases {
			file := filepath.Join(base, "skills", guide)
			if _, managed := files[file]; managed {
				continue
			}
			if got, err := p.read(file); err == nil && bytes.Equal(got, want) {
				files[file] = want
			}
		}
	}
	return nil
}

// fileRoot pins a checkout for project files, or / for absolute personal
// paths. Opening each component without following links prevents a switch
// to another directory through a symlink during setup.
type fileRoot int

func openProject(root string, writing bool) (fileRoot, error) {
	if !filepath.IsAbs(root) {
		return -1, errors.New("expected an absolute checkout root")
	}
	fd, err := unix.Open(root, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if writing {
		home, e := os.UserHomeDir()
		var here, userDir unix.Stat_t
		if e != nil || unix.Stat(home, &userDir) != nil || unix.Fstat(fd, &here) != nil ||
			here.Dev == userDir.Dev && here.Ino == userDir.Ino || filepath.Clean(root) == "/" {
			unix.Close(fd)
			return -1, errors.New("choose a project checkout outside the home directory root")
		}
		if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
			unix.Close(fd)
			return -1, fmt.Errorf("lock project for client setup: %w", err)
		}
	}
	return fileRoot(fd), nil
}
func (p fileRoot) close() { unix.Close(int(p)) }

func (p fileRoot) directory(file string, create bool) (int, error) {
	dir := int(p)
	path := filepath.Dir(file)
	if path == "/" {
		path = "."
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, name := range parts {
		const flags = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
		next, err := unix.Openat(dir, name, flags, 0)
		if errors.Is(err, unix.ENOENT) && create {
			err = unix.Mkdirat(dir, name, 0755)
			if err == nil || errors.Is(err, unix.EEXIST) {
				next, err = unix.Openat(dir, name, flags, 0)
			}
		}
		if dir != int(p) {
			unix.Close(dir)
		}
		if err != nil {
			component := strings.Join(parts[:i+1], "/")
			if filepath.IsAbs(path) {
				component = "/" + component
			}
			return -1, &os.PathError{Op: "open directory", Path: component, Err: err}
		}
		dir = next
	}
	return dir, nil
}
func readAt(dir int, name string) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("expected an owned regular file with one link")
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, errors.New("client file exceeds 2 MiB")
	}
	return data, err
}
func (p fileRoot) read(file string) ([]byte, error) {
	dir, err := p.directory(file, false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	return readAt(dir, filepath.Base(file))
}

// Take the file out of the active name before the final check. Restore
// a concurrent replacement without overwriting a second racing writer.
func removeAt(dir int, file string, matches func(string) bool) error {
	name := filepath.Base(file)
	var nonce [16]byte
	rand.Read(nonce[:])
	tmp := fmt.Sprintf(".atc-%x", nonce)
	if err := unix.Renameat2(dir, name, dir, tmp, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	restore := func(cause error) error {
		if err := unix.Renameat2(dir, tmp, dir, name, unix.RENAME_NOREPLACE); err != nil {
			return fmt.Errorf("%w, preserved at %q", cause, filepath.Join(filepath.Dir(file), tmp))
		}
		return fmt.Errorf("%w, left in place", cause)
	}
	if !matches(tmp) {
		return restore(errors.New("changed during removal"))
	}
	if err := unix.Unlinkat(dir, tmp, 0); err != nil {
		return restore(err)
	}
	return unix.Fsync(dir)
}

// Use a hidden sibling and rename without replacement. Even a racing editor
// creating the destination cannot lose its file.
func (p fileRoot) update(file string, data []byte, remove bool) error {
	dir, err := p.directory(file, !remove)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	name := filepath.Base(file)
	if remove {
		err = removeAt(dir, file, func(tmp string) bool {
			got, e := readAt(dir, tmp)
			return e == nil && bytes.Equal(got, data)
		})
		if err != nil {
			return err
		}
		if name == "SKILL.md" {
			// Leave user additions and shared parent directories alone.
			path := filepath.Dir(file)
			if parent, e := p.directory(path, false); e == nil {
				defer unix.Close(parent)
				_ = unix.Unlinkat(parent, filepath.Base(path), unix.AT_REMOVEDIR)
			}
		}
		return nil
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	tmp := fmt.Sprintf(".atc-%x", nonce)
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0644)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(dir, tmp, 0)
	f := os.NewFile(uintptr(fd), tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = unix.Renameat2(dir, tmp, dir, name, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return unix.Fsync(dir)
}

var droidFallbacks = []string{".factory/hooks/hooks.json", ".factory/settings.json"}

// A moved executable changes every generated command. Recover only the
// quoted path from the first handler and regenerate the entire file. No
// command from client settings is ever evaluated. Accept the extra LF
// emitted by older versions of "atc hooks" as well.
func generatedHooks(host string, data []byte) bool {
	_, rest, ok := bytes.Cut(data, []byte(`"command": `))
	var cmd string
	if !ok || json.NewDecoder(bytes.NewReader(rest)).Decode(&cmd) != nil {
		return false
	}
	raw, ok := strings.CutSuffix(cmd, "' hook "+host)
	if !ok || !strings.HasPrefix(raw, "'") {
		return false
	}
	path := strings.ReplaceAll(raw[1:], "'\\''", "'")
	if filepath.Base(path) != "atc" {
		return false
	}
	want, err := hooksFor(host, path)
	return err == nil && (bytes.Equal(data, want) || bytes.Equal(data, append(want, '\n')))
}

// Factory gives standalone hooks precedence. Never shadow an existing
// alternative, including a settings file with manually merged ATC handlers.
func (p fileRoot) settings(host string) (string, []byte, error) {
	path := hosts[host].file
	data, err := p.read(path)
	if host == "droid" && errors.Is(err, unix.ENOENT) {
		for _, fallback := range droidFallbacks {
			b, e := p.read(fallback)
			if errors.Is(e, unix.ENOENT) {
				continue
			}
			if fallback == ".factory/settings.json" && e == nil {
				var cfg map[string]json.RawMessage
				if json.Unmarshal(b, &cfg) == nil && cfg != nil && cfg["hooks"] == nil {
					break // No embedded hooks. A standalone file is safe.
				}
			}
			return fallback, b, e
		}
	}
	return path, data, err
}

// Install is explicit, idempotent and checks every destination before writing.
// A customized file is never implicitly merged, reformatted or removed.
func Install(root, host string, remove bool) (any, error) {
	host = canonical(host)
	targets := []string{host}
	if host == "all" {
		targets = names
	} else if _, ok := hosts[host]; !ok {
		return nil, ErrClient
	}
	p, err := openProject(root, true)
	if err != nil {
		return nil, err
	}
	defer p.close()
	files := map[string][]byte{}
	for _, target := range targets {
		h := hosts[target]
		cfg, err := Hooks(target)
		if err != nil {
			return nil, err
		}
		path, current, err := p.settings(target)
		switch {
		case errors.Is(err, unix.ENOENT), bytes.Equal(current, cfg) && path == h.file:
			files[h.file] = cfg
		case err != nil:
			return nil, fmt.Errorf("%s: %w", path, err)
		case remove && path == h.file && generatedHooks(target, current):
			files[h.file] = current
		case !remove && configured(target, path, current):
			// Keep the user's formatting and unrelated settings intact.
		case remove && json.Valid(current) && !configured(target, path, current) && !manualHandler(target, path, current):
			// A file with unrelated settings is never a removal target.
		case remove:
			return nil, fmt.Errorf("%w. %s differs, no files changed. Remove ATC groups manually before uninstalling", ErrConflict, path)
		default:
			return nil, fmt.Errorf("%w. %s differs, no files changed. Merge atc hooks %s manually first", ErrConflict, path, target)
		}
		if remove && target == "droid" && path == h.file && current != nil && files[h.file] != nil {
			// Removing the primary file can activate a previously
			// shadowed manual configuration. Inspect it before any write.
			for _, alternate := range droidFallbacks {
				data, e := p.read(alternate)
				if errors.Is(e, unix.ENOENT) {
					continue
				}
				if e != nil || !json.Valid(data) || manualHandler(target, alternate, data) {
					return nil, fmt.Errorf("%w. Inspect %s for additional Droid hooks and remove any manual ATC handlers before uninstalling", ErrConflict, alternate)
				}
			}
		}
		shared := false
		if remove {
			for _, other := range names {
				if hosts[other].skills == h.skills && !slices.Contains(targets, other) {
					path, data, err := p.settings(other)
					if !errors.Is(err, unix.ENOENT) && (err != nil || !json.Valid(data) || manualHandler(other, path, data)) {
						shared = true
					}
				}
			}
		}
		if shared {
			continue
		}
		for _, role := range roles {
			if !remove && target == "droid" {
				// Droid also discovers .agents/skills. A second definition
				// in .factory/skills would silently take precedence.
				alternate := filepath.Join(".factory/skills", role)
				if _, err := p.read(alternate); !errors.Is(err, unix.ENOENT) {
					return nil, fmt.Errorf("%w. Check %s for a duplicate Droid skill before installation", ErrConflict, alternate)
				}
			}
			data, err := skills.Files.ReadFile(role)
			if err != nil {
				return nil, err
			}
			files[filepath.Join(h.skills, role)] = data
		}
	}
	if remove && host == "all" {
		if err := p.includeGuideCopies(files, ".agents", ".claude", ".codex", ".factory", ".agent", ".gemini"); err != nil {
			return nil, err
		}
	}
	changed, err := p.apply(files, remove)
	if err != nil {
		return nil, err
	}
	return map[string]any{"hosts": targets, "removed": remove, "changed": changed}, nil
}

// A missing skill directory will be created under the nearest existing
// ancestor. Check that directory before publishing an earlier client file.
func (p fileRoot) writable(file string, create bool) error {
	for {
		dir, err := p.directory(file, false)
		if err == nil {
			defer unix.Close(dir)
			return unix.Faccessat(dir, ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS)
		}
		parent := filepath.Dir(file)
		if !create || !errors.Is(err, unix.ENOENT) || parent == file {
			return err
		}
		file = parent
	}
}

// Check the whole selection before writing. On a later I/O failure return
// only paths completed so far, in the same order as a successful run.
func (p fileRoot) apply(files map[string][]byte, remove bool) ([]string, error) {
	paths := make([]string, 0, len(files))
	for file := range files {
		paths = append(paths, file)
	}
	slices.Sort(paths)
	changed := []string{}
	var pending []string
	for _, file := range paths {
		current, err := p.read(file)
		switch {
		case errors.Is(err, unix.ENOENT):
			if !remove {
				pending = append(pending, file)
			}
		case err != nil:
			var component *os.PathError
			if errors.As(err, &component) {
				return changed, fmt.Errorf("%w. Cannot open directory %q without following links. No changes made. %v", ErrConflict, component.Path, component.Err)
			}
			return changed, fmt.Errorf("%w. Cannot inspect %q. No changes made. %v", ErrConflict, file, err)
		case !bytes.Equal(current, files[file]):
			if filepath.Base(file) == "SKILL.md" {
				role := strings.TrimPrefix(filepath.Base(filepath.Dir(file)), "atc-")
				return changed, fmt.Errorf("%w. %q differs, no files changed. Preserve your copy and compare it with atc help %s", ErrConflict, file, role)
			}
			return changed, fmt.Errorf("%w. %q differs, no files changed. Preserve and review your local version", ErrConflict, file)
		case remove:
			pending = append(pending, file)
		}
	}
	for _, file := range pending {
		if err := p.writable(file, !remove); err != nil {
			return changed, fmt.Errorf("%w. Cannot update %q. No files changed. %v", ErrConflict, file, err)
		}
	}
	for i, file := range pending {
		if err := p.update(file, files[file], remove); err != nil {
			return changed, fmt.Errorf("%q: %w (completed %d of %d, inspect before repeating)", file, err, i, len(pending))
		}
		changed = append(changed, file)
	}
	return changed, nil
}

// Like the CLI, allow global options between "hook" and the client name.
func hookHost(args []string) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			if i+1 < len(args) {
				return canonical(args[i+1])
			}
		case arg == "--as", arg == "--session":
			i++
		case arg == "--json", strings.HasPrefix(arg, "--as="), strings.HasPrefix(arg, "--session="):
			continue
		default:
			return canonical(arg)
		}
	}
	return ""
}

func hookCommand(host, command string) bool {
	matches := func(args []string) bool {
		for i, arg := range args {
			if arg != "hook" || i+1 == len(args) {
				continue
			}
			target := hookHost(args[i+1:])
			// A direct atc hook with a variable host may still be active.
			if target == host || target == "" && i > 0 && filepath.Base(args[i-1]) == "atc" {
				return true
			}
		}
		return false
	}
	// Preserve detection of commands embedded in a wrapper's quoted script.
	if matches(strings.FieldsFunc(command, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("'\";&|()", r)
	})) {
		return true
	}
	// Resolve continued lines, adjacent quoted words and redirections
	// without evaluating a command from the user's settings.
	script, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return false
	}
	found := false
	syntax.Walk(script, func(n syntax.Node) bool {
		if call, ok := n.(*syntax.CallExpr); ok && !found {
			args := make([]string, len(call.Args))
			for i, word := range call.Args {
				args[i] = literal(word)
			}
			found = matches(args)
		}
		return !found
	})
	return found
}

// Inspect hook commands in decoded settings. A manual edit can leave
// just one active group, with different quoting, spaces or a client
// alias. Free-form descriptions outside the hooks must not stop removal.
func manualHandler(host, path string, data []byte) bool {
	var settings map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&settings); err != nil {
		return true
	}
	var handlers any = settings
	if host != "agy" && (host != "droid" || filepath.Base(path) == "settings.json") {
		handlers = settings["hooks"]
	}
	var visit func(any) bool
	visit = func(value any) bool {
		switch item := value.(type) {
		case []any:
			return slices.ContainsFunc(item, visit)
		case map[string]any:
			if command, ok := item["command"].(string); ok && hookCommand(host, command) {
				return true
			}
			for _, child := range item {
				if visit(child) {
					return true
				}
			}
		}
		return false
	}
	return visit(handlers)
}

// Inspect describes settings, never whether a client actually trusts or runs
// them. An adjacent unrelated group is allowed after a manual settings merge.
func Inspect(root string) any {
	p, err := openProject(root, false)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	defer p.close()
	result := map[string]any{}
	for _, host := range names {
		h := hosts[host]
		_, binErr := exec.LookPath(host)
		path, data, err := p.settings(host)
		state := "other"
		switch {
		case errors.Is(err, unix.ENOENT):
			state = "missing"
		case err != nil:
			state = "unreadable"
		case !json.Valid(data):
			state = "invalid"
		case configured(host, path, data):
			state = "configured"
		}
		installed := true
		issues := map[string]string{}
		for _, role := range roles {
			file := filepath.Join(h.skills, role)
			data, readErr := p.read(file)
			want, embedErr := skills.Files.ReadFile(role)
			switch {
			case errors.Is(readErr, unix.ENOENT):
				installed = false
				issues[file] = "missing"
			case readErr != nil:
				installed = false
				issues[file] = "unreadable"
			case embedErr != nil || !bytes.Equal(data, want):
				issues[file] = "different"
			}
			if host == "droid" {
				alternate := filepath.Join(".factory/skills", role)
				if _, e := p.read(alternate); e == nil {
					issues[alternate] = "duplicate"
				} else if !errors.Is(e, unix.ENOENT) {
					issues[alternate] = "unreadable"
				}
			}
		}
		report := map[string]any{"path": path, "hooks": state, "skills": installed, "skills_current": len(issues) == 0, "executable": binErr == nil}
		if len(issues) > 0 {
			report["skill_issues"] = issues
		}
		result[host] = report
	}
	return result
}

func configured(host, path string, data []byte) bool {
	want, err := Hooks(host)
	if err != nil {
		return false
	}
	extract := func(b []byte, file string) map[string]any {
		var o map[string]any
		if json.Unmarshal(b, &o) != nil {
			return nil
		}
		switch {
		case host == "agy":
			o, _ = o["atc"].(map[string]any)
			if enabled, ok := o["enabled"].(bool); ok && !enabled {
				return nil
			}
		case host != "droid" || file == ".factory/settings.json":
			o, _ = o["hooks"].(map[string]any)
		}
		return o
	}
	have := extract(data, path)
	for event, raw := range extract(want, hosts[host].file) {
		groups, _ := have[event].([]any)
		if !slices.ContainsFunc(groups, func(g any) bool { return reflect.DeepEqual(g, raw.([]any)[0]) }) {
			return false
		}
	}
	return true
}
