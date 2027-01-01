package atc

import (
	"strings"
	"testing"
)

func (d *lab) checkSavedReply(id string, args []string, changes map[string]string) {
	d.t.Helper()
	db := d.receiptDB()
	var good string
	if err := db.QueryRow("SELECT result FROM operations WHERE id=?", id).Scan(&good); err != nil {
		d.t.Fatal(err)
	}
	for which, change := range changes {
		d.t.Run(id+"-"+which, func(t *testing.T) {
			if _, err := db.Exec("UPDATE operations SET result="+change+" WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := db.Exec("UPDATE operations SET result=? WHERE id=?", good, id); err != nil {
					t.Fatal(err)
				}
			}()
			got := d.invoke(nil, args...)
			if got.err != nil || got.code != prerequisite || !strings.Contains(string(got.output), "operation") || got.data["operation"] != nil {
				t.Fatalf("returned a damaged response for %s: exit %d, err %v", id, got.code, got.err)
			}
		})
	}
}
func TestHistoryRetryVerifiesCommittedResult(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "initial\n")
	cmd := []string{"--as", "A", "checkpoint", "auth", "-m", "initial", "--request-id", "initial"}
	original := d.ok(cmd...)
	d.commit("A", "auth", "later\n")
	d.checkSavedReply("initial", cmd, map[string]string{
		"other-operation": `(SELECT result FROM operations WHERE action='checkpoint' AND id!='initial')`,
		"label":           `json_set(result,'$.checkpoint','1.2')`,
		"generation":      `json_set(result,'$.generation',2)`,
		"integration":     `json_set(result,'$.integration','other')`,
		"commit":          `json_set(result,'$.commit','different')`,
		"tree":            `json_remove(result,'$.tree')`,
		"empty":           `'{}'`,
		"invalid":         `'nonsense'`,
	})
	if encode(d.ok(cmd...)) != encode(original) || d.get("auth") != "later\n" {
		t.Fatal("lost historical reply")
	}
	d.assertGen(2)
}
func TestDeliveryRetryVerifiesCommittedResult(t *testing.T) {
	d := newDeliveryLab(t, policy)
	apply := func(id string, cmd []string) ([]string, M) {
		plan := d.ok(append(cmd, "--preview")...)
		args := append(cmd, "--request-id", id, "--apply", plan["plan"].(string))
		return args, d.ok(args...)
	}
	export, ex := apply("record", d.exportArgs())
	id := ex["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	send, pub := apply("delivered", d.publishArgs(id))
	before := d.upstreamRefs()
	d.checkSavedReply("record", export, map[string]string{
		"branch": `json_set(result,'$.candidate.branch','unrelated')`,
		"id":     `json_set(result,'$.export','other')`,
	})
	d.checkSavedReply("delivered", send, map[string]string{
		"missing":  `json_remove(result,'$.published')`,
		"other":    `json_set(result,'$.published.branch','another')`,
		"observed": `json_set(json_remove(result,'$.published'),'$.observed','elsewhere','$.recovered',json('true'))`,
	})
	if encode(d.ok(export...)) != encode(ex) || encode(d.ok(send...)) != encode(pub) || before == "" || d.upstreamRefs() != before {
		t.Fatal("unexpected repeat delivery")
	}
	d.assertCleanDelivery()
}
