package atc

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestLiveDiffSurvivesPrunedBase(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	original := d.get("auth")
	d.commit("W", "auth", "private task\n")
	d.put("auth", original)
	base := d.git("rev-parse", "HEAD")
	d.git("switch", "-q", "--orphan", "replacement")
	d.put("auth", "different content\n")
	d.put("new", "new branch\n")
	d.git("add", "--", "auth", "new")
	d.git("commit", "-qm", "independent root")
	expected := d.ok("diff", "--stat")["stat"]
	if len(list(obj(expected)["files"])) < 3 {
		t.Fatal("need added, deleted and changed paths", expected)
	}
	d.git("branch", "--delete", "--force", "main")
	d.git("reflog", "expire", "--expire=now", "--all")
	d.git("gc", "--prune=now", "--quiet")
	assertAbsent := func() {
		t.Helper()
		cmd := exec.Command("git", "cat-file", "-e", base)
		cmd.Dir, cmd.Env = d.root, d.env
		if err := cmd.Run(); err == nil {
			t.Fatal("old base still reachable from live object database")
		}
	}
	assertAbsent()
	before, refs := d.get(".git/index"), d.git("show-ref")
	after := d.ok("diff", "--stat")
	state := d.ok("status")
	if encode(after["stat"]) != encode(expected) || len(list(state["changes"])) != len(list(obj(expected)["files"])) ||
		!strings.Contains(encode(state["drift"]), "HEAD") {
		t.Errorf("lost changed paths during live collection: %v %v", after, state["changes"])
	}
	d.ok("show", "1.1", "--stat")
	if before != d.get(".git/index") || refs != d.git("show-ref") || d.get("auth") != "different content\n" {
		t.Fatal("private history altered checkout during inspection")
	}
	assertAbsent()
}

func TestLiveDiffTracksAdvancedHead(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.start("W", 1)
	d.commit("W", "other", "private integration\n")
	d.git("switch", "-qc", "elsewhere")
	d.put("auth", "changed on new head\n")
	d.put("added", "new branch only\n")
	d.git("rm", "-q", "--", "remove me")
	d.git("add", "--", "auth", "added")
	d.git("commit", "-qm", "different tree")
	check := func(paths ...string) {
		t.Helper()
		index, refs := d.get(".git/index"), d.git("show-ref")
		explicit := d.ok(append([]string{"diff", "--stat", "--"}, paths...)...)
		if len(list(obj(explicit["stat"])["files"])) != len(paths) {
			t.Fatal("bad explicit selection", explicit)
		}
		all := d.ok("diff", "--stat")
		if encode(all["stat"]) != encode(explicit["stat"]) {
			t.Errorf("unfiltered diff omitted a change after a branch switch: %v, expected %v", all["stat"], explicit["stat"])
		}
		status := d.ok("status")
		var found []string
		for _, change := range list(status["changes"]) {
			found = append(found, obj(change)["path"].(string))
		}
		if !slices.Equal(found, paths) || !strings.Contains(encode(status["drift"]), "HEAD") {
			t.Errorf("board drift=%v, changed %q, expected %q", status["drift"], found, paths)
		}
		if index != d.get(".git/index") || refs != d.git("show-ref") || d.get("other") != "private integration\n" {
			t.Fatal("inspection changed live files, index or refs")
		}
	}
	check("added", "auth", "remove me")
	d.put("human", "staged separately\n")
	d.git("add", "human")
	check("added", "auth", "human", "remove me")
	d.put("auth", "old\n")
	check("added", "human", "remove me")
}

func TestLiveDiffRequiresSupportedDiscovery(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.put("AUTH", "case-distinct bytes\n")
	d.git("config", "core.ignorecase", "true")
	index := d.get(".git/index")
	for _, args := range [][]string{{"diff"}, {"diff", "--stat"}} {
		r := d.invoke(nil, args...)
		if r.err != nil || r.code != coordination || !strings.Contains(string(r.output), "core.ignorecase") || !strings.Contains(string(r.output), "doctor") {
			t.Errorf("unreliable discovery looked complete: %d %v %s", r.code, r.err, r.output)
		}
	}
	if !strings.Contains(d.ok("diff", "AUTH")["diff"].(string), "case-distinct bytes") {
		t.Fatal("lost exact comparison")
	}
	d.git("config", "core.ignorecase", "false")
	if !strings.Contains(d.ok("diff")["diff"].(string), "case-distinct bytes") || index != d.get(".git/index") {
		t.Fatal("failed to resume discovery without refreshing the live index")
	}
}

func TestDoctorDistinguishesSimultaneousCheckoutChanges(t *testing.T) {
	d := newLab(t, policy)
	d.init()
	d.git("switch", "-qc", "topic")
	d.put("human", "staged independently\n")
	d.git("add", "human")
	index := d.get(".git/index")
	d.git("config", "core.ignorecase", "true")
	problems := encode(d.expect(prerequisite, "doctor")["problems"])
	for _, name := range []string{"core.ignorecase", "live HEAD changed", "live index changed"} {
		if strings.Count(problems, name) != 1 {
			t.Errorf("expected one diagnosis for %q in %s", name, problems)
		}
	}
	if index != d.get(".git/index") {
		t.Fatal("doctor changed the index")
	}
}

func TestRawDiscoveryDuringAttributeChanges(t *testing.T) {
	for _, where := range []string{".gitattributes", ".git/info/attributes"} {
		t.Run(where, func(t *testing.T) {
			d := newLab(t, policy)
			d.put("human", "staged\n")
			d.git("add", "human")
			d.init()
			d.start("W", 1)
			d.put(where, "auth text eol=lf\n")
			d.put("auth", "old\r\n")
			index := d.get(".git/index")
			check := func() {
				t.Helper()
				full := d.ok("diff")
				if !strings.Contains(full["diff"].(string), "+old\r\n") || !strings.Contains(encode(d.ok("status")["changes"]), `"path":"auth"`) {
					t.Errorf("normalization hid an exact-byte edit from status or diff: %q", full["diff"])
				}
			}
			if where == ".gitattributes" {
				check()
				d.expect(coordination, "--as", "W", "claim", "auth")
			} else {
				fail := d.invoke(nil, "diff")
				status := d.ok("status")
				if fail.code != coordination || !strings.Contains(encode(status["drift"]), "attribute") {
					t.Errorf("local conversion accepted by diff or board: %d %v", fail.code, status["drift"])
				}
				r := d.invoke(nil, "--as", "W", "claim", "other")
				if r.code != coordination {
					t.Errorf("inconsistent approval while repository overrides are active: %d", r.code)
				}
				d.put(where, "auth -diff\n")
				check()
			}
			if d.get(".git/index") != index || d.get("auth") != "old\r\n" {
				t.Fatal("inspection mutated the index or file")
			}
		})
	}
}
