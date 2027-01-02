package gitstore

import (
	"encoding/hex"
	"errors"
	"os"
)

// FitsOrdinaryFile reports whether these bytes could have been captured
// as an ordinary source before a move to an LFS path.
func (o LFSObject) FitsOrdinaryFile() bool {
	return o.Size <= maxFile
}

// PointerMoveOID verifies an LFS payload while deriving its ordinary Git
// blob ID. This lets a pointer-only destination match an ordinary source
// without hydrating the worktree or populating either cache.
func (r *Repo) PointerMoveOID(o LFSObject) (string, error) {
	h, err := objectHash(r.Format, "blob", o.Size)
	if err != nil {
		return "", err
	}
	err = r.WriteLFS(o, h)
	if errors.Is(err, os.ErrNotExist) {
		h, err = objectHash(r.Format, "blob", o.Size)
		if err != nil {
			return "", err
		}
		err = r.streamOrdinaryPayload(o, h)
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
