package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Both the external writer and every delivery command use a disposable
// local bare remote. Recovery must inspect that target without sending
// anything, even if another writer has updated it more than once.
func TestPublicationRecoveryBindsDivergentTip(t *testing.T) {
	d := newDeliveryLab(t, policy)
	id := d.apply(d.exportArgs()...)["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	pub := d.publishArgs(id)
	review := d.ok(append(pub, "--preview")...)
	args := append(pub, "--apply", review["plan"].(string), "--request-id", "paused-pub")
	d.crash("publish-before", args...)
	if d.upstreamRefs() != "" {
		t.Fatal("fixture already wrote a remote ref")
	}
	set := func(tip string) {
		t.Helper()
		d.git("--git-dir", d.upstream, "fetch", "--no-tags", "--no-write-fetch-head", d.root, tip+":refs/heads/review/one")
	}
	second := d.git("commit-tree", d.head+"^{tree}", "-p", d.head, "-m", "other local writer")
	set(d.head)
	preview := d.ok("recover", "--preview")
	if obj(preview["review"])["observed"] != "diverged" || obj(preview["review"])["observed_tip"] != d.head {
		t.Error("recovery does not identify the inspected ref")
	}
	set(second)
	result := d.invoke(nil, "recover", "--apply", preview["plan"].(string))
	if result.err != nil || result.code != coordination || d.ok("status")["pending"] != "paused-pub" {
		t.Fatalf("retired the operation using an obsolete observation: %d %v", result.code, result.err)
	}
	fresh := d.ok("recover", "--preview")
	if fresh["plan"] == preview["plan"] || obj(fresh["review"])["observed_tip"] != second {
		t.Fatal("second observed tip missing")
	}
	if r := d.ok("recover", "--apply", fresh["plan"].(string)); r["retired"] != "paused-pub" {
		t.Fatal(r)
	}
	rejected := encode(d.expect(coordination, args...))
	if strings.Contains(rejected, "atc recover") || !strings.Contains(rejected, "retired") || !strings.Contains(rejected, "target") || !strings.Contains(rejected, "do not retry") {
		t.Error("retired publication needs an external inspection warning", rejected)
	}
	if d.upstreamRefs() != "refs/heads/review/one "+second {
		t.Fatal("recovery overwrote the other writer")
	}
	d.assertCleanDelivery()
}

func TestRecoveryInspectsCompletedExportAndPublication(t *testing.T) {
	d := newDeliveryLab(t, policy)
	exp := d.exportArgs()
	plan := d.ok(append(exp, "--preview")...)
	args := append(exp, "--apply", plan["plan"].(string), "--request-id", "first-export")
	d.crash("export-created", args...)
	rec := d.ok("recover", "--preview")
	path := filepath.Join(d.dest, "auth")
	if err := os.WriteFile(path, []byte("late editor\n"), 0644); err != nil {
		t.Fatal(err)
	}
	d.expect(coordination, "recover", "--apply", rec["plan"].(string))
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "late editor\n" {
		t.Fatal("changed review file", err)
	}
	if err := os.WriteFile(path, []byte("reviewed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got := d.apply("recover")
	if got["requires_verification"] != true || encode(got) != encode(d.ok(args...)) {
		t.Fatal("replay did not return recovered export")
	}
	id := got["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	pub := d.publishArgs(id)
	approval := d.ok(append(pub, "--preview")...)
	send := append(pub, "--apply", approval["plan"].(string), "--request-id", "first-pub")
	d.crash("publish-after", send...)
	before := d.upstreamRefs()
	record := d.apply("recover")
	if record["recovered"] != true || record["observed"] != obj(got["candidate"])["commit"] || encode(record) != encode(d.ok(send...)) {
		t.Fatal("failed to record observed target", record)
	}
	if before == "" || d.upstreamRefs() != before {
		t.Fatal("repeated publication")
	}
	d.assertCleanDelivery()
}

func TestConfirmedDeliveryReportsFailedJournalCommit(t *testing.T) {
	d := newDeliveryLab(t, policy)
	db := d.receiptDB()
	deliver := func(id string, cmd []string) M {
		t.Helper()
		token := d.ok(append(cmd, "--preview")...)["plan"].(string)
		args := append(cmd, "--apply", token, "--request-id", id)
		if _, err := db.Exec(`CREATE TRIGGER fail_confirmation BEFORE UPDATE OF phase ON operations
			WHEN NEW.phase='done' BEGIN SELECT RAISE(ABORT,'confirmation rejected'); END`); err != nil {
			t.Fatal(err)
		}
		reply := d.expect(internal, args...)
		msg := encode(reply["error"])
		if !strings.Contains(msg, "confirmed") || !strings.Contains(msg, "do not retry") || !strings.Contains(msg, "atc recover --preview") || !strings.Contains(msg, id) || !strings.Contains(msg, "confirmation rejected") {
			t.Errorf("missing recovery warning after %s: %s", id, msg)
		}
		if reply["operation"] != id || d.ok("status")["pending"] != id {
			t.Fatal("lost exact operation")
		}
		before := d.upstreamRefs()
		if cmd[0] == "publish" && before == "" {
			t.Fatal("test never reached local publication")
		}
		d.expect(coordination, args...)
		if _, err := db.Exec("DROP TRIGGER fail_confirmation"); err != nil {
			t.Fatal(err)
		}
		restored := d.apply("recover")
		if restored["operation"] != id || encode(restored) != encode(d.ok(args...)) || d.upstreamRefs() != before {
			t.Fatal("duplicate or unconfirmed operation")
		}
		return restored
	}
	ex := deliver("lost-export", d.exportArgs())
	id := ex["export"].(string)
	d.ok("check", "all", "--export", id, "--wait")
	pub := deliver("lost-publication", d.publishArgs(id))
	if pub["observed"] != obj(ex["candidate"])["commit"] {
		t.Fatal("did not recover the confirmed ref")
	}
	d.assertCleanDelivery()
}
