package atc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The source is absent both in the base and on disk. The remembered
// association with the claim is the only way to review its contribution.
func movedDraft(t *testing.T, reviewed bool) *lab {
	t.Helper()
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.ok("--as", "W", "claim", "from")
	d.put("from", "uncommitted source\n")
	d.ok("--as", "W", "release")
	d.ok("--as", "W", "claim", "from", "to", "auth")
	if err := os.Rename(filepath.Join(d.root, "from"), filepath.Join(d.root, "to")); err != nil {
		t.Fatal(err)
	}
	if reviewed {
		d.ok("--as", "W", "release", "from", "to")
		d.ok("--as", "W", "read", "from")
		d.ok("--as", "W", "read", "to")
		d.ok("--as", "W", "claim", "--review", "from", "to")
		d.put("to", "uncommitted source\nedited after review\n")
	}
	return d
}

func TestReleaseRefusesToStrandMovedDraft(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reviewed bool
	}{{"observed", false}, {"reviewed", true}} {
		t.Run(tc.name, func(t *testing.T) {
			d := movedDraft(t, tc.reviewed)
			for _, half := range []string{"from", "to"} {
				m := d.expect(coordination, "--as", "W", "release", "auth", half)
				if !strings.Contains(encode(m), "from") || !strings.Contains(encode(m), "to") {
					t.Fatal("release did not identify the pair", m)
				}
				status := d.ok("status")
				if len(obj(status["claims"])) != 3 || len(obj(status["drafts"])) != 0 {
					t.Fatal("refusal changed ownership", status)
				}
			}
			d.ok("--as", "W", "release", "auth")
			if m := d.ok("--as", "W", "release", "from", "to"); len(list(m["drafts"])) != 2 {
				t.Fatal("lost a move", m)
			}
			d.ok("--as", "W", "read", "from")
			d.ok("--as", "W", "read", "to")
			d.ok("--as", "W", "claim", "--review", "from", "to")
			d.apply("--as", "W", "checkpoint", "from", "to", "-m", "moved bytes")
			d.assertGen(1)
		})
	}
}

func TestReviewedMoveUsesOneLeaseDeadline(t *testing.T) {
	d := movedDraft(t, true)
	claims := func() (float64, float64, float64) {
		t.Helper()
		c := obj(d.ok("status")["claims"])
		exp := func(p string) float64 { return obj(c[p])["expires"].(float64) }
		return exp("from"), exp("to"), exp("auth")
	}
	prev, _, other := claims()
	for _, arg := range [][]string{{"renew", "to"}, {"claim", "from"}} {
		reply := d.ok(append([]string{"--as", "W"}, arg...)...)
		if arg[0] == "renew" && len(list(reply["claims"])) != 2 {
			t.Fatal("renew should show both paths", reply)
		}
		from, to, untouched := claims()
		if from != to || to <= prev || untouched != other {
			t.Errorf("%v split move or extended unrelated file: %v %v (previous %v) %v (expected %v)", arg, from, to, prev, untouched, other)
		}
		prev = to
	}
	d.native("editor", "PreToolUse", "Bash", "bind", M{"command": "atc --as W status"}, false)
	edit := M{"file_path": "to"}
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		d.native("editor", event, "Edit", "pair", edit, false)
		from, to, untouched := claims()
		if from != to || to <= prev || untouched != other {
			t.Fatalf("%s split move or extended unrelated file: %v %v (previous %v) %v (expected %v)", event, from, to, prev, untouched, other)
		}
		prev = to
	}
}

func TestReviewedMoveSurvivesIdenticalSibling(t *testing.T) {
	d := movedDraft(t, true)
	d.put("auth", d.get("to"))
	res := d.ok("--as", "W", "release")
	if len(list(res["drafts"])) != 3 {
		t.Fatal("identical edit erased the known move", res)
	}
	for path, raw := range obj(d.ok("status")["drafts"]) {
		if paired := obj(raw)["move"] != nil; paired != (path != "auth") {
			t.Fatalf("wrong association at %s: %v", path, raw)
		}
	}
	d.ok("--as", "W", "read", "from")
	d.ok("--as", "W", "read", "to")
	d.expect(coordination, "--as", "W", "claim", "--review", "to")
	d.ok("--as", "W", "claim", "--review", "from", "to")
	d.apply("--as", "W", "checkpoint", "from", "to", "-m", "reviewed pair")
	d.assertGen(1)
}

func TestExplicitDraftReleaseKeepsPairWithIdenticalEdit(t *testing.T) {
	d := movedDraft(t, false)
	d.put("auth", d.get("to"))
	res := d.ok("--as", "W", "release", "from", "to")
	v := d.ok("status")
	if len(list(res["drafts"])) != 2 || len(obj(v["claims"])) != 1 || obj(v["claims"])["auth"] == nil {
		t.Fatalf("explicit pair lost the absent source or freed the other edit: %v", res)
	}
	for _, name := range []string{"from", "to"} {
		move, ok := obj(obj(v["drafts"])[name])["move"].(map[string]any)
		if !ok || move["from"] != "from" || move["to"] != "to" {
			t.Fatal(move)
		}
	}
	d.ok("--as", "W", "release", "auth")
	d.ok("--as", "W", "handoff", "1", "--to", "New", "--note", "review both")
	d.ok("--as", "New", "start", "1")
	d.ok("--as", "New", "read", "from")
	d.ok("--as", "New", "read", "to")
	d.ok("--as", "New", "claim", "--review", "from", "to")
	d.apply("--as", "New", "checkpoint", "from", "to", "-m", "moved bytes")
	d.assertGen(1)
	if draft := obj(d.ok("status")["drafts"]); len(draft) != 1 || draft["auth"] == nil || d.get("auth") != d.get("to") {
		t.Fatal("lost the independent edit", draft)
	}
}

func TestMoveCopyWhenTargetChangesBeforeReview(t *testing.T) {
	for _, wasCopy := range []bool{true, false} {
		name := "later"
		if wasCopy {
			name = "together"
		}
		t.Run(name, func(t *testing.T) {
			d := movedDraft(t, false)
			old := d.get("to")
			if wasCopy {
				d.put("auth", old)
			}
			d.ok("--as", "W", "release", "from", "to")
			d.put("to", "edited before reclaim\n")
			if !wasCopy {
				d.put("auth", old)
			}
			d.ok("--as", "W", "release", "auth")
			d.ok("--as", "W", "handoff", "1", "--to", "Next")
			d.ok("--as", "Next", "start", "1")
			for _, p := range []string{"from", "to", "auth"} {
				d.ok("--as", "Next", "read", p)
			}
			d.ok("--as", "Next", "claim", "--review", "from", "to", "auth")
			d.expect(coordination, "--as", "Next", "checkpoint", "to", "--preview")
			if !wasCopy {
				d.expect(coordination, "--as", "Next", "checkpoint", "from", "to", "--preview")
				d.assertGen(0)
				return
			}
			d.apply("--as", "Next", "checkpoint", "from", "to", "-m", "reviewed")
			d.apply("--as", "Next", "checkpoint", "auth", "-m", "independent")
			d.assertGen(2)
		})
	}
}

func TestMoveDistinguishesContemporaneousCopy(t *testing.T) {
	for _, when := range []string{"reviewed", "later"} {
		t.Run(when, func(t *testing.T) {
			d := movedDraft(t, false)
			original := d.get("to")
			if when == "reviewed" {
				d.put("auth", original)
			} else {
				d.put("auth", "different\n")
			}
			d.ok("--as", "W", "release", "from", "to")
			d.ok("--as", "W", "release", "auth")
			for _, p := range []string{"from", "to", "auth"} {
				d.ok("--as", "W", "read", p)
			}
			d.ok("--as", "W", "claim", "--review", "from", "to", "auth")
			d.put("to", "edited after reclaim\n")
			if when == "later" {
				d.put("auth", original)
			}
			for _, p := range []string{"to", "auth"} {
				d.ok("--as", "W", "read", p)
			}
			d.expect(coordination, "--as", "W", "checkpoint", "to", "--preview")
			if when == "later" {
				d.expect(coordination, "--as", "W", "checkpoint", "from", "to", "--preview")
				d.assertGen(0)
				return
			}
			r := d.apply("--as", "W", "checkpoint", "from", "to", "-m", "edited one duplicate")
			if encode(r["remaining_claims"]) != `["auth"]` || d.get("auth") != original {
				t.Fatal("affected the other edit", r)
			}
			d.apply("--as", "W", "checkpoint", "auth", "-m", "separate work")
			d.assertGen(2)
		})
	}
}

func TestMoveReviewAfterDestinationChanges(t *testing.T) {
	d := movedDraft(t, false)
	d.ok("--as", "W", "release", "from", "to")
	d.ok("--as", "W", "read", "from")
	d.ok("--as", "W", "read", "to")
	d.put("to", "updated outside the lease\n")
	d.expect(coordination, "--as", "W", "claim", "--review", "from", "to")
	d.expect(coordination, "--as", "W", "claim", "--review", "to")
	d.ok("--as", "W", "read", "to")
	d.ok("--as", "W", "claim", "--review", "from", "to")
	if r := d.invoke(nil, "--as", "W", "checkpoint", "to", "--preview"); r.err != nil || r.code != coordination {
		t.Fatalf("allowed a single-path preview after accepting the pair: exit %d err %v", r.code, r.err)
	}
	d.ok("--as", "W", "release", "from", "to")
	for _, p := range []string{"from", "to"} {
		d.ok("--as", "W", "read", p)
	}
	d.ok("--as", "W", "claim", "--review", "from", "to")
	result := d.apply("--as", "W", "checkpoint", "from", "to", "-m", "reviewed both files")
	if encode(result["released"]) != `["from","to"]` || d.get("to") != "updated outside the lease\n" {
		t.Fatal("incomplete move", result)
	}
	d.assertGen(1)
}

func TestInterruptedMoveIgnoresIndependentActiveEdits(t *testing.T) {
	d := movedDraft(t, false)
	db := d.receiptDB()
	if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.claims.from.expires',1)`); err != nil {
		t.Fatal(err)
	}
	r := d.pausedCommand("release-before-transaction", func() { d.put("auth", "concurrent but disjoint\n") }, "--as", "W", "start", "1")
	if r.err != nil || r.code != 0 {
		t.Fatalf("unrelated edit blocked expiry: %d %v", r.code, r.data["error"])
	}
	if obj(d.ok("status")["drafts"])["from"] == nil || d.get("auth") != "concurrent but disjoint\n" {
		t.Fatal("lost unrelated edits")
	}
}

func TestMoveSurvivesOneLeaseExpiring(t *testing.T) {
	for _, first := range []string{"from", "to"} {
		t.Run(first, func(t *testing.T) {
			other := "from"
			if first == "from" {
				other = "to"
			}
			d := movedDraft(t, false)
			deadline := obj(obj(d.ok("status")["claims"])[other])["expires"]
			db := d.receiptDB()
			if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.claims.'||?||'.expires',1)`, first); err != nil {
				t.Fatal(err)
			}
			d.ok("--as", "W", "start", "1")
			state := d.ok("status")
			if obj(state["drafts"])[first] == nil || obj(state["claims"])[first] != nil || obj(obj(state["claims"])[other])["expires"] != deadline {
				t.Fatal("lost the interrupted source, released a live claim or extended a lease")
			}
			d.ok("--as", "W", "read", first)
			hint := func(want string) {
				t.Helper()
				step := obj(list(d.ok("--as", "W", "next", "--mine")["tasks"])[0])["next"].(string)
				if !strings.Contains(step, "move group") || !strings.Contains(step, want) {
					t.Errorf("missing %q advice in %q", want, step)
				}
			}
			hint("atc --as W release")
			msg := d.expect(coordination, "--as", "W", "claim", "--review", first)
			if !strings.Contains(encode(msg), "release") || !strings.Contains(encode(msg), other) {
				t.Error("no way to resume the move", msg)
			}
			d.expect(coordination, "--as", "W", "checkpoint", other, "--preview")
			d.ok("--as", "W", "release", other)
			d.ok("--as", "W", "release", "auth")
			hint("atc --as W claim --review")
			d.ok("--as", "W", "claim", "auth")
			for _, p := range []string{first, other} {
				d.ok("--as", "W", "read", p)
			}
			d.expect(coordination, "--as", "W", "claim", "--review", other)
			d.ok("--as", "W", "claim", "--review", first, other)
			d.apply("--as", "W", "checkpoint", first, other, "-m", "after both reviews")
			if len(obj(d.ok("status")["claims"])) != 1 || d.get("to") != "uncommitted source\n" {
				t.Fatal("lost the move or freed an unrelated claim")
			}
			d.assertGen(1)
		})
	}
}

func TestInterruptedMoveWithIdenticalEdits(t *testing.T) {
	for _, cause := range []string{"stop", "expire"} {
		t.Run(cause, func(t *testing.T) {
			d := movedDraft(t, false)
			d.put("auth", d.get("to"))
			d.ok("--as", "W", "claim", "other")
			d.put("other", "independent\n")
			before := d.get(".git/index")
			if cause == "stop" {
				d.ok("--as", "W", "stop")
			} else {
				db := d.receiptDB()
				if _, err := db.Exec(`UPDATE workspace SET state=json_set(state,'$.claims.from.expires',1,'$.claims.to.expires',1,'$.claims.auth.expires',1,'$.claims.other.expires',1)`); err != nil {
					t.Fatal(err)
				}
				d.ok("--as", "W", "start", "1")
			}
			status := d.ok("status")
			drafts := obj(status["drafts"])
			if len(drafts) != 4 || drafts["from"] == nil || len(obj(status["claims"])) != 0 {
				t.Fatalf("interruption dropped the source of an ambiguous move, drafts %v", drafts)
			}
			g := obj(drafts["from"])["move_group"]
			for _, name := range []string{"auth", "to", "from"} {
				draft := obj(drafts[name])
				if g == nil || draft["move_group"] != g || draft["move"] != nil || draft["needs_review"] != true {
					t.Fatal("must preserve ambiguity", draft)
				}
			}
			if obj(drafts["other"])["move_group"] != nil {
				t.Fatal("included an unrelated edit")
			}
			d.ok("task", "assign", "1", "--to", "Next")
			start := d.ok("--as", "Next", "start", "1")
			if !strings.Contains(start["guidance"].(string), "move group") {
				t.Error("missing joint review advice")
			}
			for _, name := range []string{"from", "to", "auth"} {
				d.ok("--as", "Next", "read", name)
			}
			for _, group := range [][]string{{"from"}, {"to", "auth"}, {"from", "to"}} {
				r := d.expect(coordination, append([]string{"--as", "Next", "claim", "--review"}, group...)...)
				if !strings.Contains(encode(r), "move group") {
					t.Error(r)
				}
			}
			d.ok("--as", "Next", "claim", "--review", "from", "to", "auth")
			d.expect(coordination, "--as", "Next", "checkpoint", "to", "--preview")
			plan := d.ok("--as", "Next", "checkpoint", "from", "to", "--preview")
			if obj(obj(plan["review"])["move_sources"])["from"] == nil {
				t.Fatal("lost source")
			}
			d.ok("--as", "Next", "checkpoint", "from", "to", "--apply", plan["plan"].(string), "-m", "reviewed after interruption")
			v := d.ok("status")
			if len(obj(v["claims"])) != 1 || obj(v["claims"])["auth"] == nil || len(obj(v["drafts"])) != 1 || obj(v["drafts"])["other"] == nil || d.get("auth") != d.get("to") || d.get(".git/index") != before {
				t.Fatal("changed unrelated work")
			}
			d.assertGen(1)
		})
	}
}

func TestReleaseCannotDropAmbiguousMoveSource(t *testing.T) {
	d := movedDraft(t, false)
	d.put("auth", d.get("to"))
	for _, selection := range [][]string{nil, {"from"}, {"from", "auth", "to"}} {
		r := d.expect(coordination, append([]string{"--as", "W", "release"}, selection...)...)
		if !strings.Contains(encode(r), "from") || !strings.Contains(encode(r), "atc --as W release") {
			t.Error("no route to explicit selection", r)
		}
		state := d.ok("status")
		if len(obj(state["claims"])) != 3 || len(obj(state["drafts"])) != 0 {
			t.Fatal("release split ownership")
		}
	}
	d.ok("--as", "W", "release", "from", "to")
	d.ok("--as", "W", "release", "auth")
}
