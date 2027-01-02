// Package restoreio performs user-approved live file replacements on Linux.
// The caller owns the durable intent, checkout-wide history lock, reservations,
// and pinned revisions. Restore only proceeds on matching per-path inputs.
//
// State and changed paths must be on one mount with renameat2 and directory
// fsync. Each file moves atomically. Recovery resumes the group. Moved
// originals remain in the private operation directory even after Finish. An
// editor might still have an old inode open. Never unlink it automatically.
package restoreio

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

// Change records a reviewed live fingerprint and the pinned entry to install.
// The zero entry represents absence. Before.Data is ignored.
type Change struct {
	Path   string
	Before gitstore.Captured
	After  gitstore.Entry
	LFS    *gitstore.LFSObject `json:",omitempty"`
}

type directory struct {
	Dev, Inode, Mount uint64
	Birth             unix.StatxTimestamp
}

const dirFlags = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_RDONLY

func identify(fd int) (directory, error) {
	var st unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BASIC_STATS|unix.STATX_BTIME|unix.STATX_MNT_ID, &st); err != nil {
		return directory{}, err
	}
	if st.Mask&unix.STATX_MNT_ID == 0 {
		return directory{}, errors.New("restore requires mount identifiers")
	}
	return directory{unix.Mkdev(st.Dev_major, st.Dev_minor), st.Ino, st.Mnt_id, st.Btime}, nil
}

func openDir(path string) (int, error) {
	if !filepath.IsAbs(path) || path != filepath.Clean(path) {
		return -1, errors.New("restore requires canonical absolute paths")
	}
	return unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags: dirFlags, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
}

func checkPrivate(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 {
		return errors.New("restore journal must be private and owned by this user")
	}
	return nil
}

func privateChild(parent int, name string, create bool) (int, error) {
	if create {
		if err := unix.Mkdirat(parent, name, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return -1, err
		}
		if err := unix.Fsync(parent); err != nil {
			return -1, err
		}
	}
	fd, err := unix.Openat(parent, name, dirFlags, 0)
	if err != nil {
		return -1, err
	}
	if err = checkPrivate(fd); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

type journal struct {
	fd      int
	id      directory
	repo    *gitstore.Repo
	private gitstore.Repo
	fault   func(string, int) error
}

var operationID = regexp.MustCompile("^[a-zA-Z0-9]{1,128}$")
var errNoJournal = errors.New("restore journal absent")

func openState(r *gitstore.Repo) (int, error) {
	if r == nil || r.Identity == "" {
		return -1, errors.New("invalid restore identity")
	}
	state := filepath.Dir(r.Store)
	if r.Store != filepath.Join(state, "objects.git") {
		return -1, errors.New("expected private ATC object store")
	}
	for _, path := range []string{r.Root, r.GitDir, r.CommonDir} {
		rel, err := filepath.Rel(path, state)
		reverse, revErr := filepath.Rel(state, path)
		if err != nil || revErr != nil || filepath.IsLocal(rel) || filepath.IsLocal(reverse) {
			return -1, errors.New("restore journal must be outside the live checkout and Git metadata")
		}
	}
	fd, err := openDir(state)
	if err != nil {
		return -1, err
	}
	if err = checkPrivate(fd); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func openJournal(r *gitstore.Repo, op string, create bool) (*journal, error) {
	if !operationID.MatchString(op) {
		return nil, errors.New("invalid restore identity")
	}
	fd, err := openState(r)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	parent, err := privateChild(fd, "restore", create)
	if !create && errors.Is(err, unix.ENOENT) {
		return nil, errNoJournal
	}
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	txn, err := privateChild(parent, op, create)
	if !create && errors.Is(err, unix.ENOENT) {
		return nil, errNoJournal
	}
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(txn, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(txn)
		return nil, fmt.Errorf("lock restore journal: %w", err)
	}
	id, err := identify(txn)
	if err != nil {
		unix.Close(txn)
		return nil, err
	}
	private := gitstore.Repo{Root: filepath.Join(filepath.Dir(r.Store), "restore", op), Format: r.Format}
	return &journal{fd: txn, id: id, repo: r, private: private}, nil
}

func (j *journal) close() { unix.Close(j.fd) }

func (j *journal) point(step string, i int) error {
	if j.fault != nil {
		return j.fault(step, i)
	}
	return nil
}

func (j *journal) checkDir() error {
	fd, err := openDir(j.private.Root)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	id, err := identify(fd)
	if err != nil {
		return err
	}
	if id != j.id {
		return errors.New("private restore directory changed")
	}
	return checkPrivate(fd)
}

func create(fd int, prefix string, mode uint32, write func(io.Writer) error) (string, error) {
	var b [16]byte
	rand.Read(b[:])
	name := prefix + hex.EncodeToString(b[:])
	dest, err := unix.Openat(fd, name, unix.O_WRONLY|unix.O_CLOEXEC|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW, mode)
	if err != nil {
		return "", err
	}
	f := os.NewFile(uintptr(dest), name)
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return "", err
	}
	return name, nil
}

// Each record is immutable. An interruption creating a record can leave a
// uniquely named staging file, never a truncated approved record.
func (j *journal) save(name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := create(j.fd, "tmp-", 0600, func(w io.Writer) error { _, err := w.Write(data); return err })
	if err != nil {
		return err
	}
	if err = unix.Renameat2(j.fd, tmp, j.fd, name, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return unix.Fsync(j.fd)
}

// Sync the moved inode as well as the directories. An editor may have
// written through an old handle while we were replacing the live file.
func (j *journal) syncOriginal(name string) error {
	fd, err := unix.Openat(j.fd, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return errors.New("unexpected type or link count on displaced file")
	}
	return unix.Fsync(fd)
}

const recordLimit = 1 << 20

func (j *journal) load(name string, v any) (bool, error) {
	fd, err := unix.Openat(j.fd, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() || st.Size() > recordLimit {
		return false, errors.New("invalid restore record type or size")
	}
	if err = checkPrivate(fd); err != nil {
		return false, err
	}
	data, err := io.ReadAll(io.LimitReader(f, recordLimit+1))
	if err != nil {
		return false, err
	}
	if int64(len(data)) != st.Size() {
		return false, errors.New("restore record changed during read")
	}
	if err = json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("invalid restore record %s: %w", name, err)
	}
	return true, nil
}

type manifest struct {
	Version                     int
	Checkout, Operation, Digest string
	Count                       int
}

func plan(r *gitstore.Repo, op string, changes []Change) (manifest, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, c := range changes {
		if err := enc.Encode(c); err != nil {
			return manifest{}, err
		}
	}
	return manifest{1, r.Identity, op, hex.EncodeToString(h.Sum(nil)), len(changes)}, nil
}
