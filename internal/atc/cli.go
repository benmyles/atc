package atc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/clients"
	"github.com/benmyles/atc/internal/gitstore"
	"golang.org/x/sys/unix"
)

const Version = "0.2.7"
const (
	assertion    = 1
	usage        = 2
	prerequisite = 3
	coordination = 4
	stale        = 5
	internal     = 6
	invalid      = 7
	canceled     = 8
)

var kinds = []string{"success", "assertion", "usage", "prerequisite", "conflict", "stale_final", "internal", "invalid_input", "canceled"}

type problem struct {
	code    int
	message string
}

func (p *problem) Error() string                 { return p.message }
func failure(code int, f string, v ...any) error { return &problem{code, fmt.Sprintf(f, v...)} }
func bad(f string, v ...any) error               { return failure(usage, f, v...) }
func conflict(f string, v ...any) error          { return failure(coordination, f, v...) }
func missing(f string, v ...any) error           { return failure(prerequisite, f, v...) }
func exit(err error) int {
	if err == nil {
		return 0
	}
	var p *problem
	if errors.As(err, &p) {
		return p.code
	}
	switch {
	case errors.Is(err, clients.ErrClient):
		return usage
	case errors.Is(err, clients.ErrUnavailable):
		return prerequisite
	case errors.Is(err, clients.ErrConflict):
		return coordination
	}
	return internal
}

type M map[string]any

// The JSON encoder substitutes replacement characters for invalid UTF-8.
// Preserve the exact command bytes in a separate, explicitly named field.
func (m M) putText(key, text string) {
	if utf8.ValidString(text) {
		m[key] = text
	} else {
		m[key+"_base64"] = []byte(text)
	}
}

type options struct {
	cmd   string
	pos   []string
	flags map[string][]string
	tail  []string
}

func (o options) has(k string) bool { return len(o.flags[k]) != 0 }
func (o options) get(k string) string {
	if o.has(k) {
		return o.flags[k][0]
	}
	return ""
}
func (o options) num(k string) (int, error) {
	n, err := number(o.get(k))
	if err != nil && (k == "task" || k == "stack") {
		return 0, o.valueError(k)
	}
	return n, err
}
func number(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, bad("expected positive numeric ID, got %q", s)
	}
	return n, nil
}
func (o options) count(min, max int) error {
	if len(o.pos) < min || max >= 0 && len(o.pos) > max {
		return o.syntax("unexpected arguments for %s", o.cmd)
	}
	return nil
}
func (o options) one() (int, error) {
	if err := o.count(1, 1); err != nil {
		return 0, err
	}
	n, err := number(o.pos[0])
	if err != nil {
		return 0, o.syntax("expected a positive numeric ID")
	}
	return n, nil
}
func (o options) approval() error {
	if o.has("preview") == o.has("apply") {
		return o.syntax("choose --preview or --apply PLAN")
	}
	return nil
}

// Command-specific options are checked before opening the database. In
// particular a misspelled --preview must never fall through to a write.
var flags = map[string]string{
	"help": "", "version": "", "init": "trust", "doctor": "", "trust": "digest=", "clean": "", "upgrade": "",
	"status": "watch mine", "board": "watch once", "events": "after= limit= watch", "inbox": "ack= after= limit=",
	"task":  "owner= goal= acceptance= collaborator= path= check= needs= question= to=",
	"start": "new client=", "stop": "", "read": "", "claim": "resource= review generation=",
	"renew": "generation= resource=", "release": "generation= resource=", "handoff": "to= note=", "done": "",
	"quick": "resource=", "next": "mine", "explain": "", "review": "task=",
	"diff": "task= mine live stat", "show": "stat", "history": "task= limit= before=",
	"checkpoint": "preview apply= message= request-id=",
	"depends":    "via= preview apply= request-id=", "restore": "preview apply= request-id=",
	"restack": "preview apply= request-id=",
	"recover": "apply= preview", "reconcile": "preview apply= request-id=",
	"check": "task= workspace each stack= wait final checkpoint= export=",
	"jobs":  "limit= after=", "wait": "", "cancel": "", "logs": "offset= limit=", "receipt": "", "run": "",
	"export":  "task= dest= branch= preview apply= request-id=",
	"publish": "task= export= remote= branch= preview apply= request-id=",
	"hook":    "", "hooks": "", "add": "", "remove": "", "install": "", "uninstall": "keep-binary", "launch": "",
}
var valueFlags = map[string]bool{}

func init() {
	for _, f := range flags {
		for _, k := range strings.Fields(f) {
			name := strings.TrimSuffix(k, "=")
			if b, ok := valueFlags[name]; ok && b != (name != k) {
				panic("inconsistent flag " + k)
			}
			valueFlags[name] = name != k
		}
	}
	valueFlags["as"] = true
	valueFlags["session"] = true
	valueFlags["json"] = false
}
func parse(args []string) (options, error) {
	if help, ok := helpRequest(args); ok {
		return help, nil
	}
	o := options{flags: map[string][]string{}}
	for i := 0; i < len(args); i++ {
		token := args[i]
		if !utf8.ValidString(token) {
			return o, bad("arguments must be UTF-8")
		}
		if token == "--" {
			// An empty shell array after -- must not turn a scoped save,
			// lease operation or installation into its broader default.
			if i+1 == len(args) && len(o.pos) == 0 && !o.has("resource") {
				switch o.cmd {
				case "checkpoint", "release", "renew":
					return o, o.syntax("empty file selection after --. List exact files, or omit -- to use the default selection")
				case "add", "remove", "install", "uninstall":
					return o, o.syntax("empty client selection after --")
				}
			}
			if o.cmd == "launch" {
				o.tail = args[i+1:]
			} else {
				for _, literal := range args[i+1:] {
					if !utf8.ValidString(literal) {
						return o, bad("arguments must be UTF-8, including names after --")
					}
				}
				o.pos = append(o.pos, args[i+1:]...)
			}
			break
		}
		switch token {
		case "-m":
			token = "--message"
		case "--version":
			if o.cmd != "" {
				return o, bad("--version is a separate command. Use -- before a literal --version argument")
			}
			o.cmd = "version"
			continue
		}
		if strings.HasPrefix(token, "-") {
			if !strings.HasPrefix(token, "--") {
				return o, o.syntax("unknown option %s. Use -- before a filename beginning with '-'", display(token))
			}
			k, v, has := strings.Cut(token[2:], "=")
			take, ok := valueFlags[k]
			if !ok {
				return o, o.syntax("unknown option --%s", display(k))
			}
			if take {
				if !has {
					i++
					// A bare -preview after -m must not become the message
					// authorizing a checkpoint. Use --message=... for literals.
					if i == len(args) || strings.HasPrefix(args[i], "--") || args[i] == "-m" ||
						k == "message" && strings.HasPrefix(args[i], "-") {
						return o, o.valueError(k)
					}
					v = args[i]
				}
				if v == "" || !utf8.ValidString(v) {
					return o, o.valueError(k)
				}
			} else if has {
				return o, o.syntax("--%s takes no value", k)
			}
			if o.has(k) && !slices.Contains([]string{"path", "check", "needs", "collaborator", "resource"}, k) {
				return o, o.syntax("repeated --%s", k)
			}
			o.flags[k] = append(o.flags[k], v)
		} else if o.cmd == "" {
			if token == "" {
				return o, bad("empty command. Run atc help for available commands")
			}
			o.cmd = token
		} else {
			o.pos = append(o.pos, token)
		}
	}
	if o.cmd == "" {
		o.cmd = "help"
	}
	allowed, ok := flags[o.cmd]
	if !ok {
		return o, bad("unknown command %q. See atc help", o.cmd)
	}
	words := strings.Fields(strings.ReplaceAll(allowed, "=", "") + " as json session")
	for k := range o.flags {
		if !slices.Contains(words, k) {
			return o, o.syntax("unexpected --%s for %s", k, o.cmd)
		}
	}
	for _, k := range []string{"as", "session", "request-id"} {
		if o.has(k) && !safeLabel(o.get(k)) {
			return o, bad("invalid --%s", k)
		}
	}
	if o.get("request-id") == "init" {
		return o, bad("request id 'init' is reserved")
	}
	if o.cmd == "task" {
		if err := validateTaskOptions(o); err != nil {
			return o, err
		}
	}
	if o.has("watch") && o.has("once") {
		return o, bad("choose atc board --once for a snapshot or atc board --watch to follow")
	}
	if o.has("apply") {
		if o.has("preview") {
			return o, o.syntax("choose --preview or --apply PLAN")
		}
		plan, err := reviewedPlan(o.get("apply"))
		if err != nil {
			return o, err
		}
		o.flags["apply"][0] = plan
	}
	return o, nil
}
func first(nonempty ...string) string {
	for _, s := range nonempty {
		if s != "" {
			return s
		}
	}
	return ""
}

func Main(args []string) int {
	o, err := parse(args)
	asJSON := o.has("json")
	if err != nil {
		// A filename or a forwarded client option cannot change the
		// CLI error protocol, even if parsing stopped at an earlier flag.
		if end := slices.Index(args, "--"); end >= 0 {
			args = args[:end]
		}
		return output(nil, err, asJSON || slices.Contains(args, "--json"))
	}
	if o.cmd == "hook" {
		return hook(o)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return output(nil, err, asJSON)
	}
	if o.cmd == "board" && !o.has("once") {
		o.flags["watch"] = []string{"1"}
	}
	for {
		m, err := command(cwd, o)
		if !asJSON && o.has("watch") && o.cmd != "events" && isTerminal(os.Stdout) {
			fmt.Print("\033[H\033[2J")
		}
		code := output(m, err, asJSON)
		if code != 0 || !o.has("watch") {
			return code
		}
		time.Sleep(o.advanceWatch(m))
	}
}
func (o *options) advanceWatch(m M) time.Duration {
	if o.cmd == "events" {
		o.flags["after"] = []string{fmt.Sprint(m["after"])}
		if m["more"] == true {
			return 0
		}
	}
	return time.Second
}
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
func command(cwd string, o options) (M, error) {
	switch o.cmd {
	case "help":
		return helpFor(o.pos, o.get("as"))
	case "version":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
		return M{"binary_version": Version, "schema": schemaVersion, "_text": "atc " + Version + "\n"}, nil
	case "doctor":
		if err := o.count(0, 0); err != nil {
			return nil, err
		}
		return doctor(cwd)
	case "hooks":
		if err := o.count(1, 1); err != nil {
			return nil, err
		}
		doc, err := clients.Hooks(o.pos[0])
		if err != nil {
			return nil, err
		}
		return M{"config": doc, "_text": string(doc)}, nil
	case "install", "uninstall":
		// An explicit host keeps the original project-only meaning.
		// Only the no-host form can change a user installation.
		if len(o.pos) == 0 {
			if o.has("as") || o.has("session") {
				return nil, bad("user installation takes no worker or session. For this project use atc add HOST or atc remove")
			}
			return userInstall(o)
		}
		if o.has("keep-binary") {
			return nil, bad("use atc uninstall --keep-binary without a host, or atc remove HOST for project files")
		}
		fallthrough
	case "add", "remove":
		return projectInstall(cwd, o)
	}
	a, err := discover(cwd)
	if err != nil {
		return nil, err
	}
	defer a.close()
	a.json = o.has("json")
	a.worker = first(o.get("as"), os.Getenv("ATC_AGENT"), "lead")
	a.session = first(o.get("session"), os.Getenv("ATC_SESSION"))
	if !safeLabel(a.worker) {
		return nil, bad("invalid worker label")
	}
	switch o.cmd {
	case "init":
		if err = o.count(0, 0); err != nil {
			return nil, err
		}
		return a.init(o.has("trust"))
	case "upgrade":
		if err = o.count(0, 0); err != nil {
			return nil, err
		}
		return a.upgrade()
	case "status", "board", "next", "explain", "review":
		a.queryOnly = true
		if err = a.open(); err != nil {
			return nil, err
		}
		return a.status(o)
	case "logs":
		a.queryOnly = true
	}
	if err = a.open(); err != nil {
		return nil, err
	}
	switch o.cmd {
	case "trust":
		if err = o.count(0, 0); err != nil {
			return nil, err
		}
		if !o.has("digest") {
			return nil, bad("use atc doctor to inspect the policy, then atc trust --digest HASH")
		}
		return a.trust(o.get("digest"))
	case "clean":
		if err = o.count(0, 0); err != nil {
			return nil, err
		}
		return a.clean()
	case "launch":
		if err = o.count(1, 1); err != nil {
			return nil, err
		}
		if a.json {
			return nil, bad("launch uses the native client terminal")
		}
		return M{"_text": ""}, clients.Launch(a.repo.Root, o.pos[0], a.worker, o.tail)
	case "events", "inbox":
		return a.events(o)
	case "task", "start", "done", "handoff", "stop":
		return a.taskCommand(o)
	case "read", "claim", "release", "renew", "quick":
		return a.editCommand(o)
	case "diff", "show", "history":
		return a.inspect(o)
	case "checkpoint", "depends", "restack", "restore", "reconcile":
		return a.historyCommand(o)
	case "recover":
		return a.recover(o)
	case "check", "jobs", "wait", "logs", "cancel", "run", "receipt":
		return a.checkCommand(o)
	case "export", "publish":
		return a.deliver(o)
	}
	return nil, bad("unknown command")
}

// Project integrations only need the checkout root. In particular,
// removal must still work before init or after moving private state.
func projectInstall(cwd string, o options) (M, error) {
	if err := o.count(0, 1); err != nil {
		return nil, err
	}
	host := "all"
	if len(o.pos) != 0 {
		host = o.pos[0]
	}
	repo, err := gitstore.Discover(cwd)
	if err != nil {
		return nil, missing("discover checkout: %v", err)
	}
	remove := o.cmd == "remove" || o.cmd == "uninstall"
	result, err := clients.Install(repo.Root, host, remove)
	if err != nil {
		return nil, err
	}
	return M{"scope": "project", "client": host, "changes": result}, nil
}

func userInstall(o options) (M, error) {
	remove := o.cmd == "uninstall"
	changes, err := clients.InstallUser(remove, o.has("keep-binary"))
	m := M{"scope": "user", "changed": changes.Changed}
	if err != nil {
		return m, err
	}
	if changes.Binary != "" {
		m["binary"] = changes.Binary
	}
	var out strings.Builder
	for _, file := range changes.Changed {
		if remove {
			fmt.Fprintf(&out, "Removed %s\n", display(file))
		} else {
			fmt.Fprintf(&out, "Installed %s\n", display(file))
		}
	}
	if remove {
		if changes.Binary != "" {
			fmt.Fprintf(&out, "Removed %s\n", display(changes.Binary))
		}
		out.WriteString("Project integrations and private history are unchanged.\n")
	} else {
		out.WriteString("atc-setup is available to Codex, Claude Code, Droid and Antigravity. In a new session, say \"setup this project to use atc\".\n")
	}
	m["_text"] = out.String()
	return m, nil
}
func output(m M, err error, asJSON bool) int {
	code := exit(err)
	if m == nil {
		m = M{}
	}
	human, custom := m["_text"].(string)
	notice, _ := m["_notice"].(string)
	delete(m, "_text")
	delete(m, "_notice")
	if asJSON {
		m["version"] = 1
		m["ok"] = err == nil
		if err != nil {
			m["error"] = M{"kind": kinds[code], "message": err.Error(), "exit": code}
		}
		if e := json.NewEncoder(os.Stdout).Encode(m); e != nil {
			return internal
		}
		return code
	}
	if custom {
		if _, e := io.WriteString(os.Stdout, human); e != nil {
			return internal
		}
	} else if len(m) != 0 {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if e := enc.Encode(m); e != nil {
			return internal
		}
	}
	if notice != "" {
		if _, e := io.WriteString(os.Stderr, notice); e != nil {
			return internal
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "atc:", err)
	}
	return code
}

const help = `atc [--json] [--as WORKER] [--session ID] COMMAND [OPTIONS]
Use atc help COMMAND or atc COMMAND --help for examples.
Use atc help setup, atc help worker or atc help lead for the bundled guides.

Setup        doctor | init [--trust] | trust --digest HASH | upgrade | clean
Lead         task add NAME [--owner W] [--goal TEXT] [--acceptance TEXT] [--question TEXT]
               [--collaborator W] [--path FILE_OR_DIR] [--check PROFILE] [--needs TASK]
             task list | task assign ID --to W | task note ID TEXT [--to W]
             task ask ID TEXT (blocks work) | task answer ID TEXT (unblocks)
             status [--watch] [--mine] | board [--once] | next [--mine] | explain ID
Worker       start TASK [--new] [--client NAME] | read FILE | done
             claim [--review] [--generation N] [FILE...] [--resource NAME]
             renew [FILE...] [--resource NAME] [--generation N] | quick [--resource NAME]
             release [FILE...] [--resource NAME] [--generation N] | stop
             handoff TASK --to W [--note TEXT] | inbox [--after SEQ] [--limit N] | inbox --ack SEQ
Inspect      diff [--mine | --task ID [--live]] [--stat] [FILE...]
             history [--task ID] [--before TASK.N] [--limit N]
             show TASK.N [--stat] | review [--task ID]
             events [--after SEQ] [--limit N] [--watch]
History      checkpoint [FILE...] --preview
             checkpoint [FILE...] -m MESSAGE [--apply PLAN] [--request-id ID]
             depends UPPER LOWER [--via LOWER.N] | restack PARENT...
             restore TASK.N | reconcile | recover
Evidence     check PROFILE [--task ID | --workspace | --each | --stack ID |
               --checkpoint TASK.N | --export ID] [--wait] [--final]
             jobs [--after JOB] [--limit N] | wait REQUEST | cancel REQUEST
             receipt REQUEST | logs REQUEST [--offset N] [--limit N] | run
Delivery     export --task ID [--dest PATH] [--branch NAME]
             publish (--task ID | --export ID) [--remote NAME] [--branch NAME]
User         install | uninstall [--keep-binary]
Project      hooks HOST | add [HOST] | remove [HOST] | launch HOST -- ARGS
             HOST is codex, claude, droid or agy. Add and remove default to all.

Read one file per call. Claim exact files together before editing.
Put -- after all options and before filenames starting with a dash.
When selecting files after --, supply at least one name.
Use diff --mine to review live edits. Use done without an ID for the active task.
Checkpoint releases the included claims. Use status --mine to see what remains.
Use --preview then --apply PLAN or --apply @FILE for reviewed operations.
Use --final only on a workspace or export check.
All checkpoints are private. Checks require a trusted atc.toml.
`
