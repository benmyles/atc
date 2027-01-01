package atc

import (
	"strings"
	"testing"
)

// Keep both branches and their successful checks intact. Replacing
// just the lookup row used to redirect a selection to the other branch.
func TestExportSelectionRequiresOriginalApproval(t *testing.T) {
	d := newDeliveryLab(t, policy)
	first := d.apply(append(d.exportArgs(), "--request-id", "first")...)
	args := []string{"export", "--task", "1", "--dest", d.dest + "-two", "--branch", "review/two", "--request-id", "second"}
	second := d.apply(args...)
	for _, out := range []M{first, second} {
		d.ok("check", "all", "--export", out["export"].(string), "--wait")
		d.ok("publish", "--export", out["export"].(string), "--preview")
	}
	db := d.receiptDB()
	if _, err := db.Exec("CREATE TABLE records AS SELECT rowid AS seq,* FROM exports;CREATE TABLE finished AS SELECT * FROM operations WHERE action='export'"); err != nil {
		t.Fatal(err)
	}
	selected := second["export"].(string)
	for _, tc := range []struct{ name, change string }{
		{"other-branch", `UPDATE exports SET data=(SELECT data FROM records ORDER BY seq LIMIT 1) WHERE id=?`},
		{"missing-row", `DELETE FROM exports WHERE id=?`},
		{"tip", `UPDATE exports SET tip='another' WHERE id=?`},
		{"task", `UPDATE exports SET task=37 WHERE id=?`},
		{"missing-operation", `DELETE FROM operations WHERE json_extract(result,'$.export')=?`},
		{"approved-source", `UPDATE operations SET intent=json_set(intent,'$.tip','earlier') WHERE json_extract(result,'$.export')=?`},
		{"approved-branch", `UPDATE operations SET intent=json_set(intent,'$.export.branch','changed') WHERE json_extract(result,'$.export')=?`},
		{"result-branch", `UPDATE operations SET result=json_set(result,'$.candidate.branch','changed') WHERE json_extract(result,'$.export')=?`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, e := db.Exec(tc.change, selected); e != nil {
				t.Fatal(e)
			}
			defer func() {
				if _, e := db.Exec("DELETE FROM exports; INSERT INTO exports SELECT id,task,tip,data FROM records ORDER BY seq; DELETE FROM operations WHERE action='export';INSERT INTO operations SELECT * FROM finished ORDER BY rowid"); e != nil {
					t.Fatal(e)
				}
			}()
			for _, cmd := range [][]string{{"doctor"}, {"recover", "--preview"}, {"publish", "--export", selected, "--preview"}, {"publish", "--task", "1", "--preview"}, {"check", "all", "--export", selected, "--wait"}} {
				r := d.invoke(nil, cmd...)
				if r.err != nil || r.code != prerequisite || !strings.Contains(string(r.output), "export") {
					t.Errorf("%s failed to diagnose inconsistent export %s: exit %d, err %v", strings.Join(cmd[:min(2, len(cmd))], " "), tc.name, r.code, r.err)
				}
			}
		})
	}
	d.ok("doctor")
	d.ok("recover", "--preview")
	restored := obj(obj(d.ok("publish", "--task", "1", "--preview")["review"])["record"])
	if encode(restored["data"]) != encode(second["candidate"]) || d.upstreamRefs() != "" {
		t.Fatal("wrong candidate")
	}
	d.assertCleanDelivery()
}
