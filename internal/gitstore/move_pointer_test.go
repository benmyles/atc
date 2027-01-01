package gitstore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPointerMoveOIDVerifiesSource(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			f := newFixture(t, format)
			f.init()
			const data = "ordinary bytes"
			o := payload(data)
			f.write("ordinary", data)
			expected := f.capture("ordinary").OID
			root, err := f.repo.LFSStorage()
			must(t, err)
			local, private := o.path(root), o.path(f.repo.media())
			must(t, os.MkdirAll(filepath.Dir(local), 0700))
			must(t, os.WriteFile(local, []byte(data), 0600))
			if got, err := f.repo.PointerMoveOID(o); err != nil || got != expected {
				t.Fatalf("ordinary ID from local payload = %q, %v", got, err)
			}
			if _, err := os.Stat(private); !os.IsNotExist(err) {
				t.Fatal("ownership check populated private cache")
			}
			must(t, os.MkdirAll(filepath.Dir(private), 0700))
			must(t, os.WriteFile(private, []byte("damaged! bytes"), 0600))
			if got, err := f.repo.PointerMoveOID(o); err == nil || got != "" {
				t.Fatal("ordinary cache masked damaged private payload")
			}
			must(t, os.WriteFile(private, []byte(data), 0600))
			must(t, os.Remove(local))
			if got, err := f.repo.PointerMoveOID(o); err != nil || got != expected {
				t.Fatalf("ordinary ID from retained payload = %q, %v", got, err)
			}
		})
	}
}
