package atc

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoveryChecksUnwrittenRestoreInputs(t *testing.T) {
	for _, change := range []string{"content", "identity", "attributes"} {
		t.Run(change, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			d.commit("A", "auth", "one\n")
			d.commit("A", "auth", "two\n")
			plan := d.ok("restore", "1.1", "--preview")
			d.crash("restore-before-write", "restore", "1.1", "--apply", plan["plan"].(string))
			prior := d.ok("recover", "--preview")
			switch change {
			case "content":
				d.put("auth", "later edit\n")
			case "identity":
				d.put("replacement", "two\n")
				if err := os.Rename(filepath.Join(d.root, "replacement"), filepath.Join(d.root, "auth")); err != nil {
					t.Fatal(err)
				}
			case "attributes":
				d.put(".gitattributes", "auth text\n")
			}
			want := d.get("auth")
			newPlan := d.ok("recover", "--preview")
			if newPlan["plan"] == prior["plan"] || obj(newPlan["review"])["decision"] != "abandon stale candidate" || obj(newPlan["review"])["reason"] == "" {
				t.Fatal("stale recovery would resume", obj(newPlan["review"])["decision"])
			}
			d.expect(coordination, "recover", "--apply", prior["plan"].(string))
			d.ok("recover", "--apply", newPlan["plan"].(string))
			if d.get("auth") != want || d.ok("status")["pending"] != "" {
				t.Fatal("overwrote newer input or stranded a pre-write intent")
			}
			d.assertGen(2)
		})
	}
}

func TestRestoreChecksBothSidesBeforeRecording(t *testing.T) {
	for _, phase := range []string{"restore-after-write", "history-in-transaction"} {
		for _, side := range []string{"live", "displaced"} {
			t.Run(phase+"/"+side, func(t *testing.T) {
				d := newLab(t, policy)
				d.init()
				d.start("A", 1)
				d.commit("A", "auth", "one\n")
				d.commit("A", "auth", "two\n")
				plan := d.ok("restore", "1.1", "--preview")
				writer, err := os.OpenFile(filepath.Join(d.root, "auth"), os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer writer.Close()
				r := d.pausedCommand(phase, func() {
					if d.get("auth") != "one\n" {
						t.Fatal("fixture did not reach live replacement")
					}
					if side == "displaced" {
						if _, err := writer.WriteString("late editor save\n"); err != nil {
							t.Fatal(err)
						}
						if err := writer.Sync(); err != nil {
							t.Fatal(err)
						}
					} else {
						d.put("replacement", "one\n")
						if err := os.Rename(filepath.Join(d.root, "replacement"), filepath.Join(d.root, "auth")); err != nil {
							t.Fatal(err)
						}
					}
				}, "restore", "1.1", "--apply", plan["plan"].(string), "--request-id", "affected")
				if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "private side") {
					t.Fatalf("confirmed restore over a late editor save: %s", r.output)
				}
				d.assertGen(2)
				if d.ok("status")["pending"] != "affected" || d.get("auth") != "one\n" {
					t.Fatal("expected preserved live and pending state")
				}
				m := d.expect(coordination, "recover", "--preview")
				if !strings.Contains(encode(m), "private side") {
					t.Fatal(m)
				}
				dir := filepath.Join(d.state, "restore", digest("affected"))
				private, err := filepath.Glob(filepath.Join(dir, "payload-*"))
				if err != nil || len(private) != 1 {
					t.Fatal(private, err)
				}
				b, err := os.ReadFile(private[0])
				if err != nil || !bytes.HasPrefix(b, []byte("two\n")) || bytes.Contains(b, []byte("late editor save")) != (side == "displaced") {
					t.Fatal("missing displaced bytes", err)
				}
			})
		}
	}
}
