package atc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMovedActiveObservationCannotBeCaptured(t *testing.T) {
	for _, src := range []string{"auth", "new"} {
		d := newLab(t, policy)
		d.init()
		d.start("W1", 1)
		d.start("W2", 2)
		d.ok("--as", "W1", "claim", src)
		d.put(src, "only W1 has seen this\n")
		d.ok("--as", "W1", "read", src)
		d.ok("--as", "W2", "claim", "other")
		if err := os.Rename(filepath.Join(d.root, src), filepath.Join(d.root, "other")); err != nil {
			t.Fatal(err)
		}
		d.expect(coordination, "--as", "W2", "checkpoint", "other", "--preview")
		d.expect(coordination, "--as", "W2", "checkpoint", "other", "-m", "not mine")
		d.assertGen(0)
	}
}

func TestReleasedMovePairSurvivesHandoff(t *testing.T) {
	for _, src := range []string{"new", "auth"} {
		for _, handoff := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-handoff-%t", src, handoff), func(t *testing.T) {
				d := newLab(t, policy)
				d.init()
				d.start("W1", 1)
				d.start("W2", 2)
				d.ok("--as", "W1", "claim", src)
				d.put(src, "moved after reclaim\n")
				d.ok("--as", "W1", "release")
				d.ok("--as", "W1", "claim", src, "other")
				if err := os.Rename(filepath.Join(d.root, src), filepath.Join(d.root, "other")); err != nil {
					t.Fatal(err)
				}
				if src == "auth" {
					d.put(src, "old\n")
				}
				res := d.ok("--as", "W1", "release")
				if len(list(res["drafts"])) != 2 {
					t.Fatal("lost unchanged source", res)
				}
				d.expect(coordination, "--as", "W2", "claim", src)
				worker := "W1"
				if handoff {
					worker = "W3"
					d.ok("--as", "W1", "handoff", "1", "--to", worker, "--note", "move after review")
				}
				m := d.ok("--as", worker, "start", "1")
				for _, draft := range list(m["drafts"]) {
					if obj(draft)["move"] == nil || obj(draft)["needs_review"] != true {
						t.Fatal(m)
					}
				}
				d.ok("--as", worker, "read", src)
				d.expect(coordination, "--as", worker, "claim", "--review", src, "other")
				d.ok("--as", worker, "read", "other")
				d.expect(coordination, "--as", worker, "claim", "--review", "other")
				if len(obj(d.ok("status")["claims"])) != 0 {
					t.Fatal("partial move claim")
				}
				d.ok("--as", worker, "claim", "--review", src, "other")
				d.expect(coordination, "--as", worker, "checkpoint", "other", "--preview")
				d.apply("--as", worker, "checkpoint", src, "other", "-m", "retained ownership")
				if d.get("other") != "moved after reclaim\n" {
					t.Fatal("lost moved draft")
				}
				d.assertGen(1)
			})
		}
	}
}

func TestObservationDuringCheckpointSelection(t *testing.T) {
	for _, phase := range []string{"history-pinned", "history-before-transaction"} {
		for _, matching := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-matching-%t", phase, matching), func(t *testing.T) {
				d := newLab(t, policy)
				d.init()
				d.start("W1", 1)
				d.start("W2", 2)
				d.ok("--as", "W1", "claim", "auth")
				d.put("auth", "observed while building\n")
				d.ok("--as", "W2", "claim", "other")
				text := "independent change\n"
				if matching {
					text = d.get("auth")
				}
				d.put("other", text)
				plan := d.ok("--as", "W2", "checkpoint", "other", "--preview")["plan"].(string)
				ch := make(chan response, 1)
				go func() {
					ch <- d.invoke([]string{"ATC_TEST_PAUSE=" + phase}, "--as", "W2", "checkpoint", "other", "-m", "candidate", "--apply", plan)
				}()
				waitFile(t, filepath.Join(d.base, "paused-"+phase))
				d.ok("--as", "W1", "read", "auth")
				if err := os.Remove(filepath.Join(d.root, "auth")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(d.base, "resume-"+phase), nil, 0600); err != nil {
					t.Fatal(err)
				}
				r := <-ch
				if matching {
					if r.err != nil || r.code != coordination {
						t.Fatalf("late observation lost: %v %s", r.err, r.output)
					}
					d.assertGen(0)
					if d.ok("status")["pending"] != "" {
						t.Fatal("stale selection still pending")
					}
				} else {
					if r.err != nil || r.code != 0 {
						t.Fatalf("unrelated read blocked checkpoint: %v %s", r.err, r.output)
					}
					d.assertGen(1)
				}
				if d.get("other") != text {
					t.Fatal("candidate bytes changed")
				}
			})
		}
	}
}

func TestReconcileRetiresResolvedOriginsOnly(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	d.start("W2", 2)
	d.start("W3", 3)
	d.ok("--as", "W1", "claim", "marker")
	d.put("marker", "")
	d.ok("--as", "W1", "release")
	d.ok("--as", "W1", "claim", "marker")
	if err := os.Remove(filepath.Join(d.root, "marker")); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "W1", "release")
	d.ok("--as", "W3", "claim", "other")
	d.put("other", "unrelated draft\n")
	d.ok("--as", "W3", "release")
	d.ok("--as", "W2", "claim", "unrelated")
	d.put("unrelated", "")
	fail := d.expect(coordination, "--as", "W2", "checkpoint", "--preview")
	if !strings.Contains(encode(fail), "retire_draft_origins") || !strings.Contains(encode(fail), "task 1") {
		t.Fatal(fail)
	}
	d.ok("--as", "W2", "release")
	// A matching unresolved draft must not be allowed to launder a move.
	preview := d.ok("reconcile", "--preview")
	if obj(obj(preview["review"])["reconcile"])["retire_draft_origins"] != nil {
		t.Fatal(preview)
	}
	d.ok("reconcile", "--apply", preview["plan"].(string))
	d.ok("--as", "W2", "claim", "unrelated")
	d.expect(coordination, "--as", "W2", "checkpoint", "--preview")
	if err := os.Remove(filepath.Join(d.root, "unrelated")); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "W2", "release")
	preview = d.ok("reconcile", "--preview")
	retired := obj(obj(obj(preview["review"])["reconcile"])["retire_draft_origins"])
	if retired["marker"] == nil || retired["unrelated"] == nil || retired["other"] != nil {
		t.Fatal(preview)
	}
	d.ok("reconcile", "--apply", preview["plan"].(string))
	d.commit("W2", "unrelated", "")
	if d.get("other") != "unrelated draft\n" || obj(d.ok("status")["drafts"])["other"] == nil {
		t.Fatal("lost independent work")
	}
}

func TestLateClaimCannotAuthorizeEarlierMove(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W1", 1)
	d.start("W2", 2)
	d.ok("--as", "W1", "claim", "source")
	d.put("source", "task one\n")
	d.ok("--as", "W1", "release")
	d.ok("--as", "W1", "claim", "source")
	d.ok("--as", "W2", "claim", "other")
	if err := os.Rename(filepath.Join(d.root, "source"), filepath.Join(d.root, "other")); err != nil {
		t.Fatal(err)
	}
	d.ok("--as", "W1", "release")
	d.expect(coordination, "--as", "W2", "checkpoint", "other", "--preview")
	d.ok("--as", "W2", "claim", "source")
	d.put("source", "replacement\n")
	d.ok("--as", "W2", "read", "source")
	for _, paths := range [][]string{{"source", "other"}, nil} {
		r := d.expect(coordination, append([]string{"--as", "W2", "checkpoint", "--preview"}, paths...)...)
		if !strings.Contains(encode(r), "task 1") {
			t.Fatal(r)
		}
	}
	d.assertGen(0)
}

func TestOwnedMoveWithUnchangedDraftSource(t *testing.T) {
	for _, source := range []string{"new", "auth"} {
		for _, dest := range []string{"target", "other"} {
			t.Run(source+"-"+dest, func(t *testing.T) {
				d := newLab(t, policy)
				d.init()
				d.start("W1", 1)
				d.ok("--as", "W1", "claim", source)
				d.put(source, "draft to move\n")
				d.ok("--as", "W1", "release")
				d.ok("--as", "W1", "claim", source, dest)
				if err := os.Rename(filepath.Join(d.root, source), filepath.Join(d.root, dest)); err != nil {
					t.Fatal(err)
				}
				if source == "auth" {
					d.put(source, "old\n")
				}
				d.expect(coordination, "--as", "W1", "checkpoint", dest, "--preview")
				args := []string{"--as", "W1", "checkpoint", source, dest}
				preview := d.ok(append(args, "--preview")...)
				review := obj(preview["review"])
				if fmt.Sprint(review["paths"]) != "["+dest+"]" || obj(review["move_sources"])[source] == nil ||
					len(obj(review["leases"])) != 2 || len(obj(review["proposed"])) != 1 {
					t.Fatal(review)
				}
				auto := d.ok("--as", "W1", "checkpoint", "--preview")
				if auto["plan"] != preview["plan"] {
					t.Fatal("default selection dropped the reviewed move source")
				}
				m := d.ok(append(args, "--apply", preview["plan"].(string), "-m", "move")...)
				if len(list(m["released"])) != 2 || len(list(m["remaining_claims"])) != 0 {
					t.Fatal(m)
				}
				cp := obj(d.ok("show", "1.1")["checkpoint"])
				if fmt.Sprint(cp["paths"]) != "["+dest+"]" {
					t.Fatal(cp)
				}
				d.assertGen(1)
			})
		}
	}
}

func TestOwnedMoveSourceChangePreventsRecovery(t *testing.T) {
	for _, crash := range []bool{false, true} {
		d := newLab(t, policy)
		d.init()
		d.start("W1", 1)
		d.ok("--as", "W1", "claim", "new")
		d.put("new", "uncommitted\n")
		d.ok("--as", "W1", "release")
		d.ok("--as", "W1", "claim", "new", "other")
		if err := os.Rename(filepath.Join(d.root, "new"), filepath.Join(d.root, "other")); err != nil {
			t.Fatal(err)
		}
		q := d.invoke(nil, "--as", "W1", "checkpoint", "new", "other", "--preview")
		if q.err != nil || q.code != 0 {
			t.Fatalf("valid owned move preview failed: %s", q.output)
		}
		args := []string{"--as", "W1", "checkpoint", "new", "other", "-m", "both", "--apply", savePreview(t, q.output)}
		if crash {
			d.crash("history-pinned", args...)
		}
		d.put("new", "changed after approval\n")
		if crash {
			res := d.apply("recover")
			if res["aborted"] == nil {
				t.Fatal(res)
			}
		} else {
			d.expect(coordination, args...)
		}
		d.assertGen(0)
		if d.get("other") != "uncommitted\n" || d.get("new") != "changed after approval\n" {
			t.Fatal("lost live bytes")
		}
	}
}

func TestReplacedSourceCannotHideMove(t *testing.T) {
	for _, origin := range []string{"commit", "draft", "human"} {
		for _, dest := range []string{"added", "other"} {
			t.Run(origin+"-"+dest, func(t *testing.T) {
				d := newLab(t, policy)
				const moved = "private source bytes\n"
				src := "auth"
				if origin == "human" {
					src = "untracked"
					d.put(src, moved)
				}
				d.init()
				d.start("W1", 1)
				gen := 0
				switch origin {
				case "commit":
					d.commit("W1", src, moved)
					gen = 1
				case "draft":
					d.ok("--as", "W1", "claim", src)
					d.put(src, moved)
					d.ok("--as", "W1", "release")
				}
				d.start("W2", 2)
				d.ok("--as", "W2", "claim", dest)
				if err := os.Rename(filepath.Join(d.root, src), filepath.Join(d.root, dest)); err != nil {
					t.Fatal(err)
				}
				d.put(src, "unrelated replacement\n")
				m := d.expect(coordination, "--as", "W2", "checkpoint", dest, "--preview")
				if !strings.Contains(encode(m), "rename") {
					t.Fatal(m)
				}
				d.expect(coordination, "--as", "W2", "checkpoint", dest, "-m", "not mine")
				d.assertGen(gen)
				if d.get(src) != "unrelated replacement\n" || d.get(dest) != moved {
					t.Fatal("the rejected move changed live bytes")
				}
			})
		}
	}
}

func TestReplacedSourceRequiresBothHalves(t *testing.T) {
	for _, dest := range []string{"new", "other"} {
		t.Run(dest, func(t *testing.T) {
			d := newLab(t, policy)
			d.init()
			d.start("W", 1)
			d.ok("--as", "W", "claim", "auth", dest)
			d.put(dest, d.get("auth"))
			d.put("auth", "different content\n")
			for _, half := range []string{"auth", dest} {
				d.expect(coordination, "--as", "W", "checkpoint", half, "--preview")
			}
			d.apply("--as", "W", "checkpoint", "auth", dest, "-m", "reviewed all of it")
			d.assertGen(1)
		})
	}
}

func TestReclaimedDraftCannotMoveToAnotherTask(t *testing.T) {
	for _, src := range []string{"auth", "created"} {
		for _, stage := range []string{"active", "released", "stopped"} {
			t.Run(src+"-"+stage, func(t *testing.T) {
				d := newLab(t, policy)
				d.init()
				d.start("W1", 1)
				d.ok("--as", "W1", "claim", src)
				d.put(src, "working draft\n")
				d.ok("--as", "W1", "release")
				d.ok("--as", "W1", "claim", src)
				d.start("W2", 2)
				d.ok("--as", "W2", "claim", "other")
				if err := os.Rename(filepath.Join(d.root, src), filepath.Join(d.root, "other")); err != nil {
					t.Fatal(err)
				}
				switch stage {
				case "released":
					d.ok("--as", "W1", "release")
				case "stopped":
					d.ok("--as", "W1", "stop")
				}
				m := d.expect(coordination, "--as", "W2", "checkpoint", "other", "--preview")
				if !strings.Contains(encode(m), "rename") {
					t.Fatal(m)
				}
				d.assertGen(0)
				if d.get("other") != "working draft\n" {
					t.Fatal("missing draft content")
				}
			})
		}
	}
}

func TestRecreatedSourceAfterApproval(t *testing.T) {
	for _, crash := range []bool{false, true} {
		d := newLab(t, policy)
		d.init()
		d.start("W1", 1)
		d.commit("W1", "auth", "owned\n")
		d.start("W2", 2)
		d.ok("--as", "W2", "claim", "new")
		d.put("new", d.get("auth"))
		preview := d.ok("--as", "W2", "checkpoint", "new", "--preview")
		args := []string{"--as", "W2", "checkpoint", "new", "-m", "copy", "--apply", preview["plan"].(string)}
		if crash {
			d.crash("history-pinned", args...)
		}
		d.put("auth", "changed\n")
		if crash {
			m := d.ok("recover", "--preview")
			if !strings.Contains(encode(m["review"]), "rename") {
				t.Fatal(m)
			}
			if r := d.ok("recover", "--apply", m["plan"].(string)); r["aborted"] == nil {
				t.Fatal(r)
			}
		} else {
			d.expect(coordination, args...)
		}
		d.assertGen(1)
	}
}
