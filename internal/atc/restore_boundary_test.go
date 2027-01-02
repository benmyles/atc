package atc

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestorePreviewRefusesSeparateBindMounts(t *testing.T) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bubblewrap unavailable")
	}
	d := newLab(t, policy)
	d.init()
	d.start("A", 1)
	const path = "port/asset"
	d.commit("A", path, "one\n")
	d.commit("A", path, "two\n")
	plan := d.ok("restore", "1.1", "--preview")["plan"].(string)
	for _, mount := range []string{d.state, filepath.Join(d.root, "port"), filepath.Join(d.root, path)} {
		run := func(args ...string) *exec.Cmd {
			flags := []string{"--die-with-parent", "--unshare-user", "--ro-bind", "/", "/", "--dev", "/dev", "--bind", d.base, d.base, "--bind", mount, mount, "--"}
			cmd := exec.Command(bwrap, append(flags, args...)...)
			cmd.Dir, cmd.Env = d.root, d.env
			return cmd
		}
		if err := run("true").Run(); err != nil {
			t.Skipf("unprivileged bind mounts unavailable: %v", err)
		}
		for _, action := range [][]string{{"--preview"}, {"--apply", plan}} {
			cmd := run(append([]string{d.bin, "--json", "restore", "1.1"}, action...)...)
			out, err := cmd.Output()
			var result M
			if err == nil || cmd.ProcessState.ExitCode() != coordination || json.Unmarshal(out, &result) != nil {
				t.Fatalf("expected early mount refusal for %q %q: %v %s", mount, action[0], err, out)
			}
			historyHint(t, result, path, "one mount", "bind mount", "ATC_STATE_DIR")
		}
	}
	if _, err := os.Stat(filepath.Join(d.state, "restore")); !os.IsNotExist(err) || d.get(path) != "two\n" || d.ok("status")["pending"] != "" {
		t.Fatal("mount refusal left a journal, reservation or live change")
	}
	d.assertGen(2)
	d.ok("restore", "1.1", "--apply", plan)
	d.assertGen(3)
}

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
