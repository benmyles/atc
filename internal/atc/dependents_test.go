package atc

import (
	"math/rand"
	"testing"
)

func TestStatusCountsUniqueUnfinishedDependents(t *testing.T) {
	// Independent reachability matrix with arbitrary task numbering,
	// multiple routes and tasks that are already done.
	r := rand.New(rand.NewSource(82071))
	for sample := range 120 {
		n := r.Intn(45) + 2
		s := State{Tasks: map[int]*Task{}}
		reach := make([][]bool, n+1)
		order := r.Perm(n)
		for i, index := range order {
			id := index + 1
			reach[id] = make([]bool, n+1)
			reach[id][id] = true
			task := &Task{ID: id, Done: r.Intn(4) == 0}
			if i > 0 && r.Intn(4) != 0 {
				task.Parent = order[r.Intn(i)] + 1
				reach[id][task.Parent] = true
			}
			for _, p := range order[:i] {
				if r.Intn(6) == 0 {
					task.Needs = append(task.Needs, p+1)
					reach[id][p+1] = true
				}
			}
			s.Tasks[id] = task
		}
		for k := 1; k <= n; k++ {
			for i := 1; i <= n; i++ {
				if reach[i][k] {
					for j := 1; j <= n; j++ {
						reach[i][j] = reach[i][j] || reach[k][j]
					}
				}
			}
		}
		got := s.dependentCounts()
		for j := 1; j <= n; j++ {
			want := 0
			for i := 1; i <= n; i++ {
				if s.depends(i, j) != reach[i][j] {
					t.Fatalf("sample %d, %d -> %d", sample, i, j)
				}
				if i != j && !s.Tasks[i].Done && reach[i][j] {
					want++
				}
			}
			if got[j] != want {
				t.Fatalf("sample %d, task %d unblocks %d, want %d", sample, j, got[j], want)
			}
		}
	}
}

func BenchmarkDependentCountsChain(b *testing.B) {
	const n = 300
	s := State{Tasks: map[int]*Task{}}
	for i := 1; i <= n; i++ {
		s.Tasks[i] = &Task{ID: i, Parent: i - 1}
	}
	b.ReportAllocs()
	for b.Loop() {
		if s.dependentCounts()[1] != n-1 {
			b.Fatal("lost dependency")
		}
	}
}
