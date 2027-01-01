package clients

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectFlagsDifferentAndDuplicateSkills(t *testing.T) {
	root := t.TempDir()
	_, err := Install(root, "all", false)
	must(t, err)
	info := func(host string) map[string]any { return Inspect(root).(map[string]any)[host].(map[string]any) }
	for _, host := range names {
		if got := info(host); got["skills_current"] != true || got["skill_issues"] != nil {
			t.Errorf("no clean skill confirmation for %s: %v", host, got)
		}
	}
	worker := filepath.Join(".agents/skills", roles[1])
	original := read(t, filepath.Join(root, worker))
	write(t, filepath.Join(root, worker), "edited private instructions")
	for _, host := range []string{"codex", "droid", "agy"} {
		got := info(host)
		issues, _ := got["skill_issues"].(map[string]string)
		raw, _ := json.Marshal(got)
		if got["skills"] != true || got["skills_current"] != false || issues[worker] != "different" || strings.Contains(string(raw), "private instructions") {
			t.Errorf("missed customized skill at %s or exposed contents", host)
		}
	}
	write(t, filepath.Join(root, worker), string(original))
	duplicate := filepath.Join(".factory/skills", roles[0])
	write(t, filepath.Join(root, duplicate), "duplicate")
	droid := info("droid")
	issues, _ := droid["skill_issues"].(map[string]string)
	if droid["skills_current"] != false || issues[duplicate] != "duplicate" || info("codex")["skills_current"] != true {
		t.Error("Droid-specific conflict not reported independently")
	}
	must(t, os.Remove(filepath.Join(root, duplicate)))
	must(t, os.Remove(filepath.Join(root, worker)))
	missing := info("agy")
	issues, _ = missing["skill_issues"].(map[string]string)
	if missing["skills"] != false || issues[worker] != "missing" {
		t.Fatal("missing skill reported as present", missing)
	}
}

func TestUninstallRecognizesPartialManualHooks(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		keep           bool
	}{
		{"quoted", `{"hooks":{"PreToolUse":[{"hooks":[{"command":"atc   hook   'claude-code'"}]}]}}`, true},
		{"escaped", `{"hooks":{"PostToolUse":[{"hooks":[{"command":"'/path with space/atc'\thook\u0020claude"}]}]}}`, true},
		{"unrelated", `{"description":"This hook claude example is only text","hooks":{}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			_, err := Install(root, "claude", false)
			must(t, err)
			path := filepath.Join(root, hosts["claude"].file)
			write(t, path, tc.settings)
			_, err = Install(root, "claude", true)
			if (err != nil) != tc.keep {
				t.Errorf("incorrect decision for partial settings: %v", err)
			}
			for _, role := range roles {
				_, statErr := os.Stat(filepath.Join(root, hosts["claude"].skills, role))
				if (statErr == nil) != tc.keep {
					t.Error("incorrect skill removal", role)
				}
			}
			if string(read(t, path)) != tc.settings {
				t.Fatal("rewrote user settings")
			}
		})
	}
}

func TestUninstallDroidChecksFallbackBeforeRemovingSkills(t *testing.T) {
	for _, fallback := range []string{".factory/hooks/hooks.json", ".factory/settings.json"} {
		t.Run(fallback, func(t *testing.T) {
			root := t.TempDir()
			_, err := Install(root, "droid", false)
			must(t, err)
			primary := filepath.Join(root, ".factory/hooks.json")
			cfg := read(t, primary)
			other := string(cfg)
			if fallback == ".factory/settings.json" {
				other = `{"custom":"retain","hooks":` + other + "}"
			}
			write(t, filepath.Join(root, fallback), other)
			_, err = Install(root, "droid", true)
			if err == nil || !strings.Contains(err.Error(), fallback) {
				t.Fatalf("uninstall reactivated a manual handler in %s: %v", fallback, err)
			}
			if string(read(t, primary)) != string(cfg) || string(read(t, filepath.Join(root, fallback))) != other {
				t.Fatal("modified either hook file")
			}
			read(t, filepath.Join(root, ".agents/skills", roles[0]))
			write(t, filepath.Join(root, fallback), `{"custom":true}`)
			_, err = Install(root, "droid", true)
			must(t, err)
			if string(read(t, filepath.Join(root, fallback))) != `{"custom":true}` {
				t.Fatal("modified fallback")
			}
		})
	}
}
