package atc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaimExplainsAllRequiredReadsBeforeRetry(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.ok("task", "add", "shared", "--owner", "A", "--collaborator", "B")
	d.ok("--as", "A", "start", "1")
	d.ok("--as", "B", "start", "1")
	d.start("C", 2)
	for _, worker := range []string{"B", "C"} {
		d.ok("--as", worker, "read", "auth")
		d.ok("--as", worker, "read", "remove me")
	}
	d.ok("--as", "A", "claim", "auth", "remove me")
	d.put("auth", "first draft\n")
	d.put("remove me", "second draft\n")
	d.ok("--as", "A", "release")

	foreign := encode(d.expect(coordination, "--as", "C", "claim", "--review", "auth"))
	if !strings.Contains(foreign, "task 1") || !strings.Contains(foreign, "handoff") || strings.Contains(foreign, "retry") {
		t.Errorf("rereading cannot give C ownership: %s", foreign)
	}
	msg := encode(d.expect(coordination, "--as", "B", "claim", "other", "remove me", "auth", "--resource", "build"))
	for _, want := range []string{"stale read", "auth", "remove me", "atc --as B read", "atc --as B claim --review --resource build"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
	if strings.Contains(msg, "other") || strings.Contains(msg, "first draft") || len(obj(d.ok("status")["claims"])) != 0 {
		t.Fatal("incorrect scope or partial acquisition", msg)
	}
	d.ok("--as", "B", "read", "auth")
	msg = encode(d.expect(coordination, "--as", "B", "claim", "--review", "auth", "remove me"))
	if strings.Contains(msg, "auth") || !strings.Contains(msg, "remove me") {
		t.Error("fresh read should not need repeating", msg)
	}
	d.ok("--as", "B", "read", "remove me")
	d.expect(coordination, "--as", "B", "claim", "auth", "remove me")
	d.ok("--as", "B", "claim", "--review", "auth", "remove me", "other", "--resource", "build")
	d.apply("--as", "B", "checkpoint", "auth", "remove me", "-m", "reviewed both")
	d.ok("--as", "B", "release")
}

func TestMissingQuickIdentifiesSeparateProfiles(t *testing.T) {
	d := newLab(t, "[checks.quick]\ncommand=[\"true\"]\n")
	d.init()
	msg := encode(d.expect(prerequisite, "quick")["error"])
	for _, want := range []string{"[quick]", "atc.toml", "atc check", "[checks.NAME]"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
	d.ok("check", "quick", "--workspace", "--wait")
}

func TestResourceClaimShowsReusableOption(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Dev", 1)
	cmd := exec.Command(d.bin, "--as", "Dev", "claim", "--resource", "build", "remove me")
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.CombinedOutput()
	const key = "//resource/build"
	if err != nil || strings.Contains(string(out), key) || !strings.Contains(string(out), "--resource build") || !strings.Contains(string(out), `"remove me"`) {
		t.Fatalf("ambiguous claim summary: %v %q", err, out)
	}
	for _, cmd := range []string{"release", "renew"} {
		if msg := encode(d.expect(usage, "--as", "Dev", cmd, key)); !strings.Contains(msg, "--resource build") {
			t.Error("missing resource option", msg)
		}
	}
	if c := obj(d.ok("status")["claims"])[key]; c == nil || obj(c)["resource"] != true {
		t.Fatal("changed structured key or released claim")
	}
	d.ok("--as", "Dev", "renew", "--resource", "build")
	busy := encode(d.expect(coordination, "--as", "Dev", "quick", "--resource", "build"))
	if strings.Contains(busy, key) || !strings.Contains(busy, "atc --as Dev quick") {
		t.Error("missing quick recovery", busy)
	}
	d.ok("--as", "Dev", "quick")
	d.start("Other", 2)
	d.expect(coordination, "--as", "Other", "claim", "--resource", "build")
	d.ok("--as", "Dev", "release", "--resource", "build", "remove me")
	notice := encode(d.ok("--as", "Other", "inbox")["events"])
	if !strings.Contains(notice, "--resource build released") || strings.Contains(notice, key) {
		t.Error("release notice should name the option", notice)
	}
	d.ok("--as", "Other", "claim", "--resource", "build")
}

func TestInvalidEditArgumentsLeaveLeasesAlone(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("Dev", 1)
	d.ok("--as", "Dev", "claim", "auth")
	d.put("auth", "still editing\n")
	if _, err := d.receiptDB().Exec(`UPDATE workspace SET state=json_set(state,'$.claims.auth.expires',1)`); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"read", "auth", "auth"}, {"read", "auth", "."}, {"quick", "."}} {
		res := d.expect(usage, append([]string{"--as", "Dev"}, args...)...)
		if !strings.Contains(encode(res), "unexpected arguments for "+args[0]) {
			t.Errorf("argument count hidden by path validation for %q: %v", args, res)
		}
	}
	for _, args := range [][]string{{"claim", "auth", "./auth"}, {"claim", "--resource", "bad name"}} {
		res := d.expect(usage, append([]string{"--as", "Dev"}, args...)...)
		if strings.Contains(encode(res), "Directory scopes") {
			t.Errorf("irrelevant directory guidance for %q: %v", args, res)
		}
	}
	if obj(d.ok("status")["claims"])["auth"] == nil {
		t.Fatal("usage errors processed expiry")
	}
	d.ok("--as", "Dev", "read", "auth")
	d.ok("--as", "Dev", "claim", "--review", "auth")
	d.ok("--as", "Dev", "quick")
}

func TestMoveGuidanceIncludesAbsentSource(t *testing.T) {
	d := movedDraft(t, false)
	partial := encode(d.expect(coordination, "--as", "W", "checkpoint", "to", "--preview"))
	if !strings.Contains(partial, "both paths") || !strings.Contains(partial, "diff --mine") || strings.Contains(partial, "reconcile") {
		t.Error("worker still holds the original claims", partial)
	}
	d.ok("--as", "W", "release", "from", "to")
	msg := encode(d.expect(coordination, "--as", "W", "claim", "--review", "from", "to"))
	for _, want := range []string{"from", "to", "absent", "atc --as W read", "atc --as W claim --review"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in %s", want, msg)
		}
	}
	d.ok("--as", "W", "read", "to")
	d.expect(coordination, "--as", "W", "claim", "--review", "from", "to")
	d.ok("--as", "W", "read", "from")
	d.ok("--as", "W", "claim", "--review", "from", "to")
	for _, path := range []string{"from", "to"} {
		msg = encode(d.expect(coordination, "--as", "W", "checkpoint", path, "--preview"))
		if !strings.Contains(msg, "both paths") || !strings.Contains(msg, "from") || !strings.Contains(msg, "to") {
			t.Error("missing counterpart", msg)
		}
	}
	d.apply("--as", "W", "checkpoint", "from", "to", "-m", "both names")
}

func TestClaimAdviceAfterSwitchingTasks(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "first task\n")
	d.ok("--as", "A", "release")
	d.start("A", 2)
	for _, cmd := range []string{"claim", "renew", "release", "checkpoint"} {
		args := []string{"--as", "A", cmd, "auth"}
		if cmd == "checkpoint" {
			args = append(args, "--preview")
		}
		r := encode(d.expect(coordination, args...))
		if !strings.Contains(r, "atc --as A start 1") || strings.Contains(r, "--to A") {
			t.Errorf("%s advised writing to self: %s", cmd, r)
		}
	}
	d.ok("--as", "A", "start", "1")
	d.ok("--as", "A", "read", "auth")
	d.ok("--as", "A", "claim", "--review", "auth")
	d.start("B", 3)
	for _, cmd := range []string{"renew", "release", "checkpoint"} {
		args := []string{"--as", "B", cmd, "auth"}
		if cmd == "checkpoint" {
			args = append(args, "--preview")
		}
		r := encode(d.expect(coordination, args...))
		if !strings.Contains(r, "held by A") || !strings.Contains(r, "task note 1 TEXT --to A") || strings.Contains(r, "subscribed") {
			t.Errorf("%s lost holder or implied a subscription: %s", cmd, r)
		}
	}
	d.ok("--as", "A", "checkpoint", "auth", "-m", "on original task")
	d.assertGen(1)
}

func TestInterruptedMoveListsEveryPathBeforeReview(t *testing.T) {
	d := movedDraft(t, false)
	d.put("auth", d.get("to"))
	d.ok("--as", "W", "stop")
	d.ok("--as", "W", "start", "1")
	r := encode(d.expect(coordination, "--as", "W", "claim", "to"))
	for _, item := range []string{"move group", "from", "auth", "to", "absent", "atc --as W claim --review"} {
		if !strings.Contains(r, item) {
			t.Errorf("missing %q from %s", item, r)
		}
	}
	for _, path := range []string{"auth", "from", "to"} {
		d.ok("--as", "W", "read", path)
	}
	d.ok("--as", "W", "claim", "--review", "auth", "from", "to")
	d.apply("--as", "W", "checkpoint", "from", "to", "-m", "move only")
}

func TestClaimAndReadWarnAboutLFSPointer(t *testing.T) {
	d := newLFSLab(t)
	const path = "art/data.bin"
	pointer := d.git("show", "HEAD:"+path) + "\n"
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "read", path)
	d.put(path, pointer)
	msg := encode(d.expect(coordination, "--as", "A", "claim", path))
	if !strings.Contains(msg, "stale read") || !strings.Contains(msg, "Git LFS") {
		t.Error("missing explanation for identical Git entry", msg)
	}
	cmd := exec.Command(d.bin, "--as", "A", "read", path)
	cmd.Dir, cmd.Env = d.root, d.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || string(out) != pointer || !strings.Contains(stderr.String(), "Git LFS pointer") {
		t.Errorf("read should preserve pointer bytes and warn separately: %v %q", err, stderr.String())
	}
	res := d.ok("--as", "A", "claim", path)
	if hint := res["guidance"].(string); !strings.Contains(hint, path) || !strings.Contains(hint, "Git LFS pointer") {
		t.Error("missing pointer warning", hint)
	}
	d.ok("--as", "A", "release")
}

func TestImplicitCheckpointCannotSplitRevertedMove(t *testing.T) {
	d := movedDraft(t, true)
	d.put("from", "new work at the old name\n")
	if err := os.Remove(filepath.Join(d.root, "to")); err != nil {
		t.Fatal(err)
	}
	for _, selection := range [][]string{nil, {"from"}, {"to"}, {"from", "to"}} {
		args := append([]string{"--as", "W", "checkpoint", "--preview"}, selection...)
		msg := encode(d.expect(coordination, args...))
		if !strings.Contains(msg, "both paths") || !strings.Contains(msg, "release") {
			t.Error("cannot tell how to resume a reverted move", msg)
		}
	}
	d.expect(coordination, "--as", "W", "checkpoint", "-m", "would split move")
	d.assertGen(0)
	if len(obj(d.ok("status")["claims"])) != 3 {
		t.Fatal("split the move")
	}
	d.ok("--as", "W", "release", "from", "to")
	d.ok("--as", "W", "read", "from")
	d.ok("--as", "W", "claim", "--review", "from")
	d.crash("history-pinned", "--as", "W", "checkpoint", "from", "-m", "reviewed replacement")
	d.apply("recover")
	d.assertGen(1)
	if d.get("from") != "new work at the old name\n" || obj(d.ok("status")["claims"])["auth"] == nil {
		t.Fatal("lost replacement or unrelated claim")
	}
}

func TestClaimAndReleaseRecheckTrackingRules(t *testing.T) {
	for _, phase := range []string{"claim-before-transaction", "claim-in-transaction", "release-before-transaction"} {
		t.Run(phase, func(t *testing.T) {
			d := newLFSLab(t)
			const path, rules = "art/new.bin", "art/.gitattributes"
			pointer := d.git("show", "HEAD:art/data.bin") + "\n"
			original := d.get(rules)
			d.init()
			d.start("A", 1)
			d.ok("--as", "A", "claim", path, "auth")
			d.put(path, pointer)
			args := []string{"--as", "A", "release", path, "auth"}
			claiming := strings.HasPrefix(phase, "claim")
			if claiming {
				d.ok(args...)
				d.ok("--as", "A", "read", path)
				args = []string{"--as", "A", "claim", "--review", path, "auth"}
			}
			before := d.ok("status")
			// The file and its Git entry stay identical. The live pointer
			// becomes ordinary text while ownership is being transferred.
			r := d.pausedCommand(phase, func() { d.put(rules, "") }, args...)
			if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "attributes") {
				t.Fatalf("accepted changed tracking during %s: %s", phase, r.output)
			}
			d.put(rules, original)
			after := d.ok("status")
			if encode(before["claims"]) != encode(after["claims"]) || encode(before["drafts"]) != encode(after["drafts"]) || d.get(path) != pointer {
				t.Fatal("ownership or pointer changed")
			}
			d.ok(args...)
			if claiming {
				d.apply("--as", "A", "checkpoint", path, "-m", "reviewed pointer")
			}
		})
	}
}

func TestAbsentSubdirectoryReadPointsToDraftWithoutReviewingIt(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "port/labels")
	d.put("port/labels", "draft\n")
	d.ok("--as", "A", "release")
	d.ok("--as", "A", "handoff", "1", "--to", "B")
	d.ok("--as", "B", "start", "1")
	sub := *d
	sub.root = filepath.Join(d.root, "port")
	// The worker switched directories after reading the start summary.
	m := sub.ok("--as", "B", "read", "port/labels")
	hint, _ := m["guidance"].(string)
	if m["path"] != "port/port/labels" || m["absent"] != true || m["content"] != "" ||
		!strings.Contains(hint, `"port/labels"`) || !strings.Contains(hint, `"labels"`) {
		t.Fatal(m)
	}
	cmd := exec.Command(d.bin, "--as", "B", "read", "port/labels")
	cmd.Dir, cmd.Env = sub.root, sub.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil || len(out) != 0 || !strings.Contains(stderr.String(), hint) {
		t.Fatalf("read should keep the hint on stderr: %q %q %v", out, stderr.String(), err)
	}
	sub.expect(coordination, "--as", "B", "claim", "--review", "labels")
	if m := sub.ok("--as", "B", "read", "labels"); m["content"] != "draft\n" || m["guidance"] != nil {
		t.Fatal(m)
	}
	sub.ok("--as", "B", "claim", "--review", "labels")
	// A distinct nested path is still available for ordinary work.
	sub.ok("--as", "B", "claim", "port/labels")
	if claims := obj(sub.ok("status")["claims"]); len(claims) != 2 || claims["port/port/labels"] == nil || claims["port/labels"] == nil {
		t.Fatal(claims)
	}
}
