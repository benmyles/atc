package clients

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/benmyles/atc/skills"
	"golang.org/x/sys/unix"
)

func personalHome(t *testing.T) string {
	t.Helper()
	home := filepath.Join(t.TempDir(), "agent's home")
	must(t, os.Mkdir(home, 0700))
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	return home
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %q to be absent, got %v", path, err)
	}
}

func TestUserSkills(t *testing.T) {
	home := personalHome(t)
	shared := filepath.Join(home, ".agents/skills", setupGuide)
	claude := filepath.Join(home, ".claude/skills", setupGuide)
	check := func(remove bool, want ...string) {
		t.Helper()
		ch, err := InstallUser(remove, true)
		must(t, err)
		slices.Sort(want)
		if ch.Binary != "" || ch.Changed == nil || !slices.Equal(ch.Changed, want) {
			t.Fatalf("got %v, want skills %v", ch, want)
		}
	}
	check(false, shared, claude)
	check(false)
	want, err := skills.Files.ReadFile(setupGuide)
	must(t, err)
	for _, file := range []string{shared, claude} {
		if !bytes.Equal(want, read(t, file)) {
			t.Fatalf("wrong guide in %s", file)
		}
	}
	for _, path := range []string{".factory", ".gemini", ".codex", ".agents/hooks.json", ".claude/settings.json", ".agents/skills/atc-worker", ".claude/skills/atc-lead"} {
		absent(t, filepath.Join(home, path))
	}
	must(t, os.Remove(shared))
	check(false, shared)

	// Personal cleanup also covers verbatim guides installed by hand.
	codex := t.TempDir()
	t.Setenv("CODEX_HOME", codex)
	extra := []string{
		filepath.Join(home, ".factory/skills", roles[0]),
		filepath.Join(home, ".gemini/config/skills", setupGuide),
		filepath.Join(codex, "skills", roles[1]),
	}
	for _, path := range extra {
		data, err := skills.Files.ReadFile(filepath.Join(filepath.Base(filepath.Dir(path)), "SKILL.md"))
		must(t, err)
		write(t, path, string(data))
	}
	local := []string{
		filepath.Join(filepath.Dir(claude), "notes.txt"),
		filepath.Join(home, ".claude/settings.json"),
		filepath.Join(home, ".agents/skills/atc-helper/SKILL.md"),
		filepath.Join(home, "project/.agents/skills", roles[0]),
		filepath.Join(home, ".local/share/atc/database"),
	}
	for _, file := range local {
		write(t, file, "keep")
	}
	removed := append(extra, shared, claude)
	check(true, removed...)
	check(true)
	for _, path := range removed {
		absent(t, path)
	}
	absent(t, filepath.Dir(shared))
	for _, file := range local {
		if string(read(t, file)) != "keep" {
			t.Errorf("unrelated file changed: %s", file)
		}
	}
}

func TestPersonalConfigRoots(t *testing.T) {
	home := personalHome(t)
	custom := filepath.Join(t.TempDir(), "Claude profile")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	shared := filepath.Join(home, ".agents/skills", setupGuide)
	file := filepath.Join(custom, "skills", setupGuide)
	_, err := InstallUser(false, true)
	must(t, err)
	read(t, file)
	read(t, shared)
	absent(t, filepath.Join(home, ".claude"))
	_, err = InstallUser(true, true)
	must(t, err)
	absent(t, file)
	absent(t, shared)
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "HOME"} {
		for _, value := range []string{"/", "relative"} {
			t.Run(key+"="+value, func(t *testing.T) {
				t.Setenv(key, value)
				for _, remove := range []bool{false, true} {
					if _, err := InstallUser(remove, true); !errors.Is(err, ErrConflict) {
						t.Fatalf("accepted unsafe %s=%q: %v", key, value, err)
					}
				}
			})
		}
	}
}

func TestPersonalHooksAndCopiedProjectSkills(t *testing.T) {
	home := personalHome(t)
	root := filepath.Join(home, "project")
	must(t, os.Mkdir(root, 0700))
	_, err := InstallUser(false, true)
	must(t, err)
	// These are exact standalone files, as if copied from atc hooks.
	files := []string{}
	for host, path := range map[string]string{
		"codex": ".codex/hooks.json", "claude": ".claude/settings.json",
		"droid": ".factory/hooks.json", "agy": ".gemini/config/hooks.json",
	} {
		cfg, err := hooksFor(host, "/opt/bin/atc")
		must(t, err)
		full := filepath.Join(home, path)
		write(t, full, string(cfg))
		files = append(files, full)
	}
	droid := filepath.Join(home, ".factory/settings.json")
	write(t, droid, `{"hooks":{"Stop":[{"command":"atc hook droid"}]},"other":true}`)
	if _, err = InstallUser(true, true); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), droid) {
		t.Fatal("missed a manual user hook", err)
	}
	for _, f := range files {
		read(t, f)
	}
	const other = `{"other":true}`
	write(t, droid, other)
	for _, name := range []string{"atc-setup", "atc-lead", "atc-worker"} {
		guide := filepath.Join(name, "SKILL.md")
		data, err := skills.Files.ReadFile(guide)
		must(t, err)
		write(t, filepath.Join(root, ".factory/skills", guide), string(data))
	}
	custom := filepath.Join(root, ".codex/skills", setupGuide)
	write(t, custom, "personal setup directions")
	ch, err := InstallUser(true, true)
	must(t, err)
	if len(ch.Changed) != len(files)+2 {
		t.Fatal(ch)
	}
	for _, f := range files {
		absent(t, f)
	}
	res, err := Install(root, "all", true)
	must(t, err)
	if changed := res.(map[string]any)["changed"].([]string); len(changed) != 3 {
		t.Fatal(changed)
	}
	if string(read(t, custom)) != "personal setup directions" || string(read(t, droid)) != other {
		t.Fatal("unrelated configuration changed")
	}
}

func TestUserSkillConflictsAreNonDestructive(t *testing.T) {
	for _, kind := range []string{"edited", "symlink", "directory-symlink", "hardlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			home := personalHome(t)
			target := filepath.Join(home, ".claude/skills", setupGuide)
			shared := filepath.Join(home, ".agents/skills", setupGuide)
			external := t.TempDir()
			original := filepath.Join(external, setupGuide)
			blocked := target
			guide, err := skills.Files.ReadFile(setupGuide)
			must(t, err)
			write(t, original, string(guide))
			switch kind {
			case "edited":
				write(t, target, "private text")
			case "directory-symlink":
				must(t, os.Mkdir(filepath.Join(home, ".claude"), 0700))
				blocked = filepath.Join(home, ".claude/skills")
				must(t, os.Symlink(external, blocked))
			default:
				must(t, os.MkdirAll(filepath.Dir(target), 0700))
				switch kind {
				case "symlink":
					must(t, os.Symlink(original, target))
				case "hardlink":
					must(t, os.Link(original, target))
				case "fifo":
					must(t, unix.Mkfifo(target, 0600))
				}
			}
			for _, remove := range []bool{false, true} {
				if remove {
					write(t, shared, string(guide))
				}
				got, err := InstallUser(remove, true)
				if !errors.Is(err, ErrConflict) || len(got.Changed) != 0 || !strings.Contains(err.Error(), `"`+blocked+`"`) || strings.Contains(err.Error(), "private text") {
					t.Fatalf("conflict for %s returned %v, %v", kind, got, err)
				}
				if remove {
					if !bytes.Equal(read(t, shared), guide) {
						t.Fatal("removed an earlier file before checking all paths")
					}
				} else {
					absent(t, filepath.Join(home, ".agents"))
				}
				if !bytes.Equal(read(t, original), guide) || kind == "edited" && string(read(t, target)) != "private text" {
					t.Fatal("changed an unrelated file")
				}
				_, err = os.Lstat(target)
				must(t, err)
			}
		})
	}
}

func TestUserSkillPreflightChecksDirectoryAccess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to mode 0555 directories")
	}
	home := personalHome(t)
	shared := filepath.Join(home, ".agents/skills", setupGuide)
	parent := filepath.Join(home, ".claude/skills")
	must(t, os.MkdirAll(parent, 0700))
	must(t, os.Chmod(parent, 0555))
	defer os.Chmod(parent, 0700)
	ch, err := InstallUser(false, true)
	if !errors.Is(err, ErrConflict) || len(ch.Changed) != 0 {
		t.Fatalf("partially installed personal guides: %v %v", ch, err)
	}
	absent(t, filepath.Join(home, ".agents"))
	must(t, os.Chmod(parent, 0700))
	_, err = InstallUser(false, true)
	must(t, err)
	dir := filepath.Dir(filepath.Join(parent, setupGuide))
	must(t, os.Chmod(dir, 0555))
	defer os.Chmod(dir, 0700)
	ch, err = InstallUser(true, true)
	if !errors.Is(err, ErrConflict) || len(ch.Changed) != 0 {
		t.Fatalf("partially removed personal guides: %v %v", ch, err)
	}
	read(t, shared)
	read(t, filepath.Join(parent, setupGuide))
}

func TestRemovePreservesReplacement(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "atc")
	write(t, f, "old binary")
	parent, err := os.Open(dir)
	must(t, err)
	defer parent.Close()
	b := installedBinary{path: f, dir: int(parent.Fd())}
	must(t, unix.Stat(f, &b.running))
	if !b.matches("atc") {
		t.Fatal("failed to identify original file")
	}
	must(t, os.Rename(f, f+".old"))
	write(t, f, "new binary")
	if err = removeAt(b.dir, f, b.matches); err == nil {
		t.Fatal("removed a replacement binary")
	}
	if string(read(t, f)) != "new binary" {
		t.Fatal("lost replacement binary")
	}
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 2 {
		t.Fatal("left temporary files", files)
	}
}
