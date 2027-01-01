package gitstore

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Optional offline smoke test against the pinned upstream archives. This
// exercises the real fixture builder without starting a driver or a team.
func TestPreparedPortInputs(t *testing.T) {
	cache := os.Getenv("ATC_FIXTURE_CACHE")
	if cache == "" {
		t.Skip("set ATC_FIXTURE_CACHE to the offline archive cache")
	}
	for _, app := range []string{"gojq", "ripgrep", "credo", "commitlint"} {
		t.Run(app, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "workspace")
			// Keep the script's own package path for the public task contracts.
			cmd := exec.Command("python3", "-E", "-s", "-B", "../../experiments/swarm/fixtures.py",
				app, "--cache", cache, "--out", root)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("prepare %s: %v\n%s", app, err, output)
			}
			run(t, root, "init", "-q", "-b", "main", "--template=")
			run(t, root, "add", ".")
			run(t, root, "commit", "-qm", "application contract")
			r, err := Discover(root)
			must(t, err)
			r.Store = filepath.Join(dir, "objects.git")
			base, err := r.Head()
			must(t, err)
			must(t, r.Init(base))
			must(t, r.Verify(base))
			entries, err := r.Entries(base, nil)
			must(t, err)
			for path := range entries {
				if strings.HasPrefix(path, "reference/") {
					t.Fatalf("included reference %q in verification input", path)
				}
			}
			for _, path := range []string{"TASK.md", "atc.toml", ".gitignore"} {
				if entries[path].OID == "" {
					t.Fatalf("missing prepared input %q", path)
				}
			}
			if err := r.CheckPaths([]string{"reference/new"}); err == nil {
				t.Fatal("allowed reference mutation")
			}
			must(t, r.CheckPaths([]string{"port/src/one", "port/src/two"}))
			changes, err := r.Changes()
			must(t, err)
			if len(changes) != 0 {
				t.Fatalf("unexpected pre-existing changes: %q", changes)
			}
		})
	}
}
