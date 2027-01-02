// Package atc implements the local workflow. Only metadata is kept in SQLite.
// A checkout has one compact mutable snapshot. History, observations, receipts
// and the append-only event stream live separately so a lease update does not
// copy growing logs or file contents.
package atc

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/benmyles/atc/internal/gitstore"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/sys/unix"
)

const schemaVersion = 3
const initialSchema = `
CREATE TABLE workspace (
    id INTEGER PRIMARY KEY CHECK(id=1),
    state TEXT NOT NULL CHECK(json_valid(state))
);
CREATE TABLE generations (
    id INTEGER PRIMARY KEY,
    at INTEGER NOT NULL,
    base TEXT NOT NULL,
    integration TEXT NOT NULL,
    members TEXT NOT NULL,
    operation TEXT UNIQUE NOT NULL
);
CREATE TABLE checkpoints (
    task INTEGER NOT NULL,
    number INTEGER NOT NULL,
    commit_id TEXT NOT NULL,
    data TEXT NOT NULL,
    PRIMARY KEY(task,number)
);
CREATE TABLE operations (
    id TEXT PRIMARY KEY,
    action TEXT NOT NULL,
    worker TEXT NOT NULL,
    args TEXT NOT NULL,
    phase TEXT NOT NULL,
    intent TEXT NOT NULL,
    result TEXT,
    at INTEGER NOT NULL
);
CREATE TABLE observations (
    session TEXT NOT NULL,
    path TEXT NOT NULL,
    stamp TEXT NOT NULL,
    PRIMARY KEY(session,path)
);
CREATE INDEX readers ON observations(path);
CREATE TABLE waiting (path TEXT NOT NULL, worker TEXT NOT NULL, PRIMARY KEY(path,worker));
CREATE TABLE bindings (token TEXT PRIMARY KEY,worker TEXT NOT NULL,session TEXT NOT NULL);
CREATE TABLE hooks (token TEXT NOT NULL,call_id TEXT NOT NULL,path TEXT NOT NULL,gen INTEGER NOT NULL,PRIMARY KEY(token,call_id,path));
CREATE TABLE events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    at INTEGER NOT NULL,
    worker TEXT NOT NULL,
    action TEXT NOT NULL,
    task INTEGER NOT NULL,
    detail TEXT NOT NULL,
    recipient TEXT NOT NULL DEFAULT '',
    ack INTEGER
);
CREATE INDEX inbox ON events(recipient,ack,seq);
CREATE TABLE jobs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    key TEXT NOT NULL, input TEXT NOT NULL,
    status TEXT NOT NULL, submitted INTEGER NOT NULL, started INTEGER, finished INTEGER,
    attempts INTEGER NOT NULL DEFAULT 0, priority INTEGER NOT NULL,
    log TEXT, result TEXT
);
CREATE INDEX schedule ON jobs(status,priority,id);
CREATE INDEX equivalent ON jobs(key,status);
CREATE TABLE requests (
    id INTEGER PRIMARY KEY AUTOINCREMENT, job INTEGER NOT NULL REFERENCES jobs(id),
    worker TEXT NOT NULL, submitted INTEGER NOT NULL, canceled INTEGER,
    receipt TEXT
);
CREATE INDEX shared ON requests(job,canceled);
CREATE TABLE exports (id TEXT PRIMARY KEY, task INTEGER NOT NULL, tip TEXT NOT NULL, data TEXT NOT NULL);
PRAGMA user_version=1;
`
const evidenceIndexes = `
CREATE INDEX task_evidence ON jobs(json_extract(input,'$.task'),
 json_extract(input,'$.recipe.profile'),json_extract(input,'$.final'),id DESC)
 WHERE status='finished';
CREATE INDEX export_evidence ON jobs(json_extract(input,'$.export'),
 json_extract(input,'$.recipe.profile'),id DESC)
 WHERE status='finished';
PRAGMA user_version=2;
`

// Existing observations still detect stale content. Only a new, explicit
// read may attest to a particular released draft in the current session.
const reviewBindings = `
ALTER TABLE observations ADD COLUMN review TEXT NOT NULL DEFAULT '';
PRAGMA user_version=3;
`
const schema = initialSchema + evidenceIndexes + reviewBindings

type Project struct {
	Root        string                    `json:"root"`
	Identity    string                    `json:"identity"`
	Common      string                    `json:"common_git_dir"`
	GitDir      string                    `json:"git_dir"`
	Base        string                    `json:"base"`
	HeadRef     string                    `json:"head_ref,omitempty"`
	Index       string                    `json:"index_digest"`
	Format      string                    `json:"format"`
	Created     int64                     `json:"created"`
	Preexisting map[string]string         `json:"preexisting"`
	Original    map[string]gitstore.Entry `json:"original_entries,omitempty"`
	Trusted     string                    `json:"trusted_digest,omitempty"`
	Lease       int                       `json:"lease_seconds"`
}

type Task struct {
	ID            int      `json:"id"`
	Name          string   `json:"name"`
	Owner         string   `json:"owner"`
	Goal          string   `json:"goal"`
	Acceptance    string   `json:"acceptance,omitempty"`
	Collaborators []string `json:"collaborators,omitempty"`
	Paths         []string `json:"expected_paths,omitempty"`
	Checks        []string `json:"checks"`
	Needs         []int    `json:"prerequisites,omitempty"`
	Question      string   `json:"question,omitempty"`
	AskedBy       string   `json:"asked_by,omitempty"`
	Answer        string   `json:"answer,omitempty"`
	Created       int64    `json:"created"`
	Done          bool     `json:"done"`
	Landed        bool     `json:"landed,omitempty"`
	Note          string   `json:"note,omitempty"`
	Parent        int      `json:"parent,omitempty"`
	ParentTip     string   `json:"parent_tip"`
	Tip           string   `json:"tip,omitempty"`
	Number        int      `json:"number"`
}

func (t *Task) allowed(w string) bool { return t.Owner == w || slices.Contains(t.Collaborators, w) }
func (t *Task) head() string {
	if t.Tip != "" {
		return t.Tip
	}
	return t.ParentTip
}

type Session struct {
	ID         string `json:"id"`
	Worker     string `json:"worker"`
	Client     string `json:"client"`
	Generation int64  `json:"generation"`
	Task       int    `json:"task"`
	Heartbeat  int64  `json:"heartbeat"`
}
type Claim struct {
	moveReview
	ReviewedDraft     *gitstore.Entry `json:"reviewed_draft,omitempty"`
	ReviewedAlternate string          `json:"reviewed_alternate,omitempty"`
	Move              *draftMove      `json:"move,omitempty"`
	Path              string          `json:"path"`
	Session           string          `json:"session"`
	Worker            string          `json:"worker"`
	Task              int             `json:"task"`
	Generation        int64           `json:"generation"`
	Expires           int64           `json:"expires"`
	Baseline          gitstore.Entry  `json:"baseline"`
	Resource          bool            `json:"resource,omitempty"`
}
type Draft struct {
	moveReview
	Move              *draftMove     `json:"move,omitempty"`
	Session           string         `json:"session"`
	Generation        int64          `json:"generation,omitempty"`
	Path              string         `json:"path"`
	Task              int            `json:"task"`
	Worker            string         `json:"worker"`
	Baseline          gitstore.Entry `json:"baseline"`
	Observed          gitstore.Entry `json:"observed"`
	ObservedLFS       string         `json:"observed_lfs,omitempty"`
	ObservedAlternate string         `json:"observed_alternate,omitempty"`
	Review            bool           `json:"needs_review"`
	Reason            string         `json:"reason"`
}
type State struct {
	Project     Project             `json:"project"`
	Generation  int64               `json:"generation"`
	Integration string              `json:"integration"`
	Epoch       int64               `json:"epoch"`  // advances on changes relevant to a final
	Serial      int64               `json:"serial"` // monotonically allocated session and claim generations
	Tasks       map[int]*Task       `json:"tasks"`
	Sessions    map[string]*Session `json:"sessions"`
	Claims      map[string]*Claim   `json:"claims"`
	Drafts      map[string]*Draft   `json:"drafts"`
	// Blob IDs of previously reviewed draft bytes, including at paths now
	// identical to the integration. A later claim must not erase evidence
	// of a possible split move. No draft contents are retained.
	DraftOrigins map[string][]draftOrigin `json:"draft_origins,omitempty"`
	Pending      string                   `json:"pending,omitempty"`
	Reserved     []string                 `json:"reserved,omitempty"`
}

func (s *State) serial() int64 { s.Serial++; return s.Serial }
func (s *State) task(id int) (*Task, error) {
	t := s.Tasks[id]
	if t == nil {
		return nil, bad("unknown task %d", id)
	}
	return t, nil
}
func (s *State) activeTask(id int) (*Task, error) {
	t, err := s.task(id)
	if err == nil && t.Landed {
		return nil, conflict("task %d has already landed. Use task add for follow-up work", id)
	}
	return t, err
}
func (s *State) taskIDs() []int {
	ids := make([]int, 0, len(s.Tasks))
	for id := range s.Tasks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
func (s *State) members() map[int]string {
	members := map[int]string{}
	for _, t := range s.Tasks {
		if t.Tip != "" && !t.Landed {
			members[t.ID] = t.Tip
		}
	}
	return members
}
func (s *State) tips() []string {
	var tips []string
	for _, id := range s.taskIDs() {
		if tip := s.Tasks[id].Tip; tip != "" && !s.Tasks[id].Landed {
			tips = append(tips, tip)
		}
	}
	return tips
}
func (s *State) blocked() error {
	if s.Pending != "" {
		return conflict("operation %s pending. Check atc status. If interrupted, inspect atc recover --preview", s.Pending)
	}
	return nil
}

type App struct {
	db                        *sql.DB
	repo                      *gitstore.Repo
	dir, cwd, worker, session string
	json, queryOnly           bool
}
type query interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

func now() int64 { return time.Now().UnixMilli() }
func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
func encode(v any) string {
	// Only internal serializable data types are accepted here.
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func digest(v any) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(encode(v)))) }

func (a *App) sql(create bool) error {
	return a.connect(create, false)
}
func (a *App) connect(create, upgrading bool) error {
	path := filepath.Join(a.dir, "state.sqlite")
	if !create {
		if err := private(path, false); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return missing("no ATC state here; run atc init")
			}
			return err
		}
	}
	u := url.URL{Scheme: "file", Path: path}
	mode := "rw"
	if create {
		mode = "rwc"
	}
	tx := "&_txlock=immediate"
	if a.queryOnly {
		// A board needs one WAL snapshot across its queries. Acquiring
		// a writer reservation here would block both readers and edits.
		tx = "&_txlock=deferred&_query_only=on"
	}
	db, err := sql.Open("sqlite3", u.String()+"?mode="+mode+"&_busy_timeout=8000&_synchronous=FULL&_foreign_keys=on"+tx)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(4)
	a.db = db
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if create {
		if version != 0 {
			return errors.New("import database already exists")
		}
		if _, err = db.Exec("PRAGMA journal_mode=WAL"); err != nil {
			return err
		}
		return nil
	}
	legacy := version == 1 || version == 2
	if legacy && !upgrading {
		return missing("state schema %d needs an explicit atc upgrade", version)
	}
	if version != schemaVersion && !(legacy && upgrading) {
		return missing("state schema %d incompatible with this binary (requires %d)", version, schemaVersion)
	}
	_, err = a.load()
	return err
}
func (a *App) close() {
	if a.db != nil {
		a.db.Close()
		a.db = nil
	}
}
func (a *App) read(q query) (*State, error) {
	var raw, base, integration, members string
	var generation int64
	err := q.QueryRow(`SELECT w.state,g.id,g.base,g.integration,g.members
		FROM workspace w JOIN generations g ON g.id=(SELECT max(id) FROM generations)
		WHERE w.id=1`).Scan(&raw, &generation, &base, &integration, &members)
	if err == sql.ErrNoRows {
		return nil, inconsistent("missing workspace or generation")
	}
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, inconsistent("unreadable workspace metadata")
	}
	if s.Project.Identity != a.repo.Identity || s.Project.Root != a.repo.Root || s.Project.GitDir != a.repo.GitDir || s.Project.Common != a.repo.CommonDir || s.Project.Format != a.repo.Format {
		return nil, conflict("checkout identity changed at %q; preserve the previous state and inspect with atc doctor", a.repo.Root)
	}
	if err := s.checkConsistency(generation, base, integration, members); err != nil {
		return nil, err
	}
	// Older builds allowed task assign and task ask to clear Done on a
	// landed task. It can no longer be started to satisfy its dependents.
	for _, t := range s.Tasks {
		if t != nil && t.Landed {
			t.Done = true
		}
	}
	// Explicit session bindings apply to inspection and task management
	// too. Check the exact snapshot being used, including inside changes.
	if a.session != "" {
		if _, err := a.sessionFor(&s); err != nil {
			return nil, err
		}
	}
	return &s, nil
}
func (a *App) load() (*State, error) { return a.read(a.db) }
func (a *App) tx(f func(*sql.Tx) error) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// change takes a short IMMEDIATE transaction. Callers sample Git and files
// before entering and compare relevant versions here. Never run tools in f.
func (a *App) change(f func(*sql.Tx, *State) error) error {
	return a.changeChecked(f, nil)
}

// Check the final metadata versions after all database writes, including
// serialization of the workspace. Failure rolls back the entire group.
// The check must not read file bodies or invoke external commands.
func (a *App) changeChecked(f func(*sql.Tx, *State) error, check func() error) error {
	return a.tx(func(tx *sql.Tx) error {
		s, err := a.read(tx)
		if err != nil {
			return err
		}
		if err = f(tx, s); err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE workspace SET state=? WHERE id=1", encode(s))
		if err == nil && check != nil {
			return check()
		}
		return err
	})
}
func (a *App) record(tx *sql.Tx, action string, task int, detail string) error {
	return a.event(tx, action, task, detail, "")
}
func (a *App) event(tx *sql.Tx, action string, task int, detail, recipient string) error {
	_, err := tx.Exec("INSERT INTO events(at,worker,action,task,detail,recipient) VALUES(?,?,?,?,?,?)", now(), a.worker, action, task, detail, recipient)
	return err
}
func (a *App) generation(tx *sql.Tx, s *State, id string) error {
	_, err := tx.Exec("INSERT INTO generations VALUES(?,?,?,?,?,?)", s.Generation, now(), s.Project.Base, s.Integration, encode(s.members()), id)
	return err
}

// State is private, even on machines with a permissive umask. A symlink,
// loose permissions or an unexpected owner is a diagnostic, never permission
// to repair or remove somebody else's data.
func private(path string, dir bool) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	want := uint32(unix.S_IFREG)
	if dir {
		want = unix.S_IFDIR
	}
	if st.Mode&unix.S_IFMT != want || st.Uid != uint32(os.Geteuid()) || st.Mode&0077 != 0 || !dir && st.Nlink != 1 {
		return fmt.Errorf("unsafe type, owner or permissions at %q", path)
	}
	return nil
}
func canonical(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", bad("expected absolute path, got %q", p)
	}
	p = filepath.Clean(p)
	var suffix string
	for {
		_, err := os.Lstat(p)
		if err == nil {
			base, e := filepath.EvalSymlinks(p)
			if e != nil {
				return "", e
			}
			return filepath.Join(base, suffix), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(p), suffix)
		p = filepath.Dir(p)
	}
}
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func stateDir(r *gitstore.Repo) (string, error) {
	root := os.Getenv("ATC_STATE_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".local", "share", "atc")
	}
	root, err := canonical(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, digest(r.Root))
	for _, p := range []string{r.Root, r.GitDir, r.CommonDir} {
		if within(p, dir) || within(dir, p) {
			return "", bad("ATC state must be outside the checkout and its Git metadata")
		}
	}
	return dir, nil
}

type lock struct{ file *os.File }

func acquire(path string, wait bool) (*lock, error) {
	fd, err := unix.Open(path, unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_CREAT|unix.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	op := unix.LOCK_EX
	if !wait {
		op |= unix.LOCK_NB
	}
	for {
		err = unix.Flock(fd, op)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &lock{file: os.NewFile(uintptr(fd), path)}, nil
}
func (l *lock) close() { _ = l.file.Close() }
func (a *App) historyLockPath() string {
	return filepath.Join(filepath.Dir(a.dir), "history-"+digest(a.repo.CommonDir)+".lock")
}
func (a *App) historyLock() (*lock, error) {
	return acquire(a.historyLockPath(), true)
}

// This is guidance only. The lock covers the common Git directory, so
// another linked checkout may hold it. Never infer authority to recover.
func (a *App) pendingGuidance(id string) string {
	if id == "" {
		return ""
	}
	fd, err := unix.Open(a.historyLockPath(), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err == nil {
		defer unix.Close(fd)
		err = unix.Flock(fd, unix.LOCK_SH|unix.LOCK_NB)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return fmt.Sprintf("Operation %s pending. A history operation is in progress. Recheck atc status after it finishes.", id)
		}
		if err == nil {
			// The writer may have committed after the board snapshot.
			var current string
			err = a.db.QueryRow(`SELECT coalesce(json_extract(state,'$.pending'),'') FROM workspace WHERE id=1`).Scan(&current)
			if err == nil && current != id {
				return fmt.Sprintf("Operation %s changed during inspection. Refresh with atc status.", id)
			}
		}
	}
	return fmt.Sprintf("Operation %s pending. If interrupted, inspect atc recover --preview.", id)
}
func (a *App) sessionFor(s *State) (*Session, error) {
	se := s.Sessions[a.worker]
	if se == nil || se.Task == 0 {
		return nil, conflict("start an assigned task with atc --as %s start ID", a.worker)
	}
	if a.session != "" && a.session != se.ID {
		return nil, conflict("stale session for %s; obtain the current binding", a.worker)
	}
	if t := s.Tasks[se.Task]; t == nil || !t.allowed(a.worker) {
		return nil, conflict("task was reassigned; inspect your inbox")
	}
	return se, nil
}
func (a *App) liveHead() (string, string, error) {
	head, ref, err := a.repo.HeadState()
	if err != nil {
		return "", "", conflict("live HEAD unavailable. Preserve the checkout and inspect atc doctor. A committed base is required. %v", err)
	}
	return head, ref, nil
}
func (a *App) checkBase(s *State) error {
	head, ref, err := a.liveHead()
	if err != nil {
		return err
	}
	return a.checkCheckoutState(s, head, ref)
}
func (a *App) indexDigest(code int) (string, error) {
	d, err := a.repo.IndexDigest()
	if errors.Is(err, gitstore.ErrIndexReview) {
		return "", failure(code, "%v. Preserve the live index and ask its owner to resolve conflicts or review assume-unchanged and skip-worktree flags before continuing", err)
	}
	if errors.Is(err, gitstore.ErrUnsupportedCheckout) {
		return "", failure(code, "%v", err)
	}
	return d, err
}
func (p *Project) headChanged(head, ref string) bool {
	return head != p.Base || p.HeadRef != "" && ref != p.HeadRef
}

func (a *App) checkCheckoutState(s *State, head, ref string) error {
	if err := a.repo.CheckSettings(); err != nil {
		return conflict("checkout settings changed. Inspect atc doctor: %v", err)
	}
	if s.Project.headChanged(head, ref) {
		return conflict("live HEAD changed. Inspect atc doctor and review atc reconcile --preview")
	}
	d, err := a.indexDigest(coordination)
	if err != nil {
		return err
	}
	if d != s.Project.Index {
		return conflict("live index changed; inspect atc doctor and reconcile the index")
	}
	return nil
}
func (a *App) checkIdentity() error {
	r, err := gitstore.Discover(a.repo.Root)
	if err != nil {
		return err
	}
	if r.Identity != a.repo.Identity {
		return conflict("checkout replaced during operation")
	}
	return nil
}
func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
func safeLabel(s string) bool {
	if len(s) == 0 || len(s) > 150 || strings.HasPrefix(s, "-") {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("_-./:@+", c)) {
			return false
		}
	}
	return true
}
