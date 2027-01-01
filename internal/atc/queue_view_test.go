package atc

import (
	"cmp"
	"database/sql"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"testing"

	"github.com/benmyles/atc/internal/runner"
)

// Independently sort a mixed backlog. Active jobs can all be older than
// the displayed page. A later historical or export check can share the
// same task and profile as the newest ordinary check.
func TestBoardSelectionMatchesFullHistory(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	type group struct {
		task    int
		profile string
		final   bool
	}
	newest := map[group]int64{}
	type source struct {
		task        int
		tip, policy string
	}
	unresolved := map[source]map[string]int64{}
	ranks := map[string]int{"running": 0, "canceling": 0, "queued": 1, "finished": 2, "canceled": 2}
	rank := map[int64]int{}
	var order []int64
	rng := rand.New(rand.NewSource(9091))
	for id := int64(1); id <= 700; id++ {
		status := "finished"
		if id <= 13 || id > 150 && id < 176 {
			status = []string{"queued", "running", "canceling", "canceled"}[rng.Intn(4)]
		} else if rng.Intn(4) == 0 {
			status = "canceled"
		}
		rank[id] = ranks[status]
		order = append(order, id)
		kind := []string{"task", "task", "workspace", "export", "checkpoint"}[rng.Intn(5)]
		task := rng.Intn(11) + 1
		if kind == "workspace" {
			task = 0
		}
		profile := []string{"all", "quick.lint", "build"}[rng.Intn(3)]
		final := (kind == "workspace" || kind == "export") && rng.Intn(2) == 0
		origin := source{task, fmt.Sprint(id % 3), fmt.Sprint(id % 5)}
		in := Input{Task: task, Selector: kind, Final: final, Recipe: runner.Recipe{Profile: profile, ConfigDigest: origin.policy}, Commit: origin.tip}
		var result, receipt any
		if status == "finished" {
			rec := Receipt{Job: id, Input: in, Attempt: 1, Started: 2, Finished: 3, Result: runner.Result{Outcome: "passed", Valid: true}}
			if rng.Intn(3) == 0 {
				rec.Result.Outcome = "failed"
				rec.Result.ExitCode = 1
			}
			rec.Result.Valid = rng.Intn(5) != 0
			if kind == "task" {
				if unresolved[origin] == nil {
					unresolved[origin] = map[string]int64{}
				}
				if rec.passed() {
					delete(unresolved[origin], profile)
				} else {
					unresolved[origin][profile] = id
				}
			}
			result = encode(rec)
			rec.Request, rec.Submitted, rec.Worker, rec.QueueMS = id, 1, "W", 1
			receipt = encode(rec)
			if kind == "task" || kind == "workspace" {
				newest[group{task, profile, final}] = id
			}
		}
		if _, err = db.Exec("INSERT INTO jobs(id,key,input,status,submitted,priority,attempts,started,finished,result) VALUES(?,'sample',?,?,1,0,1,2,3,?)", id, encode(in), status, result); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO requests(id,job,worker,submitted,receipt) VALUES(?,?,'W',1,?)", id, id, receipt); err != nil {
			t.Fatal(err)
		}
	}
	slices.SortFunc(order, func(a, b int64) int {
		if diff := cmp.Compare(rank[a], rank[b]); diff != 0 {
			return diff
		}
		return cmp.Compare(b, a)
	})
	for _, n := range []int{1, 2, 12, 31, 77, 350, 700, 1000} {
		page, err := jobsView(db, n, "W", jobsByStatus)
		if err != nil {
			t.Fatal(err)
		}
		got := []int64{}
		for _, row := range page {
			got = append(got, row["id"].(int64))
		}
		if !slices.Equal(got, order[:min(n, len(order))]) {
			t.Fatalf("priority order differs at limit %d", n)
		}
	}
	results, err := latest(db)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, r := range results {
		ids = append(ids, r.Job)
	}
	want := slices.Sorted(maps.Values(newest))
	slices.Reverse(want)
	if !slices.Equal(ids, want) {
		t.Errorf("got %v, want %v", ids, want)
	}
	for origin, profiles := range unresolved {
		var want int64
		for _, id := range profiles {
			want = max(want, id)
		}
		last, err := latestFailure(db, &Task{ID: origin.task, Tip: origin.tip}, origin.policy)
		if err != nil || (last == nil) != (want == 0) || last != nil && last.Job != want {
			t.Errorf("handoff %v got %v %v want %d", origin, last, err, want)
		}
	}
}
