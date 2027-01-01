package gitstore

import (
	"errors"
	"testing"
)

// The identical blob can be ordinary pointer-shaped text in one tree and
// represent expanded bytes in another. A restack must preserve its meaning.
func TestReplayPreservesLFSProjection(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.init()
			r := f.repo
			f.write("asset.bin", string(payload("data").pointer()))
			ordinary := f.checkpoint(f.base, "asset.bin")
			f.write("empty.bin", "")
			empty := f.checkpoint(f.base, "empty.bin")
			f.write(".gitattributes", "*.bin filter=lfs -text\n")
			rules := f.checkpoint(f.base, ".gitattributes")
			f.write("asset.bin", "data")
			tracked := f.checkpoint(rules, "asset.bin")

			if _, err := r.Replay(f.base, ordinary, rules, "activate"); !errors.Is(err, ErrConflict) {
				t.Errorf("ordinary text became LFS media: %v", err)
			}
			if _, err := r.Replay(rules, tracked, f.base, "deactivate"); !errors.Is(err, ErrConflict) {
				t.Errorf("LFS media became ordinary text: %v", err)
			}
			if err := r.PreviewComposition(CompositionPreview{
				Base: f.base, Integration: tracked, Tips: []string{rules, ordinary},
				Replace: 1, ReplayFrom: f.base, Parent: rules,
			}); !errors.Is(err, ErrConflict) {
				t.Errorf("preview missed projection change: %v", err)
			}
			// Empty files have one representation in both projections.
			_, err := r.Replay(f.base, empty, rules, "empty")
			must(t, err)
			f.write("other", "new")
			parent := f.checkpoint(rules, "other")
			replayed, err := r.Replay(rules, tracked, parent, "preserve")
			must(t, err)
			must(t, r.Pin(replayed))
			must(t, r.Verify(replayed))
		})
	}
}
