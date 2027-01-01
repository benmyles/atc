package integration_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/benmyles/atc/skills"
)

func assertFile(t *testing.T, path string, want []byte) {
	t.Helper()
	if want == nil {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file %s remains or could not be checked: %v", path, err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("unexpected file %q: %v", path, err)
	}
}

func (p project) conflict(args ...string) {
	p.t.Helper()
	cmd := exec.Command(p.bin, append([]string{"--json"}, args...)...)
	cmd.Dir, cmd.Env = p.root, p.env
	b, err := cmd.CombinedOutput()
	var result object
	var failure *exec.ExitError
	if !errors.As(err, &failure) || failure.ExitCode() != 4 || json.Unmarshal(b, &result) != nil || result["ok"] != false {
		p.t.Fatalf("%s %q: want conflict, got %v %s", p.bin, args, err, b)
	}
}

// Use Go's existing module and build caches but never the developer's
// actual installation, home directory or client configuration.
func TestMakeInstallLifecycle(t *testing.T) {
	home := filepath.Join(t.TempDir(), "personal files")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	env, err := exec.Command("go", "env", "-json", "GOROOT", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	var paths struct{ GOROOT, GOMODCACHE, GOCACHE string }
	if err = json.Unmarshal(env, &paths); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(paths.GOROOT) || !filepath.IsAbs(paths.GOMODCACHE) || !filepath.IsAbs(paths.GOCACHE) {
		t.Fatal("expected absolute paths from go env")
	}
	goBin := filepath.Join(paths.GOROOT, "bin")
	bin := filepath.Join(home, ".local/bin/atc")
	p := project{t: t, root: home, bin: bin, env: []string{
		"HOME=" + home, "PATH=" + goBin + ":/usr/bin:/bin", "GO=" + filepath.Join(goBin, "go"),
		"GOCACHE=" + paths.GOCACHE, "GOMODCACHE=" + paths.GOMODCACHE, "GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off",
	}}
	makeTarget := func(action string, fail bool, options ...string) {
		t.Helper()
		cmd := exec.Command("make", append([]string{action}, options...)...)
		cmd.Env, cmd.Dir = p.env, root
		b, err := cmd.CombinedOutput()
		if (err != nil) != fail {
			t.Fatalf("make %s: %v %s", action, err, b)
		}
	}
	shared := filepath.Join(home, ".agents/skills/atc-setup/SKILL.md")
	claude := filepath.Join(home, ".claude/skills/atc-setup/SKILL.md")
	guide, err := skills.Files.ReadFile("atc-setup/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	makeTarget("install", false)
	makeTarget("install", false)
	assertFile(t, shared, guide)
	assertFile(t, claude, guide)
	assertFile(t, filepath.Join(home, ".codex/hooks.json"), nil)
	alias := filepath.Join(home, "second copy")
	if err := os.Link(bin, alias); err != nil {
		t.Fatal(err)
	}
	makeTarget("uninstall", true)
	makeTarget("install", true)
	assertFile(t, shared, guide)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if got := p.atc("install"); got["scope"] != "user" || len(got["changed"].([]any)) != 0 {
		t.Fatal("installation was not idempotent", got)
	}
	if !bytes.Equal(p.exec(nil, bin, "help", "setup"), guide) {
		t.Fatal("guide differs from the installed version")
	}

	// An edit must stop either removal path, and an attempted update
	// must leave the previous executable untouched.
	p.write(".claude/skills/atc-setup/SKILL.md", "edited")
	previous, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	p.conflict("uninstall")
	makeTarget("install", true)
	makeTarget("uninstall", true)
	current, err := os.Stat(bin)
	if err != nil || !os.SameFile(previous, current) {
		t.Fatal("replaced executable despite a skill conflict", err)
	}
	assertFile(t, shared, guide)
	assertFile(t, claude, []byte("edited"))
	p.write(".claude/skills/atc-setup/SKILL.md", string(guide))
	got := p.atc("uninstall", "--keep-binary")
	if got["binary"] != nil || len(got["changed"].([]any)) != 2 {
		t.Fatal("incorrect keep-binary removal", got)
	}
	assertFile(t, shared, nil)
	assertFile(t, claude, nil)
	p.atc("install")
	makeTarget("uninstall", false)
	for _, path := range []string{bin, shared, claude} {
		assertFile(t, path, nil)
	}

	dest := filepath.Join(home, "custom path")
	custom := filepath.Join(dest, "atc")
	makeTarget("install", false, "BINDIR="+dest)
	assertFile(t, shared, guide)
	assertFile(t, claude, guide)
	makeTarget("uninstall", false, "BINDIR="+dest)
	for _, path := range []string{bin, custom, shared, claude} {
		assertFile(t, path, nil)
	}
	p.write("custom path/atc", "another program")
	makeTarget("install", true, "BINDIR="+dest)
	makeTarget("uninstall", true, "BINDIR="+dest)
	assertFile(t, custom, []byte("another program"))
	assertFile(t, shared, nil)
	if err := os.Symlink(custom, bin); err != nil {
		t.Fatal(err)
	}
	makeTarget("install", true)
	makeTarget("uninstall", true)
	if got, err := os.Readlink(bin); err != nil || got != custom {
		t.Fatalf("replaced symlink: %q %v", got, err)
	}
	assertFile(t, custom, []byte("another program"))
}

// Start with a project configured through the legacy install HOST alias.
// Personal setup and removal must work independently of its state.
func TestProjectAndUserScopes(t *testing.T) {
	p := setup(t)
	home := filepath.Dir(p.root)
	shared := filepath.Join(home, ".agents/skills/atc-setup/SKILL.md")
	guide, err := skills.Files.ReadFile("atc-setup/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	p.atc("install")
	assertFile(t, shared, guide)
	p.write("atc.toml", "[checks.all]\ncommand = [\"true\"]\n")
	p.write("later", "keep my work\n")
	p.atc("task", "add", "Keep me", "--owner", "W1")
	idx := filepath.Join(p.root, ".git/index")
	before, err := os.ReadFile(idx)
	if err != nil {
		t.Fatal(err)
	}
	sub := p
	sub.root = filepath.Join(p.root, "nested")
	if err := os.Mkdir(sub.root, 0700); err != nil {
		t.Fatal(err)
	}
	check := func(want int, args ...string) {
		t.Helper()
		r := sub.atc(args...)
		if paths := r["changes"].(map[string]any)["changed"].([]any); len(paths) != want {
			t.Fatalf("atc %v changed %v, want %d files", args, paths, want)
		}
	}
	check(1, "uninstall", "codex")
	check(1, "add", "codex")
	check(8, "remove")
	check(0, "remove")
	for _, path := range []string{".codex/hooks.json", ".factory/hooks.json", ".agents/hooks.json", ".claude/settings.json",
		".agents/skills/atc-lead", ".agents/skills/atc-worker", ".claude/skills/atc-lead", ".claude/skills/atc-worker"} {
		assertFile(t, filepath.Join(p.root, path), nil)
	}
	assertFile(t, shared, guide)
	assertFile(t, idx, before)
	assertFile(t, filepath.Join(p.root, "later"), []byte("keep my work\n"))
	assertFile(t, filepath.Join(p.root, "atc.toml"), []byte("[checks.all]\ncommand = [\"true\"]\n"))
	if !bytes.Contains(p.exec(nil, p.bin, "task", "list", "--json"), []byte("Keep me")) {
		t.Fatal("project history disappeared")
	}
	check(8, "add", "all")
	assertFile(t, filepath.Join(p.root, ".agents/skills/atc-setup"), nil)
	client := filepath.Join(p.root, ".codex/hooks.json")
	hooks, err := os.ReadFile(client)
	if err != nil {
		t.Fatal(err)
	}

	// Check the actual executable before removing even one personal file.
	alias := filepath.Join(home, "atc")
	link := p
	link.bin = alias
	for _, makeLink := range []func(string, string) error{os.Symlink, os.Link} {
		if err := makeLink(p.bin, alias); err != nil {
			t.Fatal(err)
		}
		link.conflict("uninstall")
		assertFile(t, shared, guide)
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
	}
	p.write("atc", "unrelated project file")
	result := p.atc("uninstall")
	if result["scope"] != "user" || result["binary"] != p.bin || len(result["changed"].([]any)) != 2 {
		t.Fatal(result)
	}
	assertFile(t, p.bin, nil)
	assertFile(t, filepath.Dir(shared), nil)
	assertFile(t, filepath.Join(home, ".claude/skills/atc-setup"), nil)
	assertFile(t, filepath.Join(p.root, "atc"), []byte("unrelated project file"))
	assertFile(t, client, hooks)
	assertFile(t, idx, before)
}
