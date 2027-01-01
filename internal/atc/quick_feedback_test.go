package atc

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestQuickTimeoutReportsExecutionFailure(t *testing.T) {
	d := newLab(t, `[quick]
command=["sh","-c","echo started >&2; sleep 15"]
timeout_seconds=1
`)
	d.init()
	d.start("A", 1)
	r := d.invoke(nil, "--as", "A", "quick", "--resource", "build")
	if r.err != nil || r.code != assertion || r.data["timed_out"] != true || r.data["stderr"] != "started\n" || r.data["verified"] != false || !strings.Contains(encode(r.data["error"]), "timed out") {
		t.Errorf("wrong timeout diagnosis: %s", r.output)
	}
	if claims := obj(d.ok("status")["claims"]); len(claims) > 0 {
		t.Fatal("orphaned reservations", claims)
	}
}

func TestQuickTruncationIsVisible(t *testing.T) {
	const size = 4 << 20
	d := newLab(t, `[quick]
command=["sh","-c","head -c 4194304 /dev/zero | tr '\\000' a; printf tail; printf 'complete\\n' >&2; exit 2"]
`)
	d.init()
	r := d.expect(assertion, "quick")
	if r["truncated"] != true || r["stdout_omitted_bytes"] != float64(4) || r["stderr_omitted_bytes"] != float64(0) || r["stderr"] != "complete\n" || len(r["stdout"].(string)) != size {
		t.Errorf("wrong output status: truncated=%v, omitted=%v/%v, length=%d", r["truncated"], r["stdout_omitted_bytes"], r["stderr_omitted_bytes"], len(r["stdout"].(string)))
	}
	cmd := exec.Command(d.bin, "quick")
	var stderr bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stderr = d.root, d.env, &stderr
	out, err := cmd.Output()
	if err == nil || !strings.Contains(stderr.String(), "truncated") || !strings.Contains(stderr.String(), "4 bytes") || len(out) != size+len("complete\n") {
		t.Errorf("missing human notice: %v %q, out=%d", err, stderr.String(), len(out))
	}
}

func TestQuickMatchesDiagnosticPathsNotSubstrings(t *testing.T) {
	d := newLab(t, `[quick]
command=["sh","-c","echo 'compilation failed' >&2; echo 'src/main.go:7:3: mismatched type'; echo './src/with space.go(9): error'; echo \"$PWD/src/test.go:22\"; printf prefix; printf 'suffix:2' >&2; exit 1"]
`)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.ok("--as", "B", "claim", "src/main.go", "main.go", "src/main", "a", "src/with space.go", "src/test.go", "prefixsuffix")
	got := d.expect(assertion, "--as", "A", "quick")
	owners := obj(got["owners"])
	if len(owners) != 3 || owners["src/main.go"] != "B" || owners["src/with space.go"] != "B" || owners["src/test.go"] != "B" {
		t.Fatalf("false or missing locations: %v", owners)
	}
}

func TestCheckQuickDistinguishesLiveAndPinnedProfiles(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "saved\n")
	response := d.expect(prerequisite, "check", "quick", "--task", "1")
	msg := encode(response["error"])
	if !strings.Contains(msg, "atc quick") || !strings.Contains(msg, "live") || !strings.Contains(msg, "[checks.") {
		t.Fatalf("missing verification guidance: %s", msg)
	}
	if jobs := list(d.ok("jobs")["jobs"]); len(jobs) != 0 {
		t.Fatal("queued an unknown profile")
	}
	if d.ok("quick")["verified"] != false {
		t.Fatal("live feedback counted as verification")
	}
	d.ok("check", "lint", "--task", "1", "--wait")
	named := newLab(t, policy+"\n[checks.quick]\ncommand=[\"true\"]\n")
	named.init()
	named.ok("check", "quick", "--workspace", "--wait")
}
