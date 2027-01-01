package atc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadDistinguishesAbsentAndEmpty(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	const path = "not here\non disk"
	read := func(absent bool) {
		t.Helper()
		m := d.ok("--as", "W", "read", path)
		if m["absent"] != absent || m["content"] != "" || m["_notice"] != nil {
			t.Fatal(m)
		}
		cmd := exec.Command(d.bin, "--as", "W", "read", path)
		cmd.Dir, cmd.Env = d.root, d.env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || len(out) != 0 || strings.Contains(stderr.String(), "here\non disk") {
			t.Fatalf("read bytes or unescaped path changed %q %q %v", out, stderr.String(), err)
		}
		if absent != strings.Contains(stderr.String(), "absent") || (!absent && stderr.Len() > 0) {
			t.Fatal(stderr.String())
		}
	}
	read(true)
	d.ok("--as", "W", "claim", path)
	d.put(path, "")
	read(false)
}

func TestEditedDraftMoveKeepsItsReviewedSource(t *testing.T) {
	d := newLab(t, policy)
	d.put("human", "human bytes\n")
	d.init()
	d.ok("task", "add", "move", "--owner", "W1", "--path", "src/")
	d.start("W2", 2)
	d.ok("--as", "W2", "claim", "src/peer")
	d.put("src/peer", "peer draft\n")
	d.ok("--as", "W1", "start", "1")
	const from, to = "src/draft", "src/result"
	d.ok("--as", "W1", "claim", from)
	d.put(from, "first\n")
	d.ok("--as", "W1", "release")
	d.ok("--as", "W1", "claim", from, to)
	if err := os.Rename(filepath.Join(d.root, from), filepath.Join(d.root, to)); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "W1", "release")
	d.ok("--as", "W1", "handoff", "1", "--to", "W3", "--note", "finish the second line")
	for _, worker := range []string{"W3", "W4"} {
		d.ok("--as", worker, "start", "1")
		before := d.ok("diff", "--live", "--task", "1")
		if before["moves"] == nil || strings.Contains(encode(before), "src/peer") {
			t.Fatal("move missing before reclaim", before)
		}
		d.ok("--as", worker, "read", from)
		d.ok("--as", worker, "read", to)
		d.ok("--as", worker, "claim", "--review", from, to)
		d.put(to, "first\nsecond by "+worker+"\n")
		partial := d.ok("--as", worker, "diff", "--mine", to)
		if partial["moves"] != nil || strings.Contains(encode(partial), from) {
			t.Fatal("a narrow diff leaked the other half", partial)
		}
		rejected := d.expect(coordination, "--as", worker, "checkpoint", to, "--preview")
		if !strings.Contains(encode(rejected), from) || !strings.Contains(encode(rejected), to) {
			t.Fatal("partial selection should name both paths", rejected)
		}
		d.put(from, "replacement\n")
		d.expect(coordination, "--as", worker, "checkpoint", from, "--preview")
		if err := os.Remove(filepath.Join(d.root, from)); err != nil {
			t.Fatal(err)
		}
		diff := d.ok("--as", worker, "diff", "--mine", "--stat")
		if !strings.Contains(encode(diff["moves"]), from) || strings.Contains(encode(diff), "src/peer") ||
			len(list(obj(diff["stat"])["files"])) != 1 {
			t.Fatal(diff)
		}
		preview := d.ok("--as", worker, "checkpoint", "--preview")
		review := obj(preview["review"])
		if obj(review["move_sources"])[from] == nil || len(obj(review["proposed"])) != 1 {
			t.Fatal(preview)
		}
		if worker == "W3" {
			cmd := exec.Command(d.bin, "--as", worker, "diff", "--mine")
			cmd.Dir, cmd.Env = d.root, d.env
			var notice bytes.Buffer
			cmd.Stderr = &notice
			out, err := cmd.Output()
			if err != nil || string(out) != partial["diff"] || !strings.Contains(notice.String(), from) || !strings.Contains(notice.String(), to) {
				t.Fatalf("move notice must be separate from patch data %q %q %v", out, notice.String(), err)
			}
			d.ok("--as", worker, "release")
			d.ok("--as", worker, "handoff", "1", "--to", "W4", "--note", "finish both paths")
			continue
		}
		result := d.ok("--as", worker, "checkpoint", from, to, "-m", "finish", "--apply", preview["plan"].(string))
		if len(list(result["released"])) != 2 || len(list(result["remaining_claims"])) != 0 {
			t.Fatal(result)
		}
		d.ok("--as", worker, "done")
		d.ok("check", "all", "--task", "1", "--wait")
		v := obj(list(d.ok("--as", worker, "status", "--mine")["tasks"])[0])
		if v["blocker"] != nil || v["path_warnings"] != nil || v["ready_for_review"] != true || strings.Contains(v["next"].(string), "peer") {
			t.Fatal(v)
		}
	}
	if d.get("human") != "human bytes\n" || d.get("src/peer") != "peer draft\n" ||
		d.get(to) != "first\nsecond by W4\n" {
		t.Fatal("handoff damaged nearby work")
	}
}

func TestMoveLinkCannotCrossAReplacementLease(t *testing.T) {
	origin := draftOrigin{OID: "first", Task: 1, Session: "worker", Generation: 9}
	move := draftMove{From: "src", To: "dst", Origin: origin}
	claim := func(path string) *Claim {
		link := move
		return &Claim{Path: path, Task: 1, Session: "worker", Generation: 9, Move: &link}
	}
	from, to := claim("src"), claim("dst")
	s := &State{Claims: map[string]*Claim{"src": from, "dst": to}, DraftOrigins: map[string][]draftOrigin{"src": {origin}}}
	if s.activeMove(from) == nil || s.activeMove(to) == nil {
		t.Fatal("lost joint claim")
	}
	for _, change := range []func(*Claim){
		func(c *Claim) { c.Generation++ },
		func(c *Claim) { c.Session = "different" },
		func(c *Claim) { c.Task++ },
		func(c *Claim) { c.Move = nil },
		func(c *Claim) { c.Move.TargetOID = "not reviewed" },
	} {
		renewed := claim("dst")
		change(renewed)
		s.Claims["dst"] = renewed
		if s.activeMove(from) != nil || s.activeMove(renewed) != nil {
			t.Fatal("link crossed a changed claim")
		}
	}
	delete(s.Claims, "dst")
	if s.activeMove(from) != nil {
		t.Fatal("link survived a partial release")
	}
	s.Claims["dst"] = to
	delete(s.DraftOrigins, "src")
	if s.activeMove(to) != nil {
		t.Fatal("link survived retirement")
	}
}
