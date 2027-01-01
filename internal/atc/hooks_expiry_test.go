package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHookWriteCannotReviveLeaseAtCommit(t *testing.T) {
	for _, tc := range []struct{ name, edit, expires string }{
		{"edited-file", "auth", "auth"},
		{"move-peer", "to", "from"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := movedDraft(t, true)
			d.native("editor", "PreToolUse", "Bash", "bind", M{"command": "atc --as W status"}, false)
			file := M{"file_path": tc.edit}
			d.native("editor", "PreToolUse", "Edit", "edit", file, false)
			d.put(tc.edit, "unfinished\n")
			db := d.receiptDB()
			expires := time.Now().Add(2 * time.Second)
			_, err := db.Exec("UPDATE workspace SET state=json_set(state,?,?)", "$.claims."+tc.expires+".expires", expires.UnixMilli())
			if err != nil {
				t.Fatal(err)
			}
			before := d.ok("status")
			const phase = "hook-write-in-transaction"
			paused := *d
			paused.env = append(d.env, "ATC_TEST_PAUSE="+phase)
			resumed := make(chan error, 1)
			timer := time.AfterFunc(time.Until(expires.Add(time.Millisecond)), func() {
				resumed <- os.WriteFile(filepath.Join(d.base, "resume-"+phase), nil, 0600)
			})
			defer timer.Stop()
			reply := paused.native("editor", "PostToolUse", "Edit", "edit", file, false)
			if err := <-resumed; err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(d.base, "paused-"+phase)); err != nil {
				t.Fatal("hook did not reach transaction", err)
			}
			after := d.ok("status")
			if !strings.Contains(reply, "expired") || encode(before["claims"]) != encode(after["claims"]) || before["sequence"] != after["sequence"] {
				t.Fatal("late callback committed a renewal or write", reply)
			}
			d.ok("--as", "W", "release")
			draft, ok := obj(d.ok("status")["drafts"])[tc.expires].(map[string]any)
			if !ok || draft["needs_review"] != true {
				t.Fatal("expired edit was not retained for review", draft)
			}
			for _, p := range []string{"auth", "from", "to"} {
				d.ok("--as", "W", "read", p)
			}
			d.ok("--as", "W", "claim", "--review", "auth", "from", "to")
			d.ok("--as", "W", "checkpoint", "-m", "recover draft")
		})
	}
}
