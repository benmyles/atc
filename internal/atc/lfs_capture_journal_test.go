package atc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLFSRecoveryChecksRecordedCaptureAgainstBlob(t *testing.T) {
	d := newLab(t, policy)
	d.put(".gitattributes", "*.bin filter=lfs -text\n")
	d.git("add", ".gitattributes")
	d.git("commit", "-qm", "tracking rules")
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "asset.bin", "empty.bin", "auth", "other")
	d.put("asset.bin", "payload\n")
	d.put("empty.bin", "")
	d.put("auth", "ordinary\n")
	if err := os.Remove(filepath.Join(d.root, "other")); err != nil {
		t.Fatal(err)
	}
	d.crash("history-pinned", "--as", "A", "checkpoint", "-m", "mixed files", "--request-id", "mixed")
	// A valid Git object and a healthy pin do not establish which
	// payload the interrupted operation recorded for review.
	d.damagedJournal("mixed", map[string]string{
		"wrong-size":    `intent=json_set(intent,'$.plan.proposed."asset.bin".lfs.size',99)`,
		"wrong-oid":     `intent=json_set(intent,'$.plan.proposed."asset.bin".lfs.oid',lower(hex(zeroblob(32))))`,
		"plain-pointer": `intent=json_set(intent,'$.plan.proposed.auth.pointer',json('true'))`,
		"empty-media":   `intent=json_set(intent,'$.plan.proposed."empty.bin".lfs',json_extract(intent,'$.plan.proposed."asset.bin".lfs'))`,
		"absent-media":  `intent=json_set(intent,'$.plan.proposed.other.lfs',json_extract(intent,'$.plan.proposed."asset.bin".lfs'))`,
	})
	d.assertGen(0)
	d.apply("recover")
	d.assertGen(1)
	if d.get("asset.bin") != "payload\n" || d.get("empty.bin") != "" || d.get("auth") != "ordinary\n" {
		t.Fatal("recovery changed the live files")
	}
}
