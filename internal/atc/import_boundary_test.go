package atc

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestImportRechecksAtPublication(t *testing.T) {
	for _, tc := range []string{"HEAD", "index", "content", "policy", "pin"} {
		t.Run(tc, func(t *testing.T) {
			d := newLab(t, policy)
			d.put("human", "before import\n")
			want := coordination
			var expectedIndex string
			result := d.pausedCommand("import-ready", func() {
				switch tc {
				case "HEAD":
					d.git("switch", "-q", "-c", "another")
				case "index":
					d.git("add", "--", "human")
				case "content":
					// Same paths and status codes as at first inspection.
					d.put("human", "during import\n")
				case "policy":
					d.put("atc.toml", policy+"\n# changed\n")
				case "pin":
					want = prerequisite
					stores, err := filepath.Glob(filepath.Join(d.base, "local state", ".import-*", "objects.git"))
					if err != nil || len(stores) != 1 {
						t.Fatalf("find staging area: %v %v", stores, err)
					}
					head := d.git("rev-parse", "HEAD")
					d.git("--git-dir", stores[0], "update-ref", "-d", "refs/atc/pins/"+head, head)
				}
				expectedIndex = d.get(".git/index")
			}, "init", "--trust")
			if result.err != nil || result.code != want {
				t.Fatalf("installed stale project (%s): code %d want %d, err %v", tc, result.code, want, result.err)
			}
			d.expect(prerequisite, "status")
			if d.get(".git/index") != expectedIndex {
				t.Fatal("user index changed")
			}
			d.init()
			d.ok("doctor")
			if tc == "content" && d.get("human") != "during import\n" {
				t.Fatal("user save lost")
			}
		})
	}
}

func TestHiddenIndexReportsActionableRefusal(t *testing.T) {
	for _, flag := range []string{"assume-unchanged", "skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			d := newLab(t, policy)
			check := func(code int, args ...string) {
				t.Helper()
				before := d.get(".git/index")
				r := d.invoke(nil, args...)
				if r.err != nil || r.code != code || !strings.Contains(string(r.output), "hidden index") {
					t.Errorf("atc %v classified %s as %d, want %d: %s", args, flag, r.code, code, r.output)
				}
				if d.get(".git/index") != before {
					t.Fatal("index changed")
				}
			}
			d.git("update-index", "--"+flag, "auth")
			check(prerequisite, "init")
			d.git("update-index", "--no-"+flag, "auth")
			d.init()
			d.start("W", 1)
			d.git("update-index", "--"+flag, "auth")
			check(coordination, "--as", "W", "claim", "other")
			check(coordination, "reconcile", "--preview")
			check(coordination, "check", "all", "--workspace")
			d.git("update-index", "--no-"+flag, "auth")
			d.commit("W", "auth", "approved\n")
		})
	}
}
