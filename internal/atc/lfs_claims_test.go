package atc

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestLFSReadDetectsHydrationChanges(t *testing.T) {
	d := newLFSLab(t)
	const path = "art/data.bin"
	payload := d.get(path)
	pointer := d.git("show", "HEAD:"+path) + "\n"
	d.init()
	d.start("Reader", 1)
	d.start("Writer", 2)
	d.ok("--as", "Reader", "read", path)
	for i, content := range []string{pointer, payload} {
		d.ok("--as", "Writer", "claim", path)
		d.put(path, content)
		d.ok("--as", "Writer", "release")
		if got := actionCount(d.ok("--as", "Reader", "inbox"), "stale-read"); got != i+1 {
			t.Errorf("got %d stale reads after %d representation changes", got, i+1)
		}
		res := d.expect(coordination, "--as", "Reader", "claim", path, "auth")
		if !strings.Contains(encode(res), "stale read") || len(obj(d.ok("status")["claims"])) != 0 {
			t.Fatal("expected atomic refusal", res)
		}
		d.ok("--as", "Reader", "read", path)
		d.ok("--as", "Reader", "claim", path, "auth")
		d.ok("--as", "Reader", "release")
	}
	d.assertGen(0)
}

func TestLFSDraftReviewBindsLiveRepresentation(t *testing.T) {
	d := newLFSLab(t)
	const path = "art/draft.bin"
	pointer := d.git("show", "HEAD:art/data.bin") + "\n"
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", path)
	d.put(path, pointer)
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "claim", path)
	d.ok("--as", "A", "release")
	d.put(path, d.get("art/data.bin"))
	if obj(list(d.ok("--as", "A", "start", "1")["drafts"])[0])["needs_review"] != true ||
		obj(obj(d.ok("--as", "A", "status")["drafts"])[path])["needs_review"] != true {
		t.Error("changed draft advertised as resumable without review")
	}
	d.expect(coordination, "--as", "A", "claim", path)
	d.ok("--as", "A", "read", path)
	d.expect(coordination, "--as", "A", "claim", path)
	d.ok("--as", "A", "claim", "--review", path)
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "handoff", "1", "--to", "B")
	d.ok("--as", "B", "start", "1")
	d.ok("--as", "B", "read", path)
	// An older observation has no proof of which bytes the worker read.
	db := d.receiptDB()
	if _, err := db.Exec("UPDATE observations SET stamp=json_remove(stamp,'$.lfs') WHERE path=?", path); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "--as", "B", "claim", "--review", path)
	d.ok("--as", "B", "read", path)
	d.put(path, pointer)
	d.expect(coordination, "--as", "B", "claim", "--review", path)
	d.ok("--as", "B", "read", path)
	d.ok("--as", "B", "claim", "--review", path)
	d.crash("history-pinned", "--as", "B", "checkpoint", "-m", "pointer")
	d.apply("recover")
	d.ok("--as", "B", "claim", path)
	d.ok("--as", "B", "release")
	d.assertGen(1)
}

func TestIgnoredLFSRuleCannotHideClaimOrRelease(t *testing.T) {
	d := newLab(t, policy)
	const path, data = "art/sample", "ordinary bytes\n"
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%x\nsize %d\n", sha256.Sum256([]byte(data)), len(data))
	d.put(path, pointer)
	d.git("add", "art")
	d.git("commit", "-qm", "ordinary pointer text")
	d.init()
	d.start("A", 1)
	d.put(".git/info/exclude", "art/.gitattributes\n")
	d.put("art/.gitattributes", "sample filter=lfs -text\n")
	d.put(path, data)
	d.expect(coordination, "--as", "A", "claim", path, "auth")
	if len(obj(d.ok("status")["claims"])) != 0 {
		t.Fatal("unowned edit admitted a partial claim")
	}
	d.put(path, pointer)
	d.ok("--as", "A", "claim", path)
	d.put(path, data)
	if got := d.ok("--as", "A", "release"); len(list(got["drafts"])) != 1 {
		t.Fatal("ignored rule hid an edited draft", got)
	}
	if obj(list(d.ok("--as", "A", "start", "1")["drafts"])[0])["needs_review"] != false {
		t.Fatal("unchanged release incorrectly requires review")
	}
	d.ok("--as", "A", "claim", path)
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "handoff", "1", "--to", "B")
	d.ok("--as", "B", "start", "1")
	d.expect(coordination, "--as", "B", "claim", "--review", path)
	if got := d.ok("--as", "B", "read", path); got["content"] != data {
		t.Fatal("review did not return the edited bytes", got)
	}
	d.ok("--as", "B", "claim", "--review", path)
	d.put("art/.gitattributes", "")
	d.ok("--as", "B", "checkpoint", path, "-m", "preserve ordinary content")
	d.assertGen(1)
}
