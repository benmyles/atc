package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/benmyles/atc/skills"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return b
}
func write(t *testing.T, path, contents string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0755))
	must(t, os.WriteFile(path, []byte(contents), 0600))
}

func TestInstallAndRemove(t *testing.T) {
	root := t.TempDir()
	if _, err := Install(root, "unknown", false); err == nil {
		t.Fatal("unknown client")
	}
	if _, err := Hooks("all"); err == nil {
		t.Fatal("all is not a single configuration")
	}
	info, err := Install(root, "all", false)
	must(t, err)
	if changed := info.(map[string]any)["changed"].([]string); len(changed) != 8 {
		t.Fatal(changed)
	}
	for _, host := range names {
		h := hosts[host]
		data := read(t, filepath.Join(root, h.file))
		want, err := Hooks(host)
		must(t, err)
		if !bytes.Equal(data, want) || !configured(host, h.file, data) {
			t.Fatal("incorrect installation", host)
		}
		for _, role := range roles {
			contents, e := skills.Files.ReadFile(role)
			must(t, e)
			if !bytes.Equal(contents, read(t, filepath.Join(root, h.skills, role))) {
				t.Fatal("wrong skill", host, role)
			}
		}
		s := Inspect(root).(map[string]any)[host].(map[string]any)
		if s["hooks"] != "configured" || s["skills"] != true {
			t.Fatal(host, s)
		}
	}
	info, err = Install(root, "all", false)
	must(t, err)
	if changed := info.(map[string]any)["changed"].([]string); len(changed) != 0 {
		t.Fatal("non-idempotent install")
	}
	// Shared skills must remain available to Antigravity after removing Codex.
	_, err = Install(root, "codex", true)
	must(t, err)
	read(t, filepath.Join(root, ".agents/skills", roles[0]))
	_, err = Install(root, "antigravity", true)
	must(t, err)
	read(t, filepath.Join(root, ".agents/skills", roles[0]))
	if _, err = os.Stat(filepath.Join(root, ".factory/skills")); !os.IsNotExist(err) {
		t.Fatal("duplicated Droid skills")
	}
	_, err = Install(root, "all", true)
	must(t, err)
	info, err = Install(root, "all", true)
	must(t, err)
	if changed := info.(map[string]any)["changed"].([]string); len(changed) != 0 {
		t.Fatal("non-idempotent uninstall")
	}
	for _, host := range names {
		s := Inspect(root).(map[string]any)[host].(map[string]any)
		if s["hooks"] != "missing" || s["skills"] != false {
			t.Fatal(host, s)
		}
	}
}

func TestNoPartialInstallOnExistingContent(t *testing.T) {
	const settings = `{"hooks":{"PreToolUse":[{"matcher":"Existing"}]},"custom":1234567890123456789012345}`
	for _, name := range []string{
		".claude/settings.json", ".agents/hooks.json", ".codex/hooks.json",
		".factory/hooks.json", ".factory/hooks/hooks.json", ".factory/settings.json",
		".factory/skills/atc-worker/SKILL.md",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			write(t, filepath.Join(root, name), settings)
			if _, err := Install(root, "all", false); err == nil {
				t.Fatal("conflicting file accepted")
			}
			if got := read(t, filepath.Join(root, name)); string(got) != settings {
				t.Fatal("user settings changed")
			}
			files, err := os.ReadDir(root)
			must(t, err)
			if len(files) != 1 {
				t.Fatal("partial install", files)
			}
			if _, err = os.Stat(filepath.Join(root, ".agents/skills")); !os.IsNotExist(err) {
				t.Fatal("created other files")
			}
		})
	}
	root := t.TempDir()
	_, err := Install(root, "claude", false)
	must(t, err)
	custom := filepath.Join(root, ".claude/skills/atc-lead/SKILL.md")
	write(t, custom, "custom")
	if _, err := Install(root, "claude", true); err == nil {
		t.Fatal("ignored changed skill")
	}
	if string(read(t, custom)) != "custom" {
		t.Fatal("custom skill removed")
	}
	read(t, filepath.Join(root, ".claude/settings.json"))
}

func TestRemoveAfterExecutableMoved(t *testing.T) {
	root := t.TempDir()
	_, err := Install(root, "all", false)
	must(t, err)
	for _, host := range names {
		from, err := hooksFor(host, "/former path/it's atc/atc")
		must(t, err)
		if host == "codex" {
			from = append(from, '\n') // Earlier atc hooks output.
		}
		write(t, filepath.Join(root, hosts[host].file), string(from))
	}
	path := filepath.Join(root, hosts["claude"].file)
	old := string(read(t, path))
	edited := strings.Replace(old, `"timeout": 15`, `"timeout": 20`, 1)
	write(t, path, edited)
	if _, err = Install(root, "all", true); !errors.Is(err, ErrConflict) {
		t.Fatalf("did not detect edited file: %v", err)
	}
	if string(read(t, path)) != edited {
		t.Fatal("changed edited config")
	}
	write(t, path, old)
	res, err := Install(root, "all", true)
	must(t, err)
	if changed := res.(map[string]any)["changed"].([]string); len(changed) != 8 {
		t.Fatal("expected removal of unchanged generated files", changed)
	}
}

func TestInstallationBoundary(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	must(t, os.Symlink(outside, filepath.Join(root, ".agents")))
	if _, err := Install(root, "codex", false); err == nil {
		t.Fatal("accepted external skills directory")
	}
	files, err := os.ReadDir(outside)
	must(t, err)
	if len(files) != 0 {
		t.Fatal("wrote outside project")
	}
	t.Setenv("HOME", root)
	if _, err := Install(root, "claude", false); err == nil {
		t.Fatal("installed global hooks")
	}
	t.Setenv("HOME", outside)
	must(t, os.Mkdir(filepath.Join(root, ".codex"), 0755))
	must(t, os.Symlink(filepath.Join(outside, "file"), filepath.Join(root, ".codex/hooks.json")))
	if _, err := Install(root, "codex", true); err == nil {
		t.Fatal("accepted symlink on removal")
	}
	p, err := openProject(root, true)
	must(t, err)
	defer p.close()
	if _, err := Install(root, "claude", false); err == nil {
		t.Fatal("concurrent setup")
	}
	// Simulate destination replacement between preflight and publication.
	file := ".claude/settings.json"
	write(t, filepath.Join(root, file), "changed")
	for _, remove := range []bool{false, true} {
		if err = p.update(file, []byte("reviewed"), remove); err == nil {
			t.Fatal("racing edit lost")
		}
		if string(read(t, filepath.Join(root, file))) != "changed" {
			t.Fatal("racing edit changed")
		}
	}
}

func TestInspectManualMerge(t *testing.T) {
	root := t.TempDir()
	doc, err := Hooks("droid")
	must(t, err)
	config := `{"private":true,"hooks":` + string(doc) + "}"
	write(t, filepath.Join(root, ".factory/settings.json"), config)
	got := Inspect(root).(map[string]any)["droid"].(map[string]any)
	if got["hooks"] != "configured" || got["path"] != ".factory/settings.json" {
		t.Fatal(got)
	}
	_, err = Install(root, "droid", false)
	must(t, err)
	if string(read(t, filepath.Join(root, ".factory/settings.json"))) != config {
		t.Fatal("reformatted manual settings")
	}
	if _, err := os.Stat(filepath.Join(root, ".factory/hooks.json")); !os.IsNotExist(err) {
		t.Fatal("shadowed manual settings")
	}
	read(t, filepath.Join(root, ".agents/skills", roles[0]))
	if _, err := Install(root, "droid", true); err == nil {
		t.Fatal("automatic uninstall modified manually merged settings")
	}
	write(t, filepath.Join(root, ".factory/settings.json"), `{"private":true}`)
	_, err = Install(root, "droid", true)
	must(t, err)
	if string(read(t, filepath.Join(root, ".factory/settings.json"))) != `{"private":true}` {
		t.Fatal("unrelated settings removed")
	}
	doc, err = Hooks("agy")
	must(t, err)
	var obj map[string]map[string]any
	must(t, json.Unmarshal(doc, &obj))
	obj["atc"]["enabled"] = false
	b, err := json.Marshal(obj)
	must(t, err)
	if configured("agy", ".agents/hooks.json", b) {
		t.Fatal("disabled handler reported configured")
	}
}

func TestLauncher(t *testing.T) {
	if os.Getenv("ATC_LAUNCH_FIXTURE") == "1" {
		i := slices.Index(os.Args, "--")
		if i < 0 || len(os.Args) <= i+1 {
			t.Fatal("missing fixture host")
		}
		root, err := os.Getwd()
		must(t, err)
		must(t, Launch(root, os.Args[i+1], "W3", os.Args[i+2:]))
		return
	}
	bin, root := t.TempDir(), t.TempDir()
	exe, err := os.Executable()
	must(t, err)
	t.Setenv("PATH", bin)
	t.Setenv("ATC_LAUNCH_FIXTURE", "1")
	t.Setenv("ATC_SESSION", "old")
	t.Setenv("ATC_AGENT", "old-agent")
	for _, host := range names {
		if err := Launch(root, host, "W1", nil); err == nil {
			t.Fatal("missing client silently accepted")
		}
		path := filepath.Join(bin, host)
		write(t, path, `#!/bin/sh
printf '%s\0' "$PWD" "$ATC_AGENT" "$ATC_SESSION" "$@"
exit 27
`)
		must(t, os.Chmod(path, 0755))
		args := []string{"exec", "--model", "two words", "--", "literal $token and 'quote'", ""}
		cmd := exec.Command(exe, append([]string{"-test.run=^TestLauncher$", "--", host}, args...)...)
		cmd.Dir = root
		b, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 27 {
			t.Fatalf("%s output %q status %v", host, b, err)
		}
		got := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		if !reflect.DeepEqual(got, append([]string{root, "W3", ""}, args...)) {
			t.Fatalf("%s changed args or added trust settings %q", host, got)
		}
	}
	entries, err := os.ReadDir(root)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("launch wrote project settings")
	}
	if err := Launch(bin, "codex", "W1", nil); err == nil {
		t.Fatal("ran project-supplied executable")
	}
}
