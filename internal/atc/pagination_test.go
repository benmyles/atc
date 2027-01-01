package atc

import (
	"database/sql"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJobCursorBeyondMaximumPage(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Fill a disposable queue without launching any commands.
	if _, err = db.Exec(`WITH RECURSIVE nums(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM nums WHERE n<1002)
		INSERT INTO jobs(key,input,status,submitted,priority)
		SELECT 'job-'||n,'{}','canceled',1,0 FROM nums`); err != nil {
		t.Fatal(err)
	}
	first := d.ok("jobs", "--after", "0", "--limit", "1000")
	if first["more"] != true || first["after"] != float64(1000) || len(list(first["jobs"])) != 1000 {
		t.Fatal("incomplete first page")
	}
	rest := d.ok("jobs", "--after", fmt.Sprint(first["after"]))
	if rest["more"] != false || rest["after"] != float64(1002) || len(list(rest["jobs"])) != 2 {
		t.Fatal(rest)
	}
}

func TestHistoryContinuesPastLimitAndNewerChanges(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.commit("A", "auth", "one\n")
	d.commit("B", "other", "two\n")
	d.commit("A", "auth", "three\n")
	d.commit("B", "other", "four\n")
	assertPage := func(want string, more bool, args ...string) {
		t.Helper()
		page := d.ok(append([]string{"history"}, args...)...)
		labels := []string{}
		for _, row := range list(page["checkpoints"]) {
			cp := obj(row)
			labels = append(labels, fmt.Sprint(cp["task"], ".", cp["number"]))
		}
		if strings.Join(labels, " ") != want || page["more"] != more || more && page["before"] != labels[len(labels)-1] || !more && page["before"] != nil {
			t.Fatalf("history %v returned %v more=%v before=%v", args, labels, page["more"], page["before"])
		}
	}
	assertPage("2.2 1.2", true, "--limit", "2")
	d.commit("A", "auth", "newer\n")
	assertPage("2.1 1.1", false, "--before", "1.2", "--limit", "2")
	assertPage("1.3", true, "--limit", "1", "--task", "1")
	assertPage("1.2 1.1", false, "--before", "1.3", "--task", "1")
	assertPage("", false, "--before", "1.1")
	for _, label := range []string{"2.1", "1.4", "1", "0.0", "invalid"} {
		d.expect(usage, "history", "--task", "1", "--before", label)
	}
	cmd := exec.Command(d.bin, "history", "--task", "1", "--limit", "1")
	cmd.Dir, cmd.Env = d.root, d.env
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "atc history --task 1 --before 1.3 --limit 1") {
		t.Fatalf("missing command to continue %q %v", out, err)
	}
}

func TestJobCursorSurvivesChangingPriority(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("A", 1)
	d.commit("A", "auth", "work\n")
	d.ok("check", "pause", "--workspace")
	d.paused()
	defer func() { d.unblock(); d.ok("run") }()
	d.ok("check", "color", "--workspace")
	d.ok("check", "pause", "--task", "1")
	first := d.ok("--as", "A", "jobs", "--limit", "1")
	if first["more"] != true || !strings.Contains(encode(first["guidance"]), "atc --as A jobs --after 0") {
		t.Fatalf("no complete listing available from the priority view, more=%v guidance=%v", first["more"], first["guidance"])
	}
	page := func(after, want string, more bool) {
		t.Helper()
		m := d.ok("--as", "A", "jobs", "--limit", "1", "--after", after)
		jobs := list(m["jobs"])
		if len(jobs) != 1 || fmt.Sprint(obj(jobs[0])["id"]) != want || fmt.Sprint(m["after"]) != want || m["more"] != more {
			t.Errorf("after %s returned %s", after, encode(m))
		}
	}
	page("0", "1", true)
	d.unblock()
	d.ok("run")
	page("1", "2", true)
	page("2", "3", false)
	last := d.ok("jobs", "--after", "3")
	if len(list(last["jobs"])) != 0 || last["more"] != false || last["after"] != float64(3) {
		t.Fatal(last)
	}
	for _, value := range []string{"-1", "extra", "9223372036854775808"} {
		d.expect(usage, "jobs", "--after", value)
	}
}
