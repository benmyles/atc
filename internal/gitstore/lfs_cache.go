package gitstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// A pin names an immutable tree. Save its derived media list once, so a
// board refresh doesn't need to enumerate every path at every historical
// tip. The digest binds the format, the complete commit ID and the list.
// Never cache a positive integrity result for a payload.
const mediaListLimit = 8 << 20

func (r *Repo) mediaListPath(rev string) string {
	return filepath.Join(r.Store, "atc-lfs-index", rev)
}

func mediaListDigest(rev string, data []byte) []byte {
	h := sha256.New()
	io.WriteString(h, "atc-lfs-index-v1\x00"+rev+"\x00")
	h.Write(data)
	return h.Sum(nil)
}

// This is optional, bounded and rebuildable. Only Pin can write here.
// A crash, disk pressure or an older installation just costs a tree read.
func (r *Repo) cacheMediaList(rev string, objects map[string]LFSObject) {
	data, err := json.Marshal(objects)
	if err != nil || len(data) > mediaListLimit {
		return
	}
	name := r.mediaListPath(rev)
	dir := filepath.Dir(name)
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return
	}
	tmp, err := os.CreateTemp(dir, ".list-")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(mediaListDigest(rev, data), data...))
	if tmp.Close() != nil || err != nil {
		return
	}
	_ = unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, name, unix.RENAME_NOREPLACE)
}

func (r *Repo) cachedMediaList(rev string) (map[string]LFSObject, bool) {
	name := r.mediaListPath(rev)
	fd, err := unix.Openat2(unix.AT_FDCWD, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	info, err := fileStat(f)
	if err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Size <= sha256.Size || info.Size > mediaListLimit+sha256.Size {
		return nil, false
	}
	raw := make([]byte, info.Size)
	if _, err = io.ReadFull(f, raw); err != nil {
		return nil, false
	}
	data := raw[sha256.Size:]
	if !bytes.Equal(raw[:sha256.Size], mediaListDigest(rev, data)) {
		return nil, false
	}
	var objects map[string]LFSObject
	if json.Unmarshal(data, &objects) != nil {
		return nil, false
	}
	return objects, true
}
