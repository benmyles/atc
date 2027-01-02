package runner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveOnlyToolGuidesVerificationPath(t *testing.T) {
	f := newFixture(t, "sha1", `[quick]
command=["fixture formatter"]
[checks.lint]
command=["fixture formatter"]
`)
	pin := f.pin()
	tool := func(dir, message string) {
		t.Helper()
		path := filepath.Join(dir, "fixture formatter")
		write(t, path, "#!/bin/sh\necho "+message+"\n")
		must(t, os.Chmod(path, 0700))
	}
	base := os.Getenv("PATH")
	live := filepath.Join(f.root, "bin")
	tool(live, "live")
	t.Setenv("PATH", live+":"+base)
	cfg, err := Load(f.root)
	must(t, err)
	var out strings.Builder
	must(t, Quick(context.Background(), f.root, cfg, &out, io.Discard))
	if out.String() != "live\n" {
		t.Fatal("quick missed the development PATH")
	}
	if _, err := cfg.Recipe("lint"); err == nil || !strings.Contains(err.Error(), "outside the live checkout") {
		t.Errorf("missing verification PATH diagnosis: %v", err)
	}
	external := t.TempDir()
	tool(external, "external")
	t.Setenv("PATH", live+":"+external+":"+base)
	if r := f.pass(pin, "lint"); read(t, r.Log) != "external\n" {
		t.Fatal("pinned check resolved a live tool")
	}
}

func TestPolicyNamesAndCommandDiagnostics(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct{ name, body, guidance string }{
		{"section", "[Quick]\ncommand=[\"true\"]\ntimeout_seconds=-1", "quick"},
		{"duplicate command", "[checks.Unit]\ncommand=[\"true\"]\nCommand=[\"false\"]", "command"},
		{"inline command", "checks.Unit = { command=[\"true\"], Command=[\"false\"] }", "command"},
		{"dotted table", "Quick.command=[\"true\"]", "quick"},
		{"duplicate limit", "[runner]\ncpu=1\nCPU=0", "cpu"},
		{"command as string", "[quick]\ncommand=\"go test ./...\"", "argument array"},
		{"cpu", "[runner]\ncpu=-1", "runner.cpu"},
		{"memory", "[runner]\nmemory_mb=-1", "runner.memory_mb"},
		{"log", "[runner]\nlog_bytes=-1", "runner.log_bytes"},
		{"input under cwd", "[checks.Unit]\ncwd=\"web\"\ncommand=[\"true\"]\ninputs=[\"./src\"]", "project root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, filepath.Join(root, "atc.toml"), tc.body)
			if _, err := Load(root); err == nil || !strings.Contains(err.Error(), tc.guidance) {
				t.Errorf("expected guidance on %s, got %v", tc.guidance, err)
			}
		})
	}
	write(t, filepath.Join(root, "atc.toml"), `[prepare.Build]
command=["mkdir","out"]
outputs=["out"]
[checks.Unit]
command=["true"]
prepare=["Build"]`)
	cfg, err := Load(root)
	must(t, err)
	_, err = cfg.Recipe("Unit")
	must(t, err)
}

func TestPrepareOutputsRelativeToRoot(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.relative]
cwd="web"
command=["cp","lock","installed"]
inputs=["web/lock"]
outputs=["installed"]
[prepare.root]
cwd="web"
command=["cp","lock","installed"]
inputs=["web/lock"]
outputs=["web/installed"]
[checks.relative]
prepare=["relative"]
command=["echo","not reached"]
[checks.root]
prepare=["root"]
command=["cat","web/installed"]
`)
	f.write("web/lock", "expected\n")
	pin := f.pin()
	if got := f.run(pin, "relative"); got.Valid || got.Outcome != "setup" ||
		!strings.Contains(got.Diagnostic, "project root") || !strings.Contains(got.Diagnostic, "web") || read(t, got.Log) != "" {
		t.Errorf("missing output diagnosis: %s", got.Diagnostic)
	}
	if got := f.pass(pin, "root"); read(t, got.Log) != "expected\n" {
		t.Fatal("corrected declaration did not recover")
	}
}

func TestConflictingSupervisorSignals(t *testing.T) {
	for _, report := range []string{
		`{"ExitCode":0,"Signal":15}`,
		`{"ExitCode":-1,"Signal":-1}`,
		`{"ExitCode":-1,"Signal":15,"NotStarted":true,"Error":"unknown"}`,
	} {
		if got, err := readSupervisorReport(strings.NewReader(report)); err == nil || got.NotStarted || got.ExitCode != -1 {
			t.Errorf("inconsistent report accepted: %+v %v", got, err)
		}
	}
}

func TestFailureLineIdentifiesFailingCommand(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.ready]
command=["sh","-ec","echo '0 errors'; echo installed; touch installed"]
outputs=["installed"]
[prepare.failed]
command=["sh","-ec","echo starting; echo 'error installing'; exit 2"]
outputs=["missing"]
[checks.test]
command=["sh","-ec","echo started; echo 'test failed'; exit 1"]
prepare=["ready"]
[checks.install]
command=["true"]
prepare=["ready","failed"]
[checks.silent]
command=["false"]
prepare=["ready"]
`)
	pin := f.pin()
	for _, tc := range []struct {
		name string
		line int
	}{{"test", 4}, {"install", 4}, {"silent", 0}} {
		if got := f.run(pin, tc.name); got.FailureLine != tc.line || got.ExitCode <= 0 {
			t.Errorf("%s points to line %d, want %d: %+v", tc.name, got.FailureLine, tc.line, got)
		}
	}
}

func TestPinnedAndLiveFailureContext(t *testing.T) {
	f := newFixture(t, "sha1", `[quick]
command=["sh","-c","kill -TERM $$"]
[checks.signal]
command=["sh","-c","kill -TERM $$"]
[prepare.stop]
command=["sh","-c","kill -TERM $$"]
outputs=["out"]
[checks.prepare]
command=["echo","not reached"]
prepare=["stop"]
[checks.live]
command=["./untracked"]
[checks.directory]
command=["true"]
cwd="missing"
[checks.wrong]
command=["go test ./..."]
`)
	q := f.pin()
	f.write("untracked", "live only")
	f.write("missing/live", "live only")
	cfg, err := Load(f.root)
	must(t, err)
	if err = Quick(context.Background(), f.root, cfg, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "signal 15") {
		t.Errorf("quick did not identify signal: %v", err)
	}
	result := f.run(q, "signal")
	if !result.Valid || result.Outcome != "failed" || result.ExitCode != -1 || !strings.Contains(result.Diagnostic, "signal 15") {
		t.Errorf("incorrect termination status: %+v", result)
	}
	if r := f.run(q, "prepare"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "signal 15") || read(t, r.Log) != "" {
		t.Errorf("lost installer termination: %+v", r)
	}
	for _, tc := range []struct{ name, path string }{{"live", "./untracked"}, {"directory", "missing"}} {
		r := f.run(q, tc.name)
		if r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "pinned") || !strings.Contains(r.Diagnostic, tc.path) {
			t.Errorf("missing pinned path context: %s", r.Diagnostic)
		}
	}
	if r := f.run(q, "wrong"); r.Valid || !strings.Contains(r.Diagnostic, "separate") {
		t.Errorf("missing guidance on single-string argument list: %s", r.Diagnostic)
	}
}
