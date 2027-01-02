package clients

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestManualHookShellSyntax(t *testing.T) {
	for name, command := range map[string]string{
		"continued line": "atc hook --json " + "\\" + "\n  codex",
		"quoted parts":   `'/some path/atc' ho'ok' co"dex"`,
		"redirect":       `atc hook codex</dev/stdin`,
		"variable":       `ATC_HOST=codex; atc hook "$ATC_HOST"`,
	} {
		t.Run(name, func(t *testing.T) {
			home := personalHome(t)
			root := t.TempDir()
			_, err := InstallUser(false, true)
			must(t, err)
			_, err = Install(root, "droid", false)
			must(t, err)
			quoted, err := json.Marshal(command)
			must(t, err)
			config := `{"hooks":{"PreToolUse":[{"hooks":[{"command":` + string(quoted) + `}]}]}}`
			for _, dir := range []string{home, root} {
				write(t, filepath.Join(dir, hosts["codex"].file), config)
			}
			_, err = Install(root, "droid", true)
			must(t, err)
			read(t, filepath.Join(root, ".agents/skills", roles[0]))
			if _, err := Install(root, "codex", true); !errors.Is(err, ErrConflict) {
				t.Fatalf("missed project hook: %v", err)
			}
			if got, err := InstallUser(true, true); !errors.Is(err, ErrConflict) || len(got.Changed) != 0 {
				t.Fatalf("missed personal hook: %v %v", got, err)
			}
			for _, dir := range []string{home, root} {
				path := filepath.Join(dir, hosts["codex"].file)
				if string(read(t, path)) != config {
					t.Fatal("modified custom hook")
				}
				write(t, path, `{"hooks":{}}`)
			}
			_, err = Install(root, "codex", true)
			must(t, err)
			_, err = InstallUser(true, true)
			must(t, err)
			absent(t, filepath.Join(root, ".agents/skills", roles[0]))
			absent(t, filepath.Join(home, ".agents/skills", setupGuide))
		})
	}
}

func TestHookExecutableRoundTrip(t *testing.T) {
	for _, host := range names {
		for _, path := range []string{"/tool-\xff/atc", "/tool\nname/atc", "relative/atc"} {
			if cfg, err := hooksFor(host, path); len(cfg) != 0 || !errors.Is(err, ErrConflict) {
				t.Fatalf("%s accepted an unsupported executable path %q: %v", host, path, err)
			}
		}
		cfg, err := hooksFor(host, "/工具/agent's bin/atc")
		must(t, err)
		if !generatedHooks(host, cfg) {
			t.Fatalf("%s did not preserve a valid quoted UTF-8 executable path", host)
		}
	}
}

func TestPersonalRemovalChecksDefaultAndCustomProfiles(t *testing.T) {
	home := personalHome(t)
	_, err := InstallUser(false, true)
	must(t, err)
	codex, claude := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	_, err = InstallUser(false, true)
	must(t, err)

	paths := []string{
		filepath.Join(home, ".agents/skills", setupGuide),
		filepath.Join(home, ".claude/skills", setupGuide),
		filepath.Join(claude, "skills", setupGuide),
	}
	for path, host := range map[string]string{
		filepath.Join(home, ".codex/hooks.json"):     "codex",
		filepath.Join(home, ".claude/settings.json"): "claude",
		filepath.Join(codex, "hooks.json"):           "codex",
		filepath.Join(claude, "settings.json"):       "claude",
	} {
		cfg, err := hooksFor(host, "/former/bin/atc")
		must(t, err)
		write(t, path, string(cfg))
		paths = append(paths, path)
	}
	// A custom profile is active, but the default profile still calls ATC.
	manual := filepath.Join(home, ".claude/settings.json")
	original := string(read(t, manual))
	edited := strings.ReplaceAll(original, "hook claude", "hook --json claude-code")
	write(t, manual, edited)
	got, err := InstallUser(true, true)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), manual) || len(got.Changed) != 0 {
		t.Fatalf("missed manually merged default profile: %v %v", got, err)
	}
	for _, path := range paths {
		read(t, path)
	}
	if string(read(t, manual)) != edited {
		t.Fatal("edited settings changed")
	}
	write(t, manual, original)
	got, err = InstallUser(true, true)
	must(t, err)
	if len(got.Changed) != len(paths) {
		t.Fatal("incomplete removal", got)
	}
	for _, path := range paths {
		absent(t, path)
	}
}

func TestManualHookOptionsPreserveSharedSkills(t *testing.T) {
	for _, options := range []string{"--json", "--", "--session test --as=W"} {
		t.Run(options, func(t *testing.T) {
			root := t.TempDir()
			_, err := Install(root, "codex", false)
			must(t, err)
			droid := filepath.Join(root, hosts["droid"].file)
			write(t, droid, `{"PreToolUse":[{"hooks":[{"command":"atc hook `+options+` droid"}]}]}`)
			_, err = Install(root, "codex", true)
			must(t, err)
			shared := filepath.Join(root, ".agents/skills", roles[1])
			read(t, shared)
			if _, err := Install(root, "droid", true); !errors.Is(err, ErrConflict) {
				t.Fatal("missed manual Droid hook", err)
			}
			write(t, droid, `{"custom":true}`)
			_, err = Install(root, "droid", true)
			must(t, err)
			absent(t, shared)
		})
	}
}
