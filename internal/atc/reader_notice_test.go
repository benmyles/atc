package atc

import (
	"fmt"
	"strings"
	"testing"
)

func TestRepeatedReleaseDoesNotRepeatStaleRead(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Author", 1)
	d.start("Reader", 2)
	d.ok("--as", "Reader", "read", "auth")
	d.commit("Author", "auth", "changed\n")
	notices := func(want int) {
		t.Helper()
		if got := actionCount(d.ok("--as", "Reader", "inbox"), "stale-read"); got != want {
			t.Errorf("stale-read count %d, want %d", got, want)
		}
	}
	release := func() {
		t.Helper()
		d.ok("--as", "Author", "claim", "auth")
		d.ok("--as", "Author", "release", "auth")
	}
	notices(1)
	release()
	notices(1)
	for _, v := range list(d.ok("--as", "Reader", "inbox")["events"]) {
		if e := obj(v); e["action"] == "stale-read" {
			d.ok("--as", "Reader", "inbox", "--ack", fmt.Sprint(e["seq"]))
		}
	}
	release()
	notices(0)
	// Acknowledgement still does not constitute rereading the file.
	d.expect(coordination, "--as", "Reader", "claim", "auth")
	d.commit("Author", "auth", "another\n")
	notices(1)
	d.ok("--as", "Reader", "read", "auth")
	d.ok("--as", "Reader", "claim", "auth")
	d.ok("--as", "Reader", "release")
	d.commit("Author", "auth", "changed\n")
	notices(2)
}

func TestReleaseNoticeExplainsRetainedDraft(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Author", 1)
	d.start("Reader", 2)
	d.ok("--as", "Author", "claim", "auth", "other")
	for _, p := range []string{"auth", "other"} {
		d.expect(coordination, "--as", "Reader", "claim", p)
	}
	d.put("auth", "pending\n")
	d.ok("--as", "Author", "release")
	notices := map[string]string{}
	for _, raw := range list(d.ok("--as", "Reader", "inbox")["events"]) {
		e := obj(raw)
		if e["action"] == "available" {
			text := e["detail"].(string)
			notices[strings.Fields(text)[0]] = text
		}
	}
	if len(notices) != 2 || !strings.Contains(notices["auth"], "draft") || !strings.Contains(notices["auth"], "atc explain 1") || strings.Contains(notices["other"], "draft") {
		t.Fatal("draft and clean release indistinguishable", notices)
	}
	d.expect(coordination, "--as", "Reader", "claim", "auth")
	d.ok("--as", "Reader", "claim", "other")
}
