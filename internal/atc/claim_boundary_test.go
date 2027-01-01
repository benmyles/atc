package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaimRechecksCompleteGroupAfterPreflight(t *testing.T) {
	for _, mode := range []string{"existing", "new", "draft"} {
		t.Run(mode, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			name := "auth"
			if mode == "new" {
				name = "new"
			}
			if mode == "draft" {
				d.ok("--as", "A", "claim", name)
				d.put(name, "reviewed\n")
				d.ok("--as", "A", "release")
			}
			d.ok("--as", "A", "read", name)
			r := d.pausedCommand("claim-before-transaction", func() {
				d.put(name, "last second save\n")
			}, "--as", "A", "claim", "--review", name, "other", "--resource", "build")
			state := d.ok("status")
			if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), name) || len(obj(state["claims"])) != 0 {
				t.Fatalf("admitted a group over newer bytes: %d, claims=%d", r.code, len(obj(state["claims"])))
			}
			if d.get(name) != "last second save\n" || (obj(state["drafts"])[name] != nil) != (mode == "draft") {
				t.Fatal("lost edit or prior draft")
			}
		})
	}
}

func TestReleaseRechecksFilesBeforeFreeingGroup(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth", "other")
	r := d.pausedCommand("release-before-transaction", func() { d.put("other", "unfinished\n") }, "--as", "A", "release")
	if r.err != nil || r.code != coordination || len(obj(d.ok("status")["claims"])) != 2 {
		t.Fatalf("lost late save on release: %s", r.output)
	}
	d.ok("--as", "A", "release")
	if obj(d.ok("status")["drafts"])["other"] == nil || d.get("other") != "unfinished\n" {
		t.Fatal("late save was not retained")
	}
}

func TestCheckpointRechecksVersionAtTransactionEnd(t *testing.T) {
	for _, mode := range []string{"rewrite", "replace", "recreate"} {
		t.Run(mode, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			d.ok("--as", "A", "claim", "auth", "other")
			d.put("auth", "new\n")
			d.put("other", "both\n")
			if mode == "recreate" {
				if err := os.Remove(filepath.Join(d.root, "auth")); err != nil {
					t.Fatal(err)
				}
			}
			preview := d.ok("--as", "A", "checkpoint", "--preview")
			r := d.pausedCommand("history-in-transaction", func() {
				if mode == "replace" {
					d.put("replacement", "new\n")
					if err := os.Rename(filepath.Join(d.root, "replacement"), filepath.Join(d.root, "auth")); err != nil {
						t.Fatal(err)
					}
				} else {
					d.put("auth", "late\n")
				}
			}, "--as", "A", "checkpoint", "-m", "both", "--apply", preview["plan"].(string))
			if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "auth") {
				t.Fatalf("checkpoint ignored late %s, exit %d", mode, r.code)
			}
			d.assertGen(0)
			status := d.ok("status")
			if status["pending"] != "" || len(obj(status["claims"])) != 2 || d.get("other") != "both\n" {
				t.Fatal("lost claim or failed cleanup")
			}
			d.apply("--as", "A", "checkpoint", "-m", "reviewed again")
			d.assertGen(1)
		})
	}
}

func TestDirectorySpellingCannotSelectFile(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.expect(usage, "--as", "W", "claim", "other", "future/.")
	if len(obj(d.ok("status")["claims"])) != 0 {
		t.Fatal("partial group claim")
	}
	d.ok("--as", "W", "claim", "auth")
	d.put("auth", "preserve\n")
	d.expect(usage, "--as", "W", "checkpoint", "auth/.", "-m", "invalid selection")
	d.expect(usage, "--as", "W", "release", "auth/.")
	d.expect(usage, "--as", "W", "read", "auth/.")
	d.assertGen(0)
	d.ok("--as", "W", "checkpoint", "./auth", "-m", "regular file")
	d.assertGen(1)
}

func TestLeaseExpiresDuringCheckpointTransaction(t *testing.T) {
	d := newLab(t, "lease_seconds=3\n"+policy)
	d.init()
	d.start("A", 1)
	m := d.ok("--as", "A", "claim", "auth")
	expires := int64(obj(list(m["claims"])[0])["expires"].(float64))
	d.put("auth", "unfinished\n")
	r := d.pausedCommand("history-in-transaction", func() {
		time.Sleep(time.Until(time.UnixMilli(expires).Add(time.Millisecond)))
	}, "--as", "A", "checkpoint", "-m", "after deadline")
	if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "expired") {
		t.Fatalf("checkpoint outlived its lease: %d %v", r.code, r.err)
	}
	d.assertGen(0)
	d.ok("--as", "A", "read", "auth")
	d.expect(coordination, "--as", "A", "claim", "auth")
	d.ok("--as", "A", "claim", "--review", "auth")
	d.apply("--as", "A", "checkpoint", "-m", "reviewed after expiry")
	d.assertGen(1)
}
