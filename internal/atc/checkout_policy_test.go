package atc

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckoutDriverDriftBlocksBeforeAdmission(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Worker", 1)
	cp := d.commit("Worker", "auth", "one\n")
	good := d.ok("check", "all", "--task", "1", "--wait")
	before := d.get(".git/index")
	// An ordinary local conversion driver is unsupported even when
	// its attributes do not currently match the selected path.
	d.git("config", "filter.fixture.clean", "cat")
	fail := func(args ...string) {
		t.Helper()
		r := d.invoke(nil, args...)
		if r.code != coordination || r.err != nil || !strings.Contains(string(r.output), "filter") {
			t.Errorf("expected actionable checkout conflict on %s, got %v, %d", args[0], r.err, r.code)
		}
	}
	status := d.ok("status")
	if !strings.Contains(encode(status["drift"]), "filter") {
		t.Fatal("board did not flag driver")
	}
	rec := d.ok("receipt", requestID(good))
	if rec["applicable"] != false || !strings.Contains(encode(rec["outdated"]), "filter") {
		t.Error("receipt contradicts board")
	}
	fail("check", "all", "--workspace", "--final")
	fail("reconcile", "--preview")
	fail("--as", "Worker", "claim", "other")
	if d.get(".git/index") != before || len(obj(d.ok("status")["claims"])) != 0 {
		t.Error("index or ownership changed")
	}
	d.git("config", "--unset", "filter.fixture.clean")
	if m := d.ok("receipt", requestID(good)); m["applicable"] != true || obj(obj(m["receipt"])["input"])["commit"] != cp["commit"] {
		t.Fatal("did not recover valid task evidence")
	}
}

func TestUnsupportedImportReportsPrerequisite(t *testing.T) {
	for _, tc := range []string{"driver", "attribute", "submodule", "shallow"} {
		t.Run(tc, func(t *testing.T) {
			d := newLab(t, policy)
			switch tc {
			case "driver":
				d.git("config", "filter.fixture.process", "cat")
			case "attribute":
				d.put(".gitattributes", "auth text\n")
				d.git("add", ".gitattributes")
				d.git("commit", "-qm", "attribute")
			case "submodule":
				d.git("update-index", "--add", "--cacheinfo", "160000,"+d.git("rev-parse", "HEAD")+",module")
			case "shallow":
				dst := filepath.Join(d.base, "shallow")
				d.git("clone", "-q", "--no-local", "--depth", "1", d.root, dst)
				d.root = dst
			}
			index := d.get(".git/index")
			r := d.invoke(nil, "init")
			if r.err != nil || r.code != prerequisite || obj(r.data["error"])["kind"] != "prerequisite" {
				t.Errorf("unsupported %s misclassified: %d %v %s", tc, r.code, r.err, r.output)
			}
			d.expect(prerequisite, "doctor")
			if d.get(".git/index") != index {
				t.Fatal("modified index")
			}
		})
	}
}
