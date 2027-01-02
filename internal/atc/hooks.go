package atc

import (
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/benmyles/atc/internal/clients"
	"github.com/benmyles/atc/internal/gitstore"
)

// Real worker session IDs are hex. These local binding states cannot
// match one. A pending replacement is specific to the old session.
const replacementPrefix = "replace:"
const stoppedBinding = "stopped"

func hook(o options) int {
	if err := o.count(1, 1); err != nil {
		return output(nil, err, false)
	}
	ev, err := clients.Decode(os.Stdin, o.pos[0])
	var notices []string
	if err == nil && ev.Kind != "other" {
		if ev.Kind == "direct-git" {
			err = conflict("the shell hook allows only recognized read-only Git commands, even outside the checkout. Use atc for project changes. For disposable repositories, use your project's test fixtures")
		} else {
			var a *App
			a, err = discover(first(ev.Cwd, "."))
			if err == nil {
				defer a.close()
				if err = a.open(); err == nil {
					notices, err = a.handleHook(ev)
				}
			}
		}
	}
	if e := ev.Reply(os.Stdout, err, notices); e != nil {
		return internal
	}
	return 0
}

// A native ID stays retired even when a client resumes the same conversation
// or subagent. Old calls must never attach to a newer worker session.
func retiredClient(worker string, current *Session) error {
	if current == nil {
		return conflict("the ATC session for %[1]s ended. This client cannot reattach, even with --new. "+
			"In a fresh client session or new subagent, run atc --as %[1]s start TASK by itself as the first labeled command", worker)
	}
	return conflict("worker %[1]s now has a different session. Resume in the current client. "+
		"For a coordinated replacement, have the worker release its claims, then run atc --as %[1]s start TASK --new "+
		"by itself as the first labeled command in a fresh client session or new subagent", worker)
}

func (a *App) bind(ev clients.Event) error {
	if !safeLabel(ev.Worker) || ev.Session == "" {
		return bad("missing worker or client session ID")
	}
	return a.tx(func(tx *sql.Tx) error {
		s, err := a.read(tx)
		if err != nil {
			return err
		}
		var w, id string
		err = tx.QueryRow("SELECT worker,session FROM bindings WHERE token=?", ev.Session).Scan(&w, &id)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			if w != ev.Worker {
				return conflict("this client is already bound to %s. Use a fresh client session or new subagent for %s", w, ev.Worker)
			}
			se := s.Sessions[w]
			if strings.HasPrefix(id, replacementPrefix) && (se == nil || id == replacementPrefix+se.ID) {
				if !ev.NewSession {
					return conflict("replacement pending. Once the previous worker releases its claims or stops, retry atc --as %s start TASK --new by itself in this client", w)
				}
				if se != nil {
					return nil
				}
				// The previous worker may have stopped to release its
				// claims. A repeated explicit replacement can now start
				// from an empty label if no other editor got there first.
				res, e := tx.Exec(`UPDATE bindings SET session='' WHERE token=?
					AND NOT EXISTS (SELECT 1 FROM bindings WHERE worker=? AND session='')`, ev.Session, w)
				if e != nil {
					return e
				}
				if n, e := res.RowsAffected(); e != nil {
					return e
				} else if n != 1 {
					return conflict("another client is waiting to start worker %s", w)
				}
				return nil
			}
			if id != "" && (se == nil || se.ID != id) {
				return retiredClient(w, se)
			}
			if id != "" && ev.NewSession {
				return conflict("this client is already bound. Use atc --as %s start TASK to resume or switch tasks. Use --new from a fresh client for a replacement", w)
			}
			return nil
		}
		if se := s.Sessions[ev.Worker]; se != nil {
			id = se.ID
			if ev.NewSession {
				id = replacementPrefix + se.ID
			}
		}
		// Only one client may attach to a label in a session. Retain prior
		// tokens so delayed callbacks cannot acquire a replacement binding.
		var existing int
		if err = tx.QueryRow("SELECT count(*) FROM bindings WHERE worker=? AND session=?", ev.Worker, id).Scan(&existing); err != nil {
			return err
		}
		if existing != 0 {
			if strings.HasPrefix(id, replacementPrefix) || id == "" {
				return conflict("another client is waiting to start worker %s. Finish or close that client, or choose a different worker label", ev.Worker)
			}
			return conflict("worker %s already has a client. Use another label or, after releasing claims, replace it from a fresh client with atc --as %s start TASK --new", ev.Worker, ev.Worker)
		}
		_, err = tx.Exec("INSERT INTO bindings VALUES(?,?,?)", ev.Session, ev.Worker, id)
		return err
	})
}
func (a *App) handleHook(ev clients.Event) ([]string, error) {
	if ev.Session == "" && (ev.Kind == "bind" || ev.Kind == "write") {
		return nil, conflict("%s did not supply a session ID. Check the client hook configuration and start a fresh session that provides an ID", ev.Host)
	}
	if ev.Kind == "bind" {
		return nil, a.bind(ev)
	}
	err := a.db.QueryRow("SELECT worker,session FROM bindings WHERE token=?", ev.Session).Scan(&a.worker, &a.session)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == sql.ErrNoRows || a.session == "" || strings.HasPrefix(a.session, replacementPrefix) {
		if ev.Kind == "write" {
			if err == sql.ErrNoRows {
				return nil, conflict("before editing, run atc --as WORKER start TASK by itself with your assigned label and task number")
			}
			if strings.HasPrefix(a.session, replacementPrefix) {
				return nil, conflict("start the replacement session with atc --as %s start TASK --new before editing", a.worker)
			}
			return nil, conflict("before editing, run atc --as %s start TASK by itself with your assigned task number", a.worker)
		}
		if ev.Kind == "stop" && ev.Session != "" {
			// Delayed events from an editor that closed before its first
			// start cannot attach to a later session of the same worker.
			_, err = a.db.Exec("UPDATE bindings SET session=? WHERE token=? AND session=?", stoppedBinding, ev.Session, a.session)
			return nil, err
		}
		return nil, nil
	}
	// load normally checks the session itself. Check it separately here
	// so callbacks from a stopped or replaced client can quietly expire.
	// Keep the binding on a for all subsequent reads and transactions.
	unbound := *a
	unbound.session = ""
	s, err := unbound.load()
	if err != nil {
		return nil, err
	}
	se, err := a.sessionFor(s)
	if err != nil {
		if ev.Kind == "write" {
			return nil, retiredClient(a.worker, s.Sessions[a.worker])
		}
		return nil, nil
	}
	if ev.Kind == "stop" {
		_, err = a.release(nil, 0, true)
		return nil, err
	}
	paths, err := a.paths(ev.Paths, nil)
	if err != nil {
		return nil, err
	}
	switch ev.Kind {
	case "write":
		_, err = a.claim(paths, false, 0, ev.Session, ev.Call)
		return nil, err
	case "read":
		for _, p := range paths {
			if _, err = a.readFile(p, false); err != nil {
				return nil, err
			}
		}
	case "after-write":
		if ev.Call == "" {
			return nil, nil
		}
		for _, p := range paths {
			// Skip stale calls before hashing what may now be a large
			// or incomplete LFS file in a different lease.
			c := s.Claims[p]
			if c == nil || c.Session != se.ID || c.Expires <= now() {
				continue
			}
			var gen int64
			err := a.db.QueryRow("SELECT gen FROM hooks WHERE token=? AND call_id=? AND path=?", ev.Session, ev.Call, p).Scan(&gen)
			if err == sql.ErrNoRows {
				continue
			}
			if err != nil {
				return nil, err
			}
			if gen != c.Generation {
				continue
			}
			// Compare to the claimed entry as a tracked read would. A
			// live LFS rule can clean new bytes back to an ordinary
			// pointer-shaped baseline and hide the origin of a draft.
			view, err := a.repo.ComparisonView(s.Integration, []string{p}, map[string]gitstore.Entry{p: c.Baseline})
			if err != nil {
				return nil, err
			}
			f, err := view.Capture(p, false)
			if err != nil {
				return nil, err
			}
			var prior []*Claim
			err = a.changeChecked(func(tx *sql.Tx, s *State) error {
				// Consume the same generation once even if another
				// callback finished while we were reading the file.
				res, e := tx.Exec("UPDATE hooks SET gen=-1 WHERE token=? AND call_id=? AND path=? AND gen=?", ev.Session, ev.Call, p, gen)
				if e != nil {
					return e
				}
				if n, e := res.RowsAffected(); e != nil || n != 1 {
					return e
				}
				c := s.Claims[p]
				at := now()
				if c == nil || c.Session != se.ID || gen != c.Generation || c.Expires <= at {
					return nil
				}
				// extendClaim changes both halves of a reviewed move.
				// Keep their original deadlines through the final write.
				if m := s.activeMove(c); m != nil {
					from, to := *s.Claims[m.From], *s.Claims[m.To]
					prior = []*Claim{&from, &to}
				} else {
					before := *c
					prior = []*Claim{&before}
				}
				s.extendClaim(c, at, at+int64(s.Project.Lease)*1000)
				s.rememberDraft(c, f.Entry, false)
				s.Epoch++
				if e = observeVersion(tx, se, p, versionOf(f), ""); e != nil {
					return e
				}
				fault("hook-write-in-transaction")
				return a.record(tx, "write", se.Task, p)
			}, func() error { return checkLeases(prior) })
			if err != nil {
				return nil, err
			}
		}
	}
	inbox, err := a.events(options{cmd: "inbox", flags: map[string][]string{"limit": {"5"}}})
	if err != nil {
		return nil, err
	}
	var notices []string
	events := inbox["events"].([]Event)
	for _, n := range events {
		notices = append(notices, fmt.Sprintf("Inbox %d %s", n.Seq, display(n.Action)))
	}
	if len(notices) > 0 {
		seq := "SEQ"
		if len(events) == 1 {
			seq = fmt.Sprint(events[0].Seq)
		}
		notices = append(notices, fmt.Sprintf("See atc --as %[1]s inbox. After handling each notice, run atc --as %[1]s inbox --ack %[2]s.", a.worker, seq))
	}
	return notices, nil
}
