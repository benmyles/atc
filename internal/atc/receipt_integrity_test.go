package atc

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// Use separate real checks on the same revision. A stale backup with a
// result from another profile must never grant credit for the failed one.
const twoProfiles = `[checks.all]
command=["false"]
[checks.lint]
command=["true"]
`

func (d *lab) receiptDB() *sql.DB {
	d.t.Helper()
	d.ok("run")
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { db.Close() })
	return db
}

func (d *lab) expectEvidenceProblem(args ...string) {
	d.t.Helper()
	r := d.invoke(nil, args...)
	if r.err != nil || r.code != prerequisite || !strings.Contains(encode(r.data["error"]), "inconsistent") || r.data["plan"] != nil || r.data["receipt"] != nil {
		d.t.Errorf("did not refuse mismatched evidence for %v, exit %d error %v", args, r.code, r.err)
	}
}

func TestReceiptCannotDescribeAnotherRequest(t *testing.T) {
	d := newLab(t, twoProfiles)
	d.init()
	d.start("Owner", 1)
	d.commit("Owner", "auth", "saved\n")
	good := requestID(d.ok("--as", "First", "check", "lint", "--task", "1", "--wait"))
	bad := requestID(d.expect(assertion, "--as", "Second", "check", "all", "--task", "1", "--wait"))
	db := d.receiptDB()
	var saved string
	if err := db.QueryRow("SELECT receipt FROM requests WHERE id=?", bad).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE requests SET receipt=(SELECT receipt FROM requests WHERE id=?) WHERE id=?", good, bad); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem("receipt", bad)
	d.expectEvidenceProblem("wait", bad)
	d.expectEvidenceProblem("--as", "Owner", "start", "1")
	d.expectEvidenceProblem("doctor")
	d.expectEvidenceProblem("recover", "--preview")
	if _, err := db.Exec("UPDATE requests SET receipt=? WHERE id=?", saved, bad); err != nil {
		t.Fatal(err)
	}
	d.expect(assertion, "wait", bad)
	d.ok("wait", good)
	d.ok("doctor")
}

func TestTaskResultMustAgreeWithJobAndReceipt(t *testing.T) {
	d := newLab(t, twoProfiles)
	d.init()
	d.start("Owner", 1)
	d.commit("Owner", "auth", "saved\n")
	bad := requestID(d.expect(assertion, "check", "all", "--task", "1", "--wait"))
	db := d.receiptDB()
	var saved string
	if err := db.QueryRow("SELECT result FROM jobs WHERE id=1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{
		`json_set(result,'$.job',3)`,
		`json_set(result,'$.input.generation',10)`,
		`json_set(result,'$.result.outcome','passed','$.result.exit_code',0)`,
	} {
		if _, err := db.Exec("UPDATE jobs SET result=" + change + " WHERE id=1"); err != nil {
			t.Fatal(err)
		}
		d.expectEvidenceProblem("status")
		d.expectEvidenceProblem("receipt", bad)
		if _, err := db.Exec("UPDATE jobs SET result=? WHERE id=1", saved); err != nil {
			t.Fatal(err)
		}
	}
	if obj(list(d.ok("status")["tasks"])[0])["ready_for_review"] != false {
		t.Error("failed check gave credit")
	}
}

func TestAuditDetectsMissingHalfOfReceipt(t *testing.T) {
	for _, lost := range []string{"job", "request"} {
		t.Run(lost, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			id := requestID(d.ok("check", "all", "--workspace", "--wait"))
			db := d.receiptDB()
			// Model a partially restored database in this test checkout.
			db.SetMaxOpenConns(1)
			if _, err := db.Exec("PRAGMA foreign_keys=OFF"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("DELETE FROM " + lost + "s"); err != nil {
				t.Fatal(err)
			}
			d.expectEvidenceProblem("doctor")
			d.expectEvidenceProblem("recover", "--preview")
			if lost == "job" {
				d.expectEvidenceProblem("receipt", id)
			} else {
				d.expectEvidenceProblem("status")
			}
		})
	}
}

func TestExportCannotBorrowPassingCheckFromOtherProfile(t *testing.T) {
	d := newDeliveryLab(t, twoProfiles)
	id := d.apply(d.exportArgs()...)["export"].(string)
	d.ok("check", "lint", "--export", id, "--wait")
	d.expect(assertion, "check", "all", "--export", id, "--wait")
	preview := append(d.publishArgs(id), "--preview")
	d.expect(prerequisite, preview...)
	db := d.receiptDB()
	if _, err := db.Exec(`UPDATE jobs SET result=json_set((SELECT result FROM jobs WHERE id=1),'$.job',2) WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	d.expectEvidenceProblem(preview...)
	if d.upstreamRefs() != "" {
		t.Fatal("preview changed target")
	}
	d.assertCleanDelivery()
}
