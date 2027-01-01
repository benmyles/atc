package runner

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedLaunchConfirmsShutdownInWriterLock(t *testing.T) {
	dir := t.TempDir()
	w, err := os.CreateTemp(dir, "writer-*")
	must(t, err)
	defer w.Close()
	id := strings.Repeat("a", 32)
	r, err := invoke(context.Background(), invocation{Path: filepath.Join(dir, "absent"), Dir: dir, Writer: id}, 5, io.Discard, io.Discard, w)
	if err == nil || !r.NotStarted || r.ExitCode != -1 {
		t.Fatalf("missing confirmation: %+v %v", r, err)
	}
	if got := read(t, w.Name()); got != id {
		t.Errorf("shutdown record %q want %q", got, id)
	}
}

func TestExecutableResolutionMatchesEffectivePermissions(t *testing.T) {
	const name = "atc-test-formatter"
	parent := t.TempDir()
	first := filepath.Join(parent, "first", name)
	second := filepath.Join(parent, "second", name)
	write(t, first, "#!/bin/sh\necho incorrect\n")
	write(t, second, "#!/bin/sh\necho expected\n")
	// The owner cannot execute the first file, even though the
	// permission bit for other users is set.
	must(t, os.Chmod(first, 0645))
	must(t, os.Chmod(second, 0755))
	path := strings.Join([]string{filepath.Dir(first), filepath.Dir(second), os.Getenv("PATH")}, string(os.PathListSeparator))
	t.Setenv("PATH", path)
	want, err := exec.LookPath(name)
	must(t, err)
	f := newFixture(t, "sha1", `[checks.all]
command=["atc-test-formatter"]
`)
	got, err := executable(name, path, f.root)
	if err != nil || got != want {
		t.Errorf("selected %s, wanted %s, err %v", got, want, err)
	}
	if want == second {
		if _, err = executable(first, path, f.root); err == nil {
			t.Error("an inaccessible program passed recipe admission")
		}
		r := f.run(f.pin(), "all")
		if !r.Valid || r.Outcome != "passed" || read(t, r.Log) != "expected\n" {
			t.Errorf("failed to run accessible tool: %s (%s)", r.Outcome, r.Diagnostic)
		}
	}
}

func TestMissingOrPartialSupervisorReportRemainsAmbiguous(t *testing.T) {
	for _, text := range []string{"", "{}", "null", `{"NotStarted":true,`, `{"NotStarted":true,"ExitCode":0}`, `{"ExitCode":0} garbage`} {
		result, err := readSupervisorReport(strings.NewReader(text))
		if err == nil || result.NotStarted || result.ExitCode != -1 {
			t.Errorf("accepted incomplete result %q as %+v (%v)", text, result, err)
		}
	}
	want := execution{ExitCode: -1, NotStarted: true, Error: "missing program"}
	data, err := json.Marshal(want)
	must(t, err)
	got, err := readSupervisorReport(strings.NewReader(string(data)))
	if err != nil || got != want {
		t.Fatalf("lost startup failure %v %v", got, err)
	}
}

func TestFailedStartDoesNotStrandVerificationSlot(t *testing.T) {
	f := newFixture(t, "sha1", `
[checks.tool]
command=["./tool"]
[checks.after]
command=["true"]
`)
	f.write("tool", "#!"+filepath.Join(f.state, "missing-interpreter")+"\n")
	must(t, os.Chmod(filepath.Join(f.root, "tool"), 0755))
	q := f.pin()
	got := f.run(q, "tool")
	if got.Outcome != "setup" || got.Valid || got.ExitCode != -1 || !strings.Contains(got.Diagnostic, "no such file") {
		t.Fatalf("unexpected start failure: %+v", got)
	}
	// No project command started. A future cleanup must be able to
	// distinguish this from a writer whose supervisor never reported.
	p, err := openPool(f.state, false)
	must(t, err)
	if len(p.Slots) != 1 {
		p.guard.Close()
		t.Fatalf("got %d slots, want one", len(p.Slots))
	}
	if p.Slots[0].Phase != "quarantine" || p.Slots[0].Writer != "" {
		t.Errorf("failed start left an ambiguous writer: %+v", p.Slots[0])
	}
	p.guard.Close()
	next := f.run(q, "after")
	if !next.Valid || next.Slot == got.Slot || next.Outcome != "passed" {
		t.Fatal(next)
	}
	if err := Cleanup(f.state); err != nil {
		t.Fatal("a command that never started left a permanent slot", err)
	}
}

func TestInstallerSuccessDoesNotSupplyMissingCheckExit(t *testing.T) {
	f := newFixture(t, "sha1", `
[prepare.ready]
command=["sh","-ec","echo install; echo ready >installed"]
outputs=["installed"]
[prepare.incomplete]
command=["true"]
outputs=["absent"]
[prepare.failure]
command=["sh","-c","exit 13"]
outputs=["absent"]
[checks.unavailable]
prepare=["ready"]
command=["./missing"]
[checks.absent]
prepare=["incomplete"]
command=["echo","must not run"]
[checks.failure]
prepare=["failure"]
command=["echo","must not run"]
[checks.passing]
prepare=["ready"]
command=["true"]
`)
	q := f.pin()
	for _, tc := range []struct {
		name string
		code int
	}{{"unavailable", -1}, {"absent", -1}, {"failure", 13}} {
		r := f.run(q, tc.name)
		if r.Valid || r.Outcome != "setup" || r.ExitCode != tc.code || strings.Contains(read(t, r.Log), "must not run") {
			t.Errorf("wrong check outcome after %s: exit %d, wanted %d; %s", tc.name, r.ExitCode, tc.code, r.Diagnostic)
		}
	}
	if r := f.run(q, "passing"); !r.Valid || r.Outcome != "passed" || r.ExitCode != 0 {
		t.Fatal(r)
	}
}
