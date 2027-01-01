package atc

import (
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/benmyles/atc/internal/clients"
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
			err = conflict("use atc for Git changes in this checkout. Only recognized read-only Git commands are allowed")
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
				return conflict("this client is already bound to %s", w)
			}
			se := s.Sessions[w]
			if se == nil && ev.NewSession && strings.HasPrefix(id, replacementPrefix) {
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
			if se != nil && id == replacementPrefix+se.ID {
				if !ev.NewSession {
					return conflict("replacement pending. Use atc --as %s start TASK --new after the current worker releases its claims", w)
				}
				return nil
			}
			if id != "" && (se == nil || se.ID != id) {
				return conflict("worker session ended or was replaced. Bind a fresh client")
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
	if ev.Kind == "bind" {
		return nil, a.bind(ev)
	}
	err := a.db.QueryRow("SELECT worker,session FROM bindings WHERE token=?", ev.Session).Scan(&a.worker, &a.session)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err == sql.ErrNoRows || a.session == "" || strings.HasPrefix(a.session, replacementPrefix) {
		if ev.Kind == "write" {
			if strings.HasPrefix(a.session, replacementPrefix) {
				return nil, conflict("start the replacement session with atc --as %s start TASK --new before editing", a.worker)
			}
			return nil, conflict("bind with atc --as WORKER start TASK before editing")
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
			return nil, conflict("worker session ended or was replaced. Bind a fresh client")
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
			f, err := a.repo.Capture(p)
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
				if e = observe(tx, se, p, f.Entry, ""); e != nil {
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
	for _, n := range inbox["events"].([]Event) {
		notices = append(notices, fmt.Sprintf("Inbox %d %s", n.Seq, display(n.Action)))
	}
	if len(notices) > 0 {
		notices = append(notices, fmt.Sprintf("See atc --as %s inbox.", a.worker))
	}
	return notices, nil
}
