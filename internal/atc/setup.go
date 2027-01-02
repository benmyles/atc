package atc

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/clients"
	"github.com/benmyles/atc/internal/gitstore"
	"github.com/benmyles/atc/internal/runner"
	"golang.org/x/sys/unix"
)

func discover(cwd string) (*App, error) {
	root, err := filepath.Abs(cwd)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	r, err := gitstore.Discover(root)
	if err != nil {
		return nil, missing("discover checkout: %v", err)
	}
	dir, err := stateDir(r)
	if err != nil {
		return nil, err
	}
	r.Store = filepath.Join(dir, "objects.git")
	return &App{repo: r, dir: dir, cwd: root, worker: "lead"}, nil
}
func (a *App) open() error {
	if err := private(a.dir, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return missing("ATC has not been initialized here; run atc init")
		}
		return err
	}
	return a.sql(false)
}

// Migrations are explicit and transactional. A crash rolls back both the
// schema version and its DDL. Never initialize a missing or foreign database
// as an implicit part of an upgrade.
func (a *App) upgrade() (M, error) {
	if err := private(a.dir, true); err != nil {
		return nil, err
	}
	l, err := a.historyLock()
	if err != nil {
		return nil, err
	}
	defer l.close()
	q, err := acquire(filepath.Join(a.dir, "queue.lock"), false)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil, conflict("wait for active verification before upgrading")
	}
	if err != nil {
		return nil, err
	}
	defer q.close()
	if err = a.connect(false, true); err != nil {
		return nil, err
	}
	var check string
	if err = a.db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return nil, err
	}
	if check != "ok" {
		return nil, errors.New("state integrity check failed")
	}
	var previous int
	err = a.tx(func(tx *sql.Tx) error {
		if err := tx.QueryRow("PRAGMA user_version").Scan(&previous); err != nil {
			return err
		}
		if previous == schemaVersion {
			return nil
		}
		if previous != 1 && previous != 2 {
			return missing("unknown state schema %d", previous)
		}
		s, err := a.read(tx)
		if err != nil {
			return err
		}
		if err = s.blocked(); err != nil {
			return err
		}
		if previous == 1 {
			if _, err = tx.Exec(evidenceIndexes); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(reviewBindings); err != nil {
			return err
		}
		// Older releases kept only the last observation after a reclaim.
		// Retain that known fingerprint for active files. It can establish
		// a possible move, but cannot approve a reviewed claim.
		for path, claim := range s.Claims {
			if claim.Resource {
				continue
			}
			var raw string
			e := tx.QueryRow("SELECT stamp FROM observations WHERE session=? AND path=?", claim.Session, path).Scan(&raw)
			if e == sql.ErrNoRows {
				continue
			}
			if e != nil {
				return e
			}
			var entry gitstore.Entry
			if e := json.Unmarshal([]byte(raw), &entry); e != nil {
				return e
			}
			s.rememberDraft(claim, entry, false)
		}
		if len(s.DraftOrigins) > 0 {
			if _, err := tx.Exec("UPDATE workspace SET state=? WHERE id=1", encode(s)); err != nil {
				return err
			}
		}
		fault("migrate")
		return a.record(tx, "upgrade", 0, fmt.Sprintf("schema %d", schemaVersion))
	})
	if err != nil {
		return nil, err
	}
	return M{"previous": previous, "schema": schemaVersion, "current": true}, nil
}
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Create the entire private project next to its eventual location. SQLite
// never points to the live repository, even during an interrupted import.
func (a *App) init(trust bool) (M, error) {
	if err := gitstore.Capabilities(); err != nil {
		return nil, missing("%v", err)
	}
	parent := filepath.Dir(a.dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	lock, err := a.historyLock()
	if err != nil {
		return nil, err
	}
	defer lock.close()
	if _, err = os.Lstat(a.dir); err == nil {
		if err = a.open(); err != nil {
			return nil, err
		}
		s, err := a.load()
		if err != nil {
			return nil, err
		}
		if err = a.checkBase(s); err != nil {
			return nil, err
		}
		// A retry must check the active private revisions too. The base
		// alone cannot reveal a lost payload from a later checkpoint.
		if err = a.verifyHistory(s); err != nil {
			return nil, missing("cannot verify retained history. %v", err)
		}
		if err = a.checkImportStorage(a.repo, s.Project.Base); err != nil {
			return nil, err
		}
		project := s.Project
		if trust {
			project, err = a.trustPolicy("")
			if err != nil {
				return nil, err
			}
		}
		return a.initReply(project, true, trust), nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	cfg, policyErr := runner.Load(a.repo.Root)
	if policyErr != nil && (trust || !errors.Is(policyErr, runner.ErrPolicyPointer)) {
		return nil, missing("%v", policyErr)
	}
	base, headRef, err := a.repo.HeadState()
	if err != nil {
		return nil, missing("need an existing committed Git base: %v", err)
	}
	if err := a.repo.CheckSettings(); err != nil {
		return nil, missing("%v", err)
	}
	index, err := a.indexDigest(prerequisite)
	if err != nil {
		return nil, err
	}
	// Make the private staging directory available as a scratch location
	// before status inspects any live files.
	r := *a.repo
	temp, err := os.MkdirTemp(parent, ".import-"+short(digest(r.Root))+"-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	r.Store = filepath.Join(temp, "objects.git")
	changes, err := r.Changes()
	if err != nil {
		if errors.Is(err, gitstore.ErrUnsupportedCheckout) {
			return nil, missing("%v", err)
		}
		return nil, err
	}
	project := Project{Root: r.Root, GitDir: r.GitDir, Common: r.CommonDir, Identity: r.Identity, Base: base, HeadRef: headRef,
		Index: index, Format: r.Format, Created: now(), Preexisting: changes, Lease: 300}
	if trust {
		project.Trusted = cfg.Digest
		if cfg.Lease > 0 {
			project.Lease = cfg.Lease
		}
	}
	paths := slices.Sorted(maps.Keys(changes))
	view, err := r.LiveView(paths)
	if err != nil {
		return nil, missing("inspect pre-existing attributes: %v", err)
	}
	project.Original = make(map[string]gitstore.Entry, len(paths))
	for _, path := range paths {
		entry, e := view.LiveEntry(path)
		if e != nil {
			return nil, missing("inspect pre-existing change %q: %v", path, e)
		}
		if changes[path] == "??" && entry.OID == "" {
			return nil, conflict("pre-existing file %q disappeared during import. Repeat init after inspection", path)
		}
		project.Original[path] = entry
	}
	s := &State{Project: project, Integration: base, Tasks: map[int]*Task{}, Claims: map[string]*Claim{},
		Drafts: map[string]*Draft{}, Sessions: map[string]*Session{}}
	if err = r.Init(base); err != nil {
		if errors.Is(err, gitstore.ErrUnsupportedCheckout) {
			return nil, missing("%v", err)
		}
		return nil, err
	}
	if err = r.Verify(base); err != nil {
		return nil, err
	}
	fault("import-pinned")
	tmp := &App{repo: &r, dir: temp, worker: a.worker}
	if err = os.Mkdir(filepath.Join(temp, "logs"), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(temp, "state.sqlite"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	defer tmp.close()
	if err = tmp.sql(true); err != nil {
		return nil, err
	}
	err = tmp.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO workspace VALUES(1,?)", encode(s)); err != nil {
			return err
		}
		if err := tmp.generation(tx, s, "init"); err != nil {
			return err
		}
		return tmp.record(tx, "init", 0, base)
	})
	if err != nil {
		return nil, err
	}
	tmp.close()
	if err = syncDir(temp); err != nil {
		return nil, err
	}
	fault("import-ready")
	// Creating and syncing SQLite may take time. Reinspect only once
	// the private files are complete, immediately before installation.
	if err = a.checkIdentity(); err != nil {
		return nil, err
	}
	if err = a.checkBase(s); err != nil {
		return nil, err
	}
	again, err := r.Changes()
	if err != nil {
		return nil, err
	}
	if digest(again) != digest(changes) {
		return nil, conflict("live changes during import. Repeat init after inspection")
	}
	if err = a.captureMatch(project.Original); err != nil {
		return nil, err
	}
	if trust {
		current, err := runner.Load(a.repo.Root)
		if err != nil || current.Digest != cfg.Digest {
			return nil, conflict("atc.toml changed during import")
		}
	}
	if err = r.Verify(base); err != nil {
		return nil, missing("imported base unavailable. Inspect the private store before retrying. %v", err)
	}
	if err = a.checkImportStorage(&r, base); err != nil {
		return nil, err
	}
	if trust && !cfg.SourceCurrent() {
		return nil, conflict("atc.toml changed during import. Review the current policy before retrying")
	}
	if err = unix.Renameat2(unix.AT_FDCWD, temp, unix.AT_FDCWD, a.dir, unix.RENAME_NOREPLACE); err != nil {
		return nil, err
	}
	if err = syncDir(parent); err != nil {
		return nil, err
	}
	reply := a.initReply(project, false, trust)
	if policyErr != nil {
		reply["policy_issue"] = policyErr.Error()
	}
	return reply, nil
}

// Import verifies media against a temporary store. Before installing or
// approving it, also check the live cache against the permanent destination.
// As in doctor, unused LFS settings do not block an ordinary Git base.
func (a *App) checkImportStorage(imported *gitstore.Repo, base string) error {
	_, storageErr := a.repo.LFSStorage()
	if storageErr == nil {
		return nil
	}
	objects, err := imported.LFSObjects(base)
	if err != nil {
		return missing("inspect imported Git LFS files: %v", err)
	}
	if len(objects) > 0 {
		return missing("%v", storageErr)
	}
	return nil
}

func (a *App) initReply(project Project, existing, trust bool) M {
	reply := M{"project": project, "state": a.dir, "existing": existing}
	if trust {
		reply["trusted_digest"] = project.Trusted
		reply["trusted"] = project.Trusted != ""
		if project.Trusted == "" {
			reply["guidance"] = "No atc.toml was found. Coordination is available. Review a policy with atc doctor before running project commands."
		}
	}
	return reply
}

func (a *App) trust(expected string) (M, error) {
	project, err := a.trustPolicy(expected)
	if err != nil {
		return nil, err
	}
	return M{"trusted_digest": project.Trusted}, nil
}

func (a *App) trustPolicy(expected string) (Project, error) {
	cfg, err := runner.Load(a.repo.Root)
	if err != nil {
		return Project{}, missing("%v", err)
	}
	if expected != "" && expected != cfg.Digest {
		return Project{}, conflict("reviewed atc.toml digest does not match. Inspect atc doctor --json and review the current policy before approving its config_digest")
	}
	var project Project
	err = a.changeChecked(func(tx *sql.Tx, s *State) error {
		if s.Project.Trusted == cfg.Digest {
			project = s.Project
			return nil
		}
		if cfg.Digest == "" {
			return missing("no atc.toml. Kept the recorded approval and lease settings. Use atc init for coordination or review the policy with atc doctor")
		}
		s.Project.Trusted = cfg.Digest
		if cfg.Lease > 0 {
			s.Project.Lease = cfg.Lease
		}
		s.Epoch++
		project = s.Project
		fault("trust-in-transaction")
		return a.record(tx, "trust", 0, cfg.Digest)
	}, func() error {
		if !cfg.SourceCurrent() {
			return conflict("atc.toml changed during approval. Review it again with atc doctor")
		}
		return nil
	})
	return project, err
}
func (a *App) policy(s *State) (runner.Config, error) {
	cfg, err := runner.Load(a.repo.Root)
	if err != nil {
		return cfg, missing("atc.toml: %v", err)
	}
	if cfg.Digest == "" {
		return cfg, missing("no atc.toml. Define the quick command or check profiles, then review the policy with atc doctor")
	}
	if s.Project.Trusted == "" || cfg.Digest != s.Project.Trusted {
		return cfg, missing("review atc.toml with atc doctor. With operator approval, run atc trust --digest %s", cfg.Digest)
	}
	return cfg, nil
}
func quickAvailability(cfg runner.Config, trusted string, loadErr error) (bool, error) {
	if loadErr != nil {
		return false, errors.New("cannot load atc.toml. Inspect the policy with atc doctor")
	}
	if len(cfg.Quick.Command) == 0 {
		return false, nil
	}
	if trusted == "" || cfg.Digest != trusted {
		return false, errors.New("the current atc.toml requires operator approval. Review the policy with atc doctor")
	}
	err := runner.CheckQuick(cfg.Root, cfg)
	return err == nil, err
}

func doctor(cwd string) (M, error) {
	m := M{"initialized": false}
	v, err := gitstore.Version()
	if err != nil {
		return m, missing("Git unavailable: %v", err)
	}
	m["git_version"] = v
	if err = gitstore.Capabilities(); err != nil {
		return m, missing("Git capabilities: %v", err)
	}
	m["git_plumbing"] = "available"
	a, err := discover(cwd)
	if err != nil {
		return m, err
	}
	defer a.close()
	r := a.repo
	m["git_delivery"] = "available"
	if e := r.DeliveryCapabilities(); e != nil {
		m["git_delivery"] = e.Error()
	}
	m["root"] = r.Root
	m["common_git_dir"] = r.CommonDir
	m["git_dir"] = r.GitDir
	m["identity"] = r.Identity
	m["format"] = r.Format
	m["state"] = a.dir
	m["clients"] = clients.Inspect(r.Root)
	var fs unix.Statfs_t
	here := a.dir
	for {
		if e := unix.Statfs(here, &fs); e == nil {
			m["available_bytes"] = fs.Bavail * uint64(fs.Bsize)
			break
		}
		if filepath.Dir(here) == here {
			break
		}
		here = filepath.Dir(here)
	}
	problems := []string{}
	head, headRef, err := r.HeadState()
	_, lfsErr := exec.LookPath("git-lfs")
	lfs := M{"executable": lfsErr == nil}
	m["git_lfs"] = lfs
	if err == nil {
		objects, e := r.InspectCheckout(head)
		if e != nil {
			problems = append(problems, e.Error())
		}
		if e == nil || objects != nil {
			lfs["head_files"] = len(objects)
		}
	} else {
		problems = append(problems, "missing or unreadable base: "+err.Error())
	}
	m["head"] = head
	m["head_ref"] = headRef
	index, err := r.IndexDigest()
	if err != nil {
		problems = append(problems, err.Error())
	}
	m["index_digest"] = index
	var changes map[string]string
	if head != "" {
		changes, err = r.Changes()
		if err != nil && !slices.Contains(problems, err.Error()) {
			problems = append(problems, err.Error())
		}
	}
	m["git_changes"] = changes
	cfg, configErr := runner.Load(r.Root)
	if errors.Is(configErr, runner.ErrPolicyPointer) {
		m["policy_issue"] = configErr.Error()
	} else if configErr != nil {
		problems = append(problems, configErr.Error())
	} else {
		m["config_digest"] = cfg.Digest
		m["checks"] = cfg.CheckNames()
	}
	m["trusted"] = false
	m["quick_available"] = false
	if _, err = os.Lstat(a.dir); !os.IsNotExist(err) {
		if err = a.open(); err != nil {
			problems = append(problems, err.Error())
		} else {
			m["initialized"] = true
			s, e := a.load()
			if e != nil {
				return m, e
			}
			m["state_owner"] = os.Geteuid()
			m["base"] = s.Project.Base
			m["recorded_head_ref"] = s.Project.HeadRef
			if s.Project.HeadRef == "" {
				m["guidance"] = "This older checkout records only the base commit. Review atc reconcile --preview to record the current branch."
			}
			m["integration"] = s.Integration
			m["trusted"] = cfg.Digest != "" && cfg.Digest == s.Project.Trusted
			available, issue := quickAvailability(cfg, s.Project.Trusted, configErr)
			m["quick_available"] = available
			if issue != nil {
				m["quick_issue"] = issue.Error()
			}
			// Report each observed mismatch even if an earlier policy
			// check failed. The write guard stops at its first failure.
			if head != "" && s.Project.headChanged(head, headRef) {
				problems = append(problems, "live HEAD changed. Review atc reconcile --preview")
			}
			if index != "" && index != s.Project.Index {
				problems = append(problems, "live index changed. Inspect staged files and review atc reconcile --preview")
			}
			if e = a.verifyHistory(s); e != nil {
				problems = append(problems, e.Error())
			} else if e = a.verifyCheckpointRows(s, true); e != nil {
				problems = append(problems, e.Error())
			} else if objects, err := r.LFSObjects(s.Integration); err != nil {
				problems = append(problems, "inspect Git LFS integration files: "+err.Error())
			} else {
				lfs["integration_files"] = len(objects)
			}
			if e = a.verifyReceiptRows(); e != nil {
				problems = append(problems, e.Error())
			}
			if _, e = a.exportRows("", 0); e != nil {
				problems = append(problems, e.Error())
			}
			if e = s.blocked(); e != nil {
				problems = append(problems, e.Error())
			}
		}
	}
	m["problems"] = problems
	if len(problems) > 0 {
		return m, missing("%s", strings.Join(problems, ", "))
	}
	return m, nil
}

// A test binary installs this function to simulate process loss. Production
// has no environment variable that turns a user's workflow into a crash test.
var fault = func(string) {}

func (a *App) clean() (M, error) {
	l, err := acquire(filepath.Join(a.dir, "queue.lock"), false)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil, conflict("a runner is active")
	}
	if err != nil {
		return nil, err
	}
	defer l.close()
	var count int
	if err = a.db.QueryRow("SELECT count(*) FROM jobs WHERE status IN ('running','queued')").Scan(&count); err != nil {
		return nil, err
	}
	if count != 0 {
		return nil, conflict("finish or cancel active checks before cleanup")
	}
	if err = runner.Cleanup(a.dir); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, conflict("a verification writer is still active. Let it finish before running atc clean again")
		}
		if errors.Is(err, runner.ErrSlotWriter) {
			return nil, missing("%v", err)
		}
		var kept *runner.InterruptedSlots
		if errors.As(err, &kept) {
			return M{"cleaned_slots": kept.Cleaned, "quarantined_slots": kept.Slots}, conflict("%v", kept)
		}
		return nil, fmt.Errorf("cleanup refused: %w", err)
	}
	return M{"cleaned": "verification scratch", "retained": "history, pins, drafts, logs and receipts"}, nil
}
