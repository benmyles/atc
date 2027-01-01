package atc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInterruptedFinalDoesNotAdvertiseMissingLog(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	r := d.invoke([]string{"ATC_TEST_CRASH=runner-dequeued"}, "check", "all", "--workspace", "--final")
	if r.err != nil || r.code != stale {
		t.Fatal("expected interrupted final", r.err, r.code, string(r.output))
	}
	waitFile(t, filepath.Join(d.base, "crashed-runner-dequeued"))
	result := obj(receiptOf(r.data)["result"])
	if result["log"] != nil || !strings.Contains(encode(result["diagnostic"]), "before dispatch") {
		t.Errorf("failure before launch advertised nonexistent log: %v", result)
	}
	id := requestID(r.data)
	if fail := d.expect(prerequisite, "logs", id); !strings.Contains(encode(fail["error"]), "no log") || strings.Contains(encode(fail), "lstat") {
		t.Fatal(fail)
	}
	if d.ok("receipt", id)["applicable"] != false {
		t.Fatal("interrupted final earned credit")
	}
	d.ok("doctor")
}

func TestCanceledLogNamesRequestAndSharedJob(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.put("atc.toml", d.get("atc.toml")+"\n[checks.shared]\ncommand=[\"echo\",\"retained output\"]\n")
	d.git("add", "atc.toml")
	d.git("commit", "-qm", "output for shared job")
	d.init()
	blocker := requestID(d.ok("check", "pause", "--workspace"))
	d.paused()
	defer d.unblock()
	first := d.ok("--as", "First", "check", "shared", "--workspace")
	other := d.ok("--as", "Second", "check", "shared", "--workspace")
	id := requestID(first)
	job := obj(list(first["requests"])[0])["job"]
	if job != obj(list(other["requests"])[0])["job"] {
		t.Fatal("not shared")
	}
	d.ok("cancel", id)
	waiting := d.expect(prerequisite, "logs", id)
	if msg := encode(waiting["error"]); !strings.Contains(msg, "canceled") || strings.Contains(msg, "atc wait") {
		t.Error("advised waiting on a canceled request", msg)
	}
	d.unblock()
	d.expect(assertion, "wait", blocker)
	d.ok("wait", requestID(other))
	out := d.ok("logs", id)
	live := d.ok("logs", requestID(other))
	if out["canceled"] != true || live["canceled"] == true || out["job"] != job || out["log"] != live["log"] || out["log"] != "retained output\n" {
		t.Error("missing canceled job context", out)
	}
	cmd := exec.Command(d.bin, "logs", id)
	var notice bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stderr = d.root, d.env, &notice
	raw, err := cmd.Output()
	if err != nil || string(raw) != live["log"] || !strings.Contains(notice.String(), "canceled") || !strings.Contains(notice.String(), "job") {
		t.Error("missing notice or changed bytes", err, notice.String())
	}
	d.expect(canceled, "wait", id)
}

func TestLogsRefuseRequestFromAnotherResult(t *testing.T) {
	d := newLab(t, twoProfiles)
	d.init()
	first := requestID(d.expect(assertion, "check", "all", "--workspace", "--wait"))
	second := requestID(d.ok("check", "lint", "--workspace", "--wait"))
	db := d.receiptDB()
	if _, err := db.Exec("UPDATE requests SET job=2 WHERE id=?", first); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("receipt", first)
	d.expectEvidenceProblem("logs", first)
	d.ok("logs", second)
}

func TestLogsMustBelongToExactJobAttempt(t *testing.T) {
	d := newLab(t, `[checks.first]
command=["echo","first-result"]
[checks.second]
command=["echo","second-result"]
`)
	d.init()
	first := requestID(d.ok("check", "first", "--workspace", "--wait"))
	second := requestID(d.ok("check", "second", "--workspace", "--wait"))
	db := d.receiptDB()
	if _, err := db.Exec("UPDATE jobs SET log=(SELECT log FROM jobs WHERE id=2) WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	reply := d.invoke(nil, "logs", first)
	if reply.err != nil || reply.code != prerequisite || reply.data["log"] != nil || !strings.Contains(encode(reply.data["error"]), "inconsistent") {
		t.Error("returned another job's output", reply.code)
	}
	d.expectEvidenceProblem("receipt", first)
	d.expectEvidenceProblem("doctor")
	if text := d.ok("logs", second)["log"]; text != "second-result\n" {
		t.Fatal(text)
	}
}

type countLogBytes int64

func (c *countLogBytes) Write(p []byte) (int, error) {
	*c += countLogBytes(len(p))
	return len(p), nil
}

func TestLogsReachLastRetainedByte(t *testing.T) {
	const end = 64 << 20
	d := newLab(t, `[runner]
log_bytes=134217728
[checks.all]
command=["echo","first line"]
`)
	d.init()
	check := d.ok("check", "all", "--workspace", "--wait")
	id := requestID(check)
	// A sparse fixture tests the read boundary without sending 64 MiB
	// through the command supervisor or expanding it in test diagnostics.
	path := obj(receiptOf(check)["result"])["log"].(string)
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	const tail = "error: broke\n"
	if _, err = f.WriteAt([]byte(tail), end); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	var n countLogBytes
	var notice bytes.Buffer
	cmd := exec.Command(d.bin, "logs", id)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = d.root, d.env, &n, &notice
	if err = cmd.Run(); err != nil || int64(n) != end+int64(len(tail)) || notice.Len() != 0 {
		t.Errorf("logs returned %d bytes, expected %d: %v %s", n, end+len(tail), err, notice.String())
	}
	start := d.ok("logs", id, "--limit", "5")
	if start["log"] != "first" || start["offset"] != float64(0) || start["next_offset"] != float64(5) || start["retained_bytes"] != float64(end+len(tail)) {
		t.Fatal(start)
	}
	if last := d.ok("logs", id, "--offset", "67108864"); last["log"] != tail || last["next_offset"] != nil || last["bytes"] != float64(len(tail)) {
		t.Fatal("could not reach retained tail")
	}
	for _, args := range [][]string{{"--limit", "0"}, {"--offset", "-1"}, {"--offset", "99999999"}, {"--limit", "1073741825"}} {
		d.expect(usage, append([]string{"logs", id}, args...)...)
	}
}

func TestLogsDiscloseCaptureLimitAndBinary(t *testing.T) {
	d := newLab(t, `[runner]
log_bytes=5
[checks.all]
command=["printf","abcdefg"]
[checks.binary]
command=["sh","-c","printf '\\377ok'"]
`)
	d.init()
	id := requestID(d.ok("check", "all", "--workspace", "--wait"))
	if m := d.ok("logs", id); m["log"] != "abcde" || m["truncated"] != true || m["next_offset"] != nil {
		t.Error("no capture warning", m)
	}
	for _, name := range []string{"logs", "wait"} {
		var notice bytes.Buffer
		cmd := exec.Command(d.bin, name, id)
		cmd.Dir, cmd.Env, cmd.Stderr = d.root, d.env, &notice
		b, err := cmd.Output()
		if err != nil || name == "logs" && string(b) != "abcde" || !strings.Contains(string(b)+notice.String(), "truncated") {
			t.Errorf("%s did not report truncation separately from logs: %v %q %q", name, err, b, notice.String())
		}
	}
	id = requestID(d.ok("check", "binary", "--workspace", "--wait"))
	if m := d.ok("logs", id); m["log_base64"] != "/29r" || m["log"] != nil {
		t.Fatal("JSON log lost original bytes", m)
	}
}
