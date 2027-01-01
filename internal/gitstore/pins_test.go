package gitstore

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAuditPins(t *testing.T) {
	f := newFixture(t, "sha1")
	f.init()
	r := f.repo
	create := func(name string) string {
		f.write("auth", name)
		return f.checkpoint(f.base, "auth")
	}
	missingRef := create("missing ref")
	wrongRef := create("wrong ref")
	noCommit := create("missing commit")
	noBlob := create("missing blob")
	blob := f.capture("auth").OID
	healthy := create("unrelated")
	input := []string{healthy, missingRef, wrongRef, noCommit, noBlob, f.base, missingRef}
	original := slices.Clone(input)
	broken, err := r.AuditPins(input)
	must(t, err)
	if len(broken) != 0 {
		t.Fatalf("reported damage before fault injection: %q", broken)
	}
	run(t, r.Store, "update-ref", "-d", pinRef(missingRef))
	run(t, r.Store, "update-ref", pinRef(wrongRef), healthy)
	for _, oid := range []string{noCommit, blob} {
		loose := filepath.Join(r.Store, "objects", oid[:2], oid[2:])
		must(t, os.Rename(loose, loose+".missing"))
	}
	want := []string{wrongRef, noCommit, noBlob, missingRef}
	slices.Sort(want)
	broken, err = r.AuditPins(input)
	must(t, err)
	if !slices.Equal(broken, want) || !slices.Equal(input, original) {
		t.Fatalf("audit returned %q, want %q, mutated input=%t", broken, want, !slices.Equal(input, original))
	}
	must(t, r.Verify(healthy))
	run(t, r.Store, "update-ref", "-d", pinRef(noBlob))
	if err := r.Pin(noBlob); err == nil {
		t.Fatal("retained incomplete graph")
	}
	if _, err := (command{dir: r.Store}).run("rev-parse", "--verify", pinRef(noBlob)); err == nil {
		t.Fatal("failed pin installed a reference")
	}
	if _, err := r.AuditPins([]string{"HEAD"}); err == nil {
		t.Fatal("accepted a mutable reference")
	}
}

// Compare the same retained graph and integrity requirements under both
// query strategies. Git initialization and candidate generation are excluded.
func BenchmarkAuditPins(b *testing.B) {
	f := newFixture(b, "sha1")
	f.init()
	ids := []string{f.base}
	for i := 0; i < 12; i++ {
		f.write("auth", fmt.Sprintf("change %d", i))
		ids = append(ids, f.checkpoint(ids[len(ids)-1], "auth"))
	}
	b.Run("individual", func(b *testing.B) {
		for b.Loop() {
			for _, id := range ids {
				must(b, f.repo.Verify(id))
			}
		}
	})
	b.Run("batched", func(b *testing.B) {
		for b.Loop() {
			broken, err := f.repo.AuditPins(ids)
			must(b, err)
			if len(broken) != 0 {
				b.Fatal("unexpected broken pin")
			}
		}
	})
}
