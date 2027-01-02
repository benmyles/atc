package atc

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// A backup can contain valid JSON but lose the association between
// the prepared candidate and its reservation. Never turn that into an
// instruction to retire an operation or finish a different generation.
func (d *lab) damagedJournal(id string, mutations map[string]string) {
	d.t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(d.state, "state.sqlite"))
	if err != nil {
		d.t.Fatal(err)
	}
	defer db.Close()
	var phase, intent, action string
	if err := db.QueryRow("SELECT phase,intent,action FROM operations WHERE id=?", id).Scan(&phase, &intent, &action); err != nil {
		d.t.Fatal(err)
	}
	for name, change := range mutations {
		d.t.Run(name, func(t *testing.T) {
			if _, err := db.Exec("UPDATE operations SET "+change+" WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := db.Exec("UPDATE operations SET phase=?,intent=?,action=? WHERE id=?", phase, intent, action, id); err != nil {
					t.Fatal(err)
				}
			}()
			result := d.invoke(nil, "recover", "--preview")
			if result.err != nil || result.code != coordination || !strings.Contains(strings.ToLower(string(result.output)), "journal") {
				t.Fatalf("unexpected recovery %v exit %d decision %v", result.err, result.code, result.data["review"] != nil)
			}
		})
	}
	if pending := d.ok("status")["pending"]; pending != id {
		d.t.Fatal(pending)
	}
}

func TestRecoveryRejectsInconsistentDeliveryJournal(t *testing.T) {
	d := newDeliveryLab(t, policy)
	exp := d.exportArgs()
	plan := d.ok(append(exp, "--preview")...)
	args := append(exp, "--apply", plan["plan"].(string), "--request-id", "export-record")
	d.crash("export-created", args...)
	d.damagedJournal("export-record", map[string]string{
		"phase":       "phase='publishing'",
		"action":      "action='publish'",
		"association": `intent=json_set(intent,'$.task',7)`,
		"export-plan": `intent=json_set(intent,'$.export.id','incomplete')`,
		"tip":         `intent=json_set(intent,'$.tip','other')`,
	})
	id := d.apply("recover")["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	pub := d.publishArgs(id)
	approval := d.ok(append(pub, "--preview")...)
	send := append(pub, "--apply", approval["plan"].(string), "--request-id", "publish-record")
	d.crash("publish-after", send...)
	before := d.upstreamRefs()
	d.damagedJournal("publish-record", map[string]string{
		"unknown":         "phase='unknown'",
		"mismatched-task": `intent=json_set(intent,'$.record.task',7)`,
		"export-identity": `intent=json_set(intent,'$.record.data.plan_id','incomplete')`,
		"generation":      `intent=json_set(intent,'$.generation',-1)`,
		"empty":           `phase='intent',intent='{}'`,
	})
	if r := d.apply("recover"); r["recovered"] != true || before == "" || d.upstreamRefs() != before {
		t.Fatal(r)
	}
	d.assertCleanDelivery()
}

func TestRecoveryRejectsInconsistentHistoryJournal(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "late draft\n")
	args := []string{"--as", "A", "checkpoint", "-m", "save", "--request-id", "prepared"}
	d.crash("history-pinned", args...)
	d.damagedJournal("prepared", map[string]string{
		"missing-checkpoint": `intent=json_remove(intent,'$.checkpoint')`,
		"missing-lease":      `intent=json_remove(intent,'$.plan.leases.auth')`,
		"wrong-path":         `intent=json_set(intent,'$.checkpoint.paths[0]','other')`,
		"wrong-task":         `intent=json_set(intent,'$.checkpoint.task',5)`,
		"wrong-message":      `intent=json_set(intent,'$.message','changed','$.checkpoint.message','changed')`,
		"missing-time":       `intent=json_remove(intent,'$.checkpoint.at')`,
		"wrong-parent":       `intent=json_set(intent,'$.checkpoint.parent_tip','different')`,
		"unexpected-phase":   `phase='writing'`,
		"wrong-generation":   `intent=json_set(intent,'$.new_integration',json_extract(intent,'$.plan.base'))`,
		"unknown-action":     `action='other',intent=json_set(intent,'$.plan.action','other')`,
	})
	if m := d.apply("recover"); m["checkpoint"] != "1.1" || encode(m) != encode(d.ok(args...)) {
		t.Fatal(m)
	}
	if d.get("auth") != "late draft\n" {
		t.Fatal("changed live work")
	}
	d.ok("doctor")
}

func TestRecoveryBindsPreparedCheckpointToApproval(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "review me\n")
	args := []string{"--as", "A", "checkpoint", "-m", "save\n\ncontext", "--request-id", "prepared"}
	d.crash("history-pinned", args...)
	before := d.invoke(nil, "recover", "--preview")
	if before.code != 0 || before.err != nil {
		t.Fatal(before.code, before.err)
	}
	review := obj(before.data["review"])
	if review["checkpoint"] == nil || obj(review["checkpoint"])["message"] != "save\n\ncontext" {
		t.Fatal("recovery omitted the checkpoint under review")
	}
	db := d.receiptDB()
	if _, err := db.Exec(`UPDATE operations SET intent=json_set(intent,'$.checkpoint.at',json_extract(intent,'$.checkpoint.at')+1) WHERE id='prepared'`); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "recover", "--apply", savePreview(t, before.output))
	d.assertGen(0)
	if got := d.apply("recover"); encode(got) != encode(d.ok(args...)) {
		t.Fatal("lost recovery response", got)
	}
	d.assertGen(1)
}

func TestRecoveryRejectsInconsistentRestackJournal(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	for i, w := range []string{"Base", "Mid", "Leaf"} {
		d.start(w, i+1)
		d.commit(w, w, "original\n")
	}
	d.apply("depends", "2", "1")
	d.apply("depends", "3", "2")
	d.commit("Base", "Base", "newer\n")
	token := d.ok("restack", "1", "--preview")["plan"].(string)
	args := []string{"restack", "1", "--apply", token, "--request-id", "group"}
	d.crash("history-pinned", args...)
	d.damagedJournal("group", map[string]string{
		"missing":         `intent=json_remove(intent,'$.checkpoints[1]')`,
		"incomplete-plan": `intent=json_remove(intent,'$.plan.branch[0]')`,
		"worker":          `intent=json_set(intent,'$.checkpoints[0].worker','foreign')`,
		"action":          `intent=json_set(intent,'$.checkpoints[1].action','restore')`,
		"message":         `intent=json_set(intent,'$.checkpoints[0].message','unexpected')`,
		"parent":          `intent=json_set(intent,'$.checkpoints[1].parent_tip',json_extract(intent,'$.plan.base'))`,
		"membership":      `intent=json_remove(intent,'$.checkpoints[1].members."1"')`,
		"scope":           `intent=json_remove(intent,'$.plan.affected[0]')`,
		"anchor":          `intent=json_set(intent,'$.plan.anchors',json_array(1,3))`,
		"operation":       `intent=json_set(intent,'$.checkpoints[1].operation','unexpected')`,
	})
	d.ok("task", "ask", "3", "Recheck the leaf")
	paused := d.ok("recover", "--preview")
	if decision := obj(paused["review"]); decision["decision"] != "abandon stale candidate" || !strings.Contains(decision["reason"].(string), "Recheck the leaf") {
		t.Fatal("mistook a planning change for corruption", decision)
	}
	d.ok("task", "answer", "3", "checked")
	d.expect(coordination, "recover", "--apply", paused["plan"].(string))
	if res := d.apply("recover"); len(list(res["checkpoints"])) != 2 || encode(res) != encode(d.ok(args...)) {
		t.Fatal("lost group", res)
	}
	d.assertGen(7)
	d.ok("doctor")
}

func TestRecoveryCompletesReviewedDependencyAndReconcile(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Base", 1)
	d.start("Child", 2)
	recoverOne := func(id string, action ...string) {
		t.Helper()
		plan := d.ok(append(action, "--preview")...)["plan"].(string)
		args := append(action, "--apply", plan, "--request-id", id)
		d.crash("history-pinned", args...)
		result := d.apply("recover")
		if result["operation"] != id || encode(result) != encode(d.ok(args...)) {
			t.Fatal(result)
		}
	}
	d.commit("Base", "auth", "one\n")
	recoverOne("empty", "depends", "2", "1")
	d.commit("Child", "other", "two\n")
	d.commit("Base", "auth", "update\n")
	recoverOne("replay", "depends", "2", "1")
	d.git("switch", "-q", "-c", "moved")
	recoverOne("branch", "reconcile")
	d.assertGen(6)
	d.ok("doctor")
	d.ok("check", "all", "--task", "2", "--wait")
}
