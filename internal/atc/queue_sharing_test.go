package atc

import "testing"

func TestTaskExecutionKeyKeepsPinnedContext(t *testing.T) {
	in := Input{Task: 1, Selector: "task", Generation: 12, Base: "base", Commit: "tip", Tree: "tree", Members: map[int]string{1: "tip", 2: "parent"}}
	in.Recipe.Digest = "runtime"
	key := in.executionKey()
	in.Generation++
	if key != in.executionKey() || in.Generation != 13 {
		t.Fatal("unrelated generation changed task key or rewrote the record")
	}
	for _, change := range []func(*Input){
		func(i *Input) { i.Task = 3 },
		func(i *Input) { i.Selector = "checkpoint" },
		func(i *Input) { i.Base = "other" },
		func(i *Input) { i.Commit = "new" },
		func(i *Input) { i.Tree = "other" },
		func(i *Input) { i.Members = map[int]string{1: "tip", 2: "new"} },
		func(i *Input) { i.Recipe.Digest = "env" },
		func(i *Input) { i.Final = true },
	} {
		changed := in
		change(&changed)
		if changed.executionKey() == key {
			t.Fatal("different execution inputs were joined", changed)
		}
	}
}

func TestPendingTaskJobSurvivesUnrelatedGeneration(t *testing.T) {
	d := newLab(t, "")
	d.barrier()
	d.init()
	d.start("A", 1)
	d.start("B", 2)
	d.commit("A", "auth", "first\n")
	request := func(w string, args ...string) map[string]any {
		t.Helper()
		m := d.ok(append([]string{"--as", w, "check", "pause"}, args...)...)
		return obj(list(m["requests"])[0])
	}
	first := request("A", "--task", "1")
	d.paused()
	defer d.unblock()
	workspace := request("A", "--workspace")
	d.commit("B", "other", "unrelated\n")
	second := request("B", "--task", "1")
	next := request("B", "--workspace")
	if first["job"] != second["job"] || first["id"] == second["id"] {
		t.Errorf("same pinned task and recipe were scheduled twice: %v %v", first, second)
	}
	if workspace["job"] == next["job"] {
		t.Fatal("two different integrations were joined")
	}
	d.unblock()
	for i, item := range []map[string]any{first, second, workspace, next} {
		r := d.ok("wait", encode(item["id"]))
		reply := obj(list(r["requests"])[0])
		rec := receiptOf(r)
		if rec["worker"] != item["worker"] || rec["request"] != item["id"] || reply["applicable"] != (i != 2) {
			t.Fatalf("incorrect requester or freshness for %d: %v", i, reply)
		}
	}
	newer := request("B", "--task", "1")
	if newer["job"] == first["job"] {
		t.Fatal("finished execution reused")
	}
	d.ok("wait", encode(newer["id"]))
}
