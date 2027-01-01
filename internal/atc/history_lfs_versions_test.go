package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointBindsOrdinarySourceOfPointerDraft(t *testing.T) {
	d := newLFSLab(t)
	const from, to = "plain", "art/new.bin"
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", from, to)
	d.put(from, d.get("art/data.bin"))
	d.ok("--as", "A", "read", from)
	if err := os.Remove(filepath.Join(d.root, from)); err != nil {
		t.Fatal(err)
	}
	pointer := d.git("show", "HEAD:art/data.bin") + "\n"
	d.put(to, pointer)
	d.expect(coordination, "--as", "A", "checkpoint", to, "--preview")
	plan := d.ok("--as", "A", "checkpoint", "--preview")
	review := obj(plan["review"])
	if len(obj(review["leases"])) != 2 || obj(review["move_sources"])[from] == nil {
		t.Fatal("missing pointer source in review")
	}
	both := d.ok("--as", "A", "checkpoint", from, to, "--preview")
	if both["plan"] != plan["plan"] {
		t.Fatal("implicit and explicit moves disagree")
	}
	d.crash("history-pinned", "--as", "A", "checkpoint", "-m", "move", "--apply", plan["plan"].(string))
	if len(list(d.apply("recover")["released"])) != 2 || d.get(to) != pointer {
		t.Fatal("failed to preserve the reviewed pair")
	}
	d.assertGen(1)
}

func TestCheckpointRechecksLFSPointerTracking(t *testing.T) {
	for _, phase := range []string{"history-pinned", "history-before-transaction", "history-in-transaction"} {
		t.Run(phase, func(t *testing.T) {
			d := newLFSLab(t)
			const path, rules = "art/nested/new.bin", "art/nested/.gitattributes"
			pointer := d.git("show", "HEAD:art/data.bin") + "\n"
			d.put(".git/info/exclude", rules+"\n")
			d.init()
			d.start("A", 1)
			d.ok("--as", "A", "claim", path)
			d.put(path, pointer)
			plan := d.ok("--as", "A", "checkpoint", "--preview")
			cmd := []string{"--as", "A", "checkpoint", "-m", "pointer", "--apply", plan["plan"].(string)}
			// The inode, raw bytes and Git entry of the pointer are
			// unchanged. Its meaning in the checkout has changed.
			override := func() { d.put(rules, "*.bin -filter\n") }
			if phase == "history-pinned" {
				d.crash(phase, cmd...)
				override()
				if d.apply("recover")["aborted"] == nil {
					t.Fatal("recovered despite changed tracking")
				}
			} else {
				if r := d.pausedCommand(phase, override, cmd...); r.err != nil || r.code != coordination {
					t.Fatalf("accepted changed tracking: %s", r.output)
				}
			}
			d.assertGen(0)
			if d.get(path) != pointer || obj(d.ok("status")["claims"])[path] == nil {
				t.Fatal("lost the editable pointer")
			}
			if err := os.Remove(filepath.Join(d.root, rules)); err != nil {
				t.Fatal(err)
			}
			d.apply("--as", "A", "checkpoint", "-m", "reviewed again")
			d.assertGen(1)
		})
	}
}

func TestCheckpointAttributeScopeDuringCommit(t *testing.T) {
	for _, tc := range []struct {
		rules string
		want  int
	}{
		{".git/info/attributes", coordination},
		{"sibling/.gitattributes", 0},
	} {
		t.Run(tc.rules, func(t *testing.T) {
			d := newLFSLab(t)
			const path = "art/new.bin"
			d.init()
			d.start("A", 1)
			d.ok("--as", "A", "claim", path)
			pointer := d.git("show", "HEAD:art/data.bin") + "\n"
			d.put(path, pointer)
			got := d.pausedCommand("history-in-transaction", func() {
				d.put(tc.rules, "*.bin -filter\n")
			}, "--as", "A", "checkpoint", "-m", "pointer")
			if got.err != nil || got.code != tc.want || d.get(path) != pointer {
				t.Fatalf("unexpected result for concurrent change to %q: %s", tc.rules, got.output)
			}
		})
	}
}

func TestLFSHistoryBindsLiveRepresentation(t *testing.T) {
	d := newLFSLab(t)
	const path = "art/copy.bin"
	const payload = "base payload\n"
	pointer := d.git("show", "HEAD:art/data.bin") + "\n"
	d.init()
	d.start("Author", 1)
	d.start("Reader", 2)
	d.ok("--as", "Author", "claim", path)
	d.put(path, pointer)
	d.crash("history-pinned", "--as", "Author", "checkpoint", "-m", "pointer")
	d.apply("recover")
	d.ok("--as", "Reader", "read", path)

	// The previous author reviewed a pointer, even after a lost reply.
	d.put(path, payload)
	if m := d.expect(coordination, "--as", "Author", "claim", path); !strings.Contains(encode(m), "stale read") {
		t.Fatal(m)
	}
	d.ok("--as", "Author", "read", path)
	d.commit("Author", path, "different asset\n")
	plan := d.ok("restore", "1.1", "--preview")
	d.crash("restore-after-write", "restore", "1.1", "--apply", plan["plan"].(string))
	d.apply("recover")
	if d.get(path) != payload {
		t.Fatal("expected expanded asset")
	}
	// A restore expands the asset. It still differs from the reader's
	// original pointer despite having the very same Git entry.
	if got := actionCount(d.ok("--as", "Reader", "inbox"), "stale-read"); got != 2 {
		t.Fatalf("expected a notice for both changes, got %d", got)
	}
	d.expect(coordination, "--as", "Reader", "claim", path)
	d.ok("--as", "Reader", "read", path)
	d.ok("--as", "Reader", "claim", path)
	d.assertGen(3)
}
