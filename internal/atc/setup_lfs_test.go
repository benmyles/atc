package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitChecksLFSStorageAtInstalledPath(t *testing.T) {
	for _, phase := range []string{"before", "import-ready", "retry"} {
		t.Run(phase, func(t *testing.T) {
			d := newLFSLab(t)
			state := d.ok("doctor")["state"].(string)
			if phase == "retry" {
				d.init()
			}
			index := d.get(".git/index")
			overlap := func() {
				d.git("config", "lfs.storage", filepath.Join(state, "objects.git", "lfs"))
			}
			var r response
			if phase == "import-ready" {
				r = d.pausedCommand(phase, overlap, "init", "--trust")
			} else {
				overlap()
				r = d.invoke(nil, "init", "--trust")
			}
			if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "lfs.storage") {
				t.Fatalf("expected storage diagnosis, got %d %v %s", r.code, r.err, r.output)
			}
			if _, err := os.Lstat(state); phase != "retry" && !os.IsNotExist(err) {
				t.Fatalf("installed invalid private state: %v", err)
			}
			d.expect(prerequisite, "doctor")
			d.git("config", "--unset", "lfs.storage")
			d.init()
			d.ok("doctor")
			if d.get(".git/index") != index || d.get("art/data.bin") != "base payload\n" {
				t.Fatal("import changed live state")
			}
		})
	}
}

func TestInitIgnoresUnusedLFSStorage(t *testing.T) {
	d := newLab(t, policy)
	state := d.ok("doctor")["state"].(string)
	d.git("config", "lfs.storage", filepath.Join(state, "objects.git", "lfs"))
	d.init()
	d.init()
	d.ok("doctor")
}
