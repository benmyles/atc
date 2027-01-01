package runner

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Slot metadata lives outside the working directory. The durable busy mark
// precedes *every* Git or project write. A lost coordinator can leave files
// mid-update, so a future runner uses a fresh path, never the previous slot.
type slot struct {
	Number    int                     `json:"number"`
	Identity  string                  `json:"identity"`
	HomeID    string                  `json:"home_id"`
	Phase     string                  `json:"phase"`
	Writer    string                  `json:"writer,omitempty"`
	Metadata  string                  `json:"metadata,omitempty"`
	Revision  string                  `json:"revision,omitempty"`
	Installed map[string]installation `json:"installed,omitempty"`
	CacheKey  string                  `json:"cache_key,omitempty"`
}

type installation struct {
	Key     string `json:"key"`
	Outputs string `json:"outputs"`
}

// ErrSlotWriter identifies conflicting recovery metadata. No slot with
// an unresolved writer can be safe for reuse or cleanup.
var ErrSlotWriter = errors.New("inconsistent verification writer record")

type pool struct {
	Version        int     `json:"version"`
	Identity       string  `json:"identity"`
	Slots          []*slot `json:"slots"`
	root, registry string
	guard          *os.File
}

func dirID(path string) (string, error) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BASIC_STATS|unix.STATX_BTIME, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		return "", fmt.Errorf("unsafe or unowned runner directory %q", path)
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", st.Dev_major, st.Dev_minor, st.Ino, st.Btime.Sec, st.Btime.Nsec), nil
}

func validateState(state string) error {
	abs, err := filepath.EvalSymlinks(state)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(state) || state != abs {
		return errors.New("runner requires a canonical absolute state directory")
	}
	_, err = dirID(state)
	return err
}

func openPool(state string, create bool) (*pool, error) {
	if err := validateState(state); err != nil {
		return nil, err
	}
	p := &pool{root: filepath.Join(state, "verification"), registry: filepath.Join(state, "verification.json")}
	guard, err := os.OpenFile(filepath.Join(state, "verification.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			guard.Close()
		}
	}()
	if err := unix.Flock(int(guard.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, fmt.Errorf("verification runner or its supervisor is active: %w", err)
	}
	p.guard = guard
	info, err := guard.Stat()
	if err != nil {
		return nil, err
	}
	st := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("unsafe verification lock")
	}
	var stopped string
	if info.Size() != 0 {
		if info.Size() != 32 {
			return nil, errors.New("invalid verification lock record")
		}
		var token [32]byte
		if _, err := guard.ReadAt(token[:], 0); err != nil {
			return nil, err
		}
		stopped = string(token[:])
		if _, err := hex.DecodeString(stopped); err != nil {
			return nil, errors.New("invalid verification lock record")
		}
	}
	data, err := readSmall(p.registry, 8<<20)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			if _, e := os.Lstat(p.root); !errors.Is(e, os.ErrNotExist) {
				return nil, errors.New("verification directory has no ownership record")
			}
			ok = true
			return p, nil
		}
		if err := os.Mkdir(p.root, 0700); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return nil, err
			}
			// Recover a crash between mkdir and storing its identity only
			// when the directory is empty.
			if _, e := dirID(p.root); e != nil {
				return nil, e
			}
			entries, e := os.ReadDir(p.root)
			if e != nil || len(entries) != 0 {
				return nil, errors.New("verification directory has no ownership record")
			}
		}
		p.Version = 1
		p.Identity, err = dirID(p.root)
		if err != nil {
			return nil, err
		}
		if err := p.save(); err != nil {
			return nil, err
		}
	} else {
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, p); err != nil {
			return nil, fmt.Errorf("invalid verification registry: %w", err)
		}
		id, err := dirID(p.root)
		if err != nil || p.Version != 1 || p.Identity != id {
			return nil, errors.New("verification directory replaced or registry version incompatible")
		}
		for i, s := range p.Slots {
			if s == nil || s.Number <= 0 || i > 0 && s.Number <= p.Slots[i-1].Number {
				return nil, errors.New("invalid verification slot registry")
			}
			switch s.Phase {
			case "idle", "quarantine", "deleting":
				if s.Writer != "" {
					return nil, fmt.Errorf("%w for slot %d. Preserve the verification directory and registry for review", ErrSlotWriter, s.Number)
				}
			case "busy":
				// Only the corresponding supervisor can confirm that it
				// reaped every writer. Never reuse an interrupted checkout,
				// even when it is now safe to clean explicitly.
				if stopped != "" && s.Writer == stopped {
					s.Phase = "quarantine"
					s.Writer = ""
				}
			default:
				return nil, errors.New("unrecognized runner recovery phase")
			}
		}
	}
	if err := noMounts(p.root); err != nil {
		return nil, err
	}
	ok = true
	return p, nil
}

// A bind mount can be on the same device as the slot. Never traverse one
// when cleaning a private checkout or its build outputs.
func noMounts(root string) error {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return fmt.Errorf("inspect verification mounts: %w", err)
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 4 && within(unescape.Replace(fields[4]), root) {
			return fmt.Errorf("mounted filesystem in verification area %q", root)
		}
	}
	return nil
}

func (p *pool) save() error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		return errors.New("verification registry full, clean inactive slots")
	}
	parent := filepath.Dir(p.registry)
	f, err := os.CreateTemp(parent, ".verification-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), p.registry); err != nil {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (p *pool) paths(s *slot) (string, string) {
	name := filepath.Join(p.root, strconv.Itoa(s.Number))
	return name, name + ".home"
}

func (p *pool) check(s *slot) error {
	repo, home := p.paths(s)
	for path, expect := range map[string]string{p.root: p.Identity, repo: s.Identity, home: s.HomeID} {
		id, err := dirID(path)
		if err != nil || id != expect {
			return fmt.Errorf("refusing replaced or unowned runner directory %q", path)
		}
	}
	return nil
}

func (p *pool) next() (*slot, error) {
	n := 1
	if len(p.Slots) > 0 {
		prev := p.Slots[len(p.Slots)-1]
		n = prev.Number + 1
		if prev.Phase == "idle" {
			if err := p.check(prev); err != nil {
				return nil, err
			}
			repo, _ := p.paths(prev)
			if stamp, err := metadata(repo); err == nil && stamp == prev.Metadata {
				prev.Phase = "busy"
				prev.Writer = ""
				return prev, p.save()
			}
			prev.Phase = "quarantine"
		}
	}
	// Skip any unregistered orphan left by interrupted allocation.
	for n > 0 {
		s := &slot{Number: n, Phase: "busy"}
		repo, home := p.paths(s)
		n++
		// A checkout and its private home form one allocation. Either
		// name may survive independently of the registry. Leave both
		// untouched if an unregistered home already occupies this slot.
		if _, err := os.Lstat(home); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err := os.Mkdir(repo, 0700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return nil, err
		}
		if err := os.Mkdir(home, 0700); err != nil {
			if errors.Is(err, os.ErrExist) {
				// Someone created the home after preflight. We cannot
				// prove ownership of the pair, so leave it for inspection.
				continue
			}
			return nil, err
		}
		var err error
		if s.Identity, err = dirID(repo); err != nil {
			return nil, err
		}
		if s.HomeID, err = dirID(home); err != nil {
			return nil, err
		}
		p.Slots = append(p.Slots, s)
		return s, p.save()
	}
	return nil, errors.New("runner slot ID exhausted")
}

// InterruptedSlots records a completed cleanup that retained slots
// without evidence that every writer stopped.
type InterruptedSlots struct {
	Cleaned int
	Slots   []int
}

func (e *InterruptedSlots) Error() string {
	return fmt.Sprintf("verification slots %v remain quarantined. Inspect the interrupted writers and preserve these slots until shutdown is confirmed", e.Slots)
}

// Cleanup never removes an unregistered path or follows a replacement.
// The flock is held by both coordinator and command supervisor. A busy
// record after lock acquisition may still have had an interrupted writer,
// so preserve it as a quarantine rather than guessing.
func Cleanup(state string) error {
	p, err := openPool(state, false)
	if err != nil {
		return err
	}
	defer p.guard.Close()
	if len(p.Slots) == 0 {
		return nil
	}
	for _, s := range p.Slots {
		if s.Phase != "deleting" {
			if err := p.check(s); err != nil {
				return err
			}
		}
	}
	root, err := os.OpenRoot(p.root)
	if err != nil {
		return err
	}
	defer root.Close()
	var kept []*slot
	for _, s := range p.Slots {
		if s.Phase == "busy" {
			kept = append(kept, s)
			continue
		}
		s.Phase = "deleting"
	}
	if err := p.save(); err != nil {
		return err
	}
	for _, s := range p.Slots {
		if s.Phase != "deleting" {
			continue
		}
		repo, home := p.paths(s)
		for path, expect := range map[string]string{repo: s.Identity, home: s.HomeID} {
			id, err := dirID(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || id != expect {
				return fmt.Errorf("runner cleanup refused %q", path)
			}
			if err := removeScratch(root, filepath.Base(path)); err != nil {
				return err
			}
		}
	}
	removed := len(p.Slots) - len(kept)
	p.Slots = kept
	if err := p.save(); err != nil {
		return err
	}
	if len(kept) > 0 {
		out := &InterruptedSlots{Cleaned: removed}
		for _, s := range kept {
			out.Slots = append(out.Slots, s.Number)
		}
		return out
	}
	return nil
}
