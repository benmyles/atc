package atc

import (
	"strings"
	"testing"
)

func TestVerificationTimeoutPhaseAndDrift(t *testing.T) {
	d := newLab(t, `
[prepare.install]
command=["sh","-ec","echo installer; exec sleep 15"]
inputs=["auth"]
outputs=["ignored/tools"]
timeout_seconds=1
[checks.install]
prepare=["install"]
command=["echo","must not start"]
[checks.slow]
command=["sh","-ec","echo test; exec sleep 15"]
timeout_seconds=1
[checks.rewrite]
command=["sh","-ec","echo rewrite; echo changed >>auth; exec sleep 15"]
timeout_seconds=1
[checks.after]
command=["grep","-qx","old","auth"]
`)
	d.init()
	for _, tc := range []struct {
		profile, phase, log string
		final               bool
		code                int
	}{
		{"install", "prepare", "installer", false, prerequisite},
		{"install", "prepare", "installer", true, prerequisite},
		{"slow", "execution", "test", true, assertion},
		{"rewrite", "execution", "rewrite", false, invalid},
		{"rewrite", "execution", "rewrite", true, stale},
	} {
		flags := []string{"check", tc.profile, "--workspace", "--wait"}
		if tc.final {
			flags = append(flags, "--final")
		}
		r := d.invoke(nil, flags...)
		if r.err != nil {
			t.Fatal(r.err)
		}
		req := obj(list(r.data["requests"])[0])
		rec := obj(req["receipt"])
		result := obj(rec["result"])
		changed := tc.profile == "rewrite"
		staleFinal := changed && tc.final
		if r.code != tc.code || result["outcome"] != "timeout" || result["timeout_phase"] != tc.phase || result["valid"] != false ||
			(rec["stale"] != nil) != staleFinal || req["applicable"] == staleFinal || (result["input_validation_failed"] == true) != changed {
			t.Errorf("%s final %v: code %d want %d, applicable=%v, stale=%v, result=%v", tc.profile, tc.final, r.code, tc.code, req["applicable"], rec["stale"], result)
		}
		log := d.ok("logs", requestID(r.data))["log"].(string)
		if strings.TrimSpace(log) != tc.log {
			t.Fatal(log)
		}
		d.expect(tc.code, "wait", requestID(r.data))
	}
	d.ok("check", "after", "--workspace", "--final")
	if d.get("auth") != "old\n" {
		t.Fatal("verification changed the live input")
	}
}
