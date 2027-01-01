package atc

import (
	"bytes"
	"encoding/base64"
	"os/exec"
	"testing"
)

func TestReviewJSONPreservesNonUTF8PatchBytes(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Worker", 1)
	d.ok("--as", "Worker", "claim", "auth")
	d.put("auth", "caf\xe9\n")
	readPatch := func(m M) []byte {
		t.Helper()
		raw, ok := m["diff_base64"].(string)
		if !ok || m["diff"] != nil {
			t.Errorf("non-UTF-8 patch silently re-encoded: %q", m["diff"])
			return nil
		}
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || !bytes.Contains(data, []byte("+caf\xe9\n")) {
			t.Fatal("corrupt patch bytes", err)
		}
		return data
	}
	cmd := exec.Command(d.bin, "--as", "Worker", "diff", "--mine")
	cmd.Dir, cmd.Env = d.root, d.env
	plain, err := cmd.Output()
	if err != nil || !bytes.Contains(plain, []byte("+caf\xe9\n")) {
		t.Fatal("lost original text patch", err)
	}
	check := func(m M) {
		t.Helper()
		if got := readPatch(m); got != nil && !bytes.Equal(plain, got) {
			t.Fatal("patch does not match terminal output")
		}
	}
	check(d.ok("--as", "Worker", "diff", "--mine"))
	d.apply("--as", "Worker", "checkpoint", "-m", "preserve encoding")
	check(d.ok("diff", "--task", "1"))
	check(d.ok("show", "1.1"))
	check(obj(list(d.ok("review", "--task", "1")["tasks"])[0]))
	if d.get("auth") != "caf\xe9\n" {
		t.Fatal("source bytes changed")
	}
}

func TestQuickJSONPreservesRawStreams(t *testing.T) {
	d := newLab(t, `[quick]
command=["sh","-c","printf '\\377a'; printf '\\376b' >&2; exit 9"]
`)
	d.init()
	r := d.expect(assertion, "quick")
	for k, expected := range map[string]string{"stdout": "\xffa", "stderr": "\xfeb"} {
		if r[k] != nil || r[k+"_base64"] != base64.StdEncoding.EncodeToString([]byte(expected)) {
			t.Errorf("lost raw %s: %v", k, r)
		}
	}
	if r["exit_code"] != float64(9) {
		t.Fatal("lost exit status")
	}
}

func TestJSONReadCanReviewBinaryHandoff(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("First", 1)
	d.ok("--as", "First", "claim", "binary")
	d.put("binary", "\x00\xfforiginal\n")
	d.ok("--as", "First", "release")
	d.ok("--as", "First", "handoff", "1", "--to", "Peer", "--note", "check payload")
	d.ok("--as", "Peer", "start", "1")
	read := func() {
		t.Helper()
		m := d.ok("--as", "Peer", "read", "binary")
		if m["absent"] != false || m["content"] != nil || m["content_base64"] != base64.StdEncoding.EncodeToString([]byte(d.get("binary"))) {
			t.Fatal("lost draft data")
		}
		cmd := exec.Command(d.bin, "--as", "Peer", "read", "binary")
		cmd.Dir, cmd.Env = d.root, d.env
		raw, err := cmd.Output()
		if err != nil || string(raw) != d.get("binary") {
			t.Fatal("terminal output changed")
		}
	}
	read()
	d.put("binary", "\x00\xfeupdated\n")
	d.expect(coordination, "--as", "Peer", "claim", "--review", "binary")
	m := d.ok("--as", "Peer", "read", "binary")
	if m["content_base64"] != base64.StdEncoding.EncodeToString([]byte(d.get("binary"))) {
		t.Fatal("unexpected bytes")
	}
	d.ok("--as", "Peer", "claim", "--review", "binary")
	d.apply("--as", "Peer", "checkpoint", "binary", "-m", "approved new binary")
	if d.get("binary") != "\x00\xfeupdated\n" {
		t.Fatal("changed bytes during handoff")
	}
	d.ok("check", "all", "--workspace", "--final")
}
