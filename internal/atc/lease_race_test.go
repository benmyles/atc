package atc

import (
	"strings"
	"testing"
	"time"
)

func TestLeaseCannotBeRevivedDuringRenewal(t *testing.T) {
	for _, command := range []string{"claim", "renew"} {
		t.Run(command, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("A", 1)
			d.ok("--as", "A", "claim", "auth", "other")
			d.put("auth", "unfinished\n")
			db := d.receiptDB()
			expires := time.Now().Add(2 * time.Second)
			if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.claims.auth.expires',?)`, expires.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			args := []string{"--as", "A", command, "auth", "other"}
			if command == "claim" {
				args = append(args, "extra")
			}
			before := d.ok("status")["claims"]
			r := d.pausedCommand(command+"-in-transaction", func() {
				time.Sleep(time.Until(expires.Add(time.Millisecond)))
			}, args...)
			if r.err != nil || r.code != coordination || !strings.Contains(encode(r.data), "expired") {
				t.Fatalf("invocation outlived original lease: %v %s", r.err, r.output)
			}
			if after := d.ok("status")["claims"]; encode(after) != encode(before) {
				t.Fatal("expired renewal changed a claim", before, after)
			}
			d.expect(coordination, "--as", "A", "claim", "auth")
			d.ok("--as", "A", "read", "auth")
			d.ok("--as", "A", "claim", "--review", "auth")
			d.ok("--as", "A", "checkpoint", "auth", "-m", "fresh review")
			d.assertGen(1)
		})
	}
}
