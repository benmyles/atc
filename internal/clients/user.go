package clients

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/benmyles/atc/skills"
	"golang.org/x/sys/unix"
)

const setupGuide = "atc-setup/SKILL.md"

// UserChanges describes only files actually changed. The executable, if
// present, was the last removal. No checkout or ATC state is needed.
type UserChanges struct {
	Changed []string `json:"changed"`
	Binary  string   `json:"binary,omitempty"`
}

// Codex, Droid and Antigravity discover the same personal skills directory.
// Installing duplicate definitions can shadow the shared guide.
func (p fileRoot) personalFiles(home string, remove bool) (map[string][]byte, error) {
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(claude) || filepath.Clean(claude) == "/" {
		return nil, fmt.Errorf("%w. CLAUDE_CONFIG_DIR must name an absolute user configuration directory", ErrConflict)
	}
	data, err := skills.Files.ReadFile(setupGuide)
	if err != nil {
		return nil, err
	}
	shared := filepath.Join(home, ".agents")
	files := map[string][]byte{
		filepath.Join(shared, "skills", setupGuide): data,
		filepath.Join(claude, "skills", setupGuide): data,
	}
	if !remove {
		return files, nil
	}

	// Earlier manual installations may have used a client-specific
	// directory, or copied "atc hooks HOST" into a personal hook file.
	codex := filepath.Join(home, ".codex")
	if dir := os.Getenv("CODEX_HOME"); filepath.IsAbs(dir) && filepath.Clean(dir) != "/" {
		codex = dir
	}
	factory := filepath.Join(home, ".factory")
	agy := filepath.Join(home, ".gemini/config")
	if err := p.includeGuideCopies(files, shared, claude, codex, factory, agy,
		filepath.Join(home, ".claude"), filepath.Join(home, ".codex"), filepath.Join(home, ".agent"),
		filepath.Join(home, ".gemini"), filepath.Join(home, ".gemini/antigravity"),
		filepath.Join(home, ".gemini/antigravity-cli"), filepath.Join(home, ".gemini/antigravity-ide")); err != nil {
		return nil, err
	}
	// A custom profile doesn't retire hooks in the default profile.
	// Check both before removing any personal files or the binary.
	for _, h := range []struct{ host, base, name string }{
		{"codex", codex, "hooks.json"}, {"claude", claude, "settings.json"},
		{"codex", filepath.Join(home, ".codex"), "hooks.json"},
		{"claude", filepath.Join(home, ".claude"), "settings.json"},
		{"droid", factory, "hooks.json"}, {"droid", factory, "hooks/hooks.json"},
		{"droid", factory, "settings.json"}, {"agy", agy, "hooks.json"},
	} {
		path := filepath.Join(h.base, h.name)
		if _, managed := files[path]; managed {
			continue
		}
		got, err := p.read(path)
		if err != nil {
			continue // Never modify unreadable or linked personal settings.
		}
		if generatedHooks(h.host, got) {
			files[path] = got
		} else if json.Valid(got) && manualHandler(h.host, path, got) {
			return nil, fmt.Errorf("%w. Remove manually merged ATC hooks in %q before uninstalling. No changes made", ErrConflict, path)
		}
	}
	return files, nil
}

// Only unlink the actual running executable. An old process must not
// remove a newer binary that has taken its place during an upgrade.
type installedBinary struct {
	dir     int
	path    string
	running unix.Stat_t
}

func (b *installedBinary) matches(name string) bool {
	var st unix.Stat_t
	return unix.Fstatat(b.dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 1 && st.Uid == uint32(os.Geteuid()) &&
		st.Dev == b.running.Dev && st.Ino == b.running.Ino
}

func executableForRemoval() (*installedBinary, error) {
	path, err := os.Executable()
	if err != nil {
		return nil, err
	}
	invoked, err := exec.LookPath(os.Args[0])
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(invoked)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || filepath.Base(path) != "atc" {
		return nil, fmt.Errorf("%w. Run uninstall directly from the installed atc file, or use atc uninstall --keep-binary", ErrConflict)
	}
	b := &installedBinary{path: path}
	if err = unix.Stat("/proc/self/exe", &b.running); err != nil {
		return nil, err
	}
	b.dir, err = unix.Open(filepath.Dir(path), unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if !b.matches(filepath.Base(path)) || unix.Faccessat(b.dir, ".", unix.W_OK|unix.X_OK, unix.AT_EACCESS) != nil {
		unix.Close(b.dir)
		return nil, fmt.Errorf("%w. Cannot safely remove %q. Use atc uninstall --keep-binary for a package-managed executable", ErrConflict, path)
	}
	return b, nil
}

// InstallUser uses the same descriptor-relative no-replace operations as
// project setup. All paths are absolute, including a custom Claude root.
func InstallUser(remove, keepBinary bool) (UserChanges, error) {
	changes := UserChanges{Changed: []string{}}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		return changes, fmt.Errorf("%w. Set HOME to an absolute user home directory", ErrConflict)
	}
	lock, err := unix.Open(home, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return changes, fmt.Errorf("open home for ATC skills: %w", err)
	}
	defer unix.Close(lock)
	if err = unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return changes, fmt.Errorf("lock user setup: %w", err)
	}
	fd, err := unix.Open("/", unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return changes, err
	}
	root := fileRoot(fd)
	defer root.close()
	var binary *installedBinary
	if remove && !keepBinary {
		binary, err = executableForRemoval()
		if err != nil {
			return changes, err
		}
		defer unix.Close(binary.dir)
	}
	files, err := root.personalFiles(home, remove)
	if err != nil {
		return changes, err
	}
	changes.Changed, err = root.apply(files, remove)
	if err != nil {
		return changes, err
	}
	if binary != nil {
		if err = removeAt(binary.dir, binary.path, binary.matches); err != nil {
			return changes, fmt.Errorf("user integrations removed, inspect executable %q: %w", binary.path, err)
		}
		changes.Binary = binary.path
	}
	return changes, nil
}
