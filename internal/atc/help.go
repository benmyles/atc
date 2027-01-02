package atc

import (
	"fmt"
	"slices"
	"strings"

	"github.com/benmyles/atc/skills"
)

// Help must be read-only even beside an incomplete or mistaken command.
// A literal option value can use --message=-h. Arguments after -- belong
// to the selected command or to the child client.
func helpRequest(args []string) (options, bool) {
	o := options{cmd: "help", flags: map[string][]string{}}
	request := false
	for i := 0; i < len(args); i++ {
		t := args[i]
		if t == "--" {
			break
		}
		switch t {
		case "-h", "--help":
			request = true
		case "--json":
			o.flags["json"] = []string{""}
		default:
			if strings.HasPrefix(t, "-") {
				name, value, has := strings.Cut(strings.TrimPrefix(t, "--"), "=")
				if !has && (t == "-m" || valueFlags[name]) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
					value = args[i]
				}
				if name == "as" {
					o.flags["as"] = append(o.flags["as"], value)
				}
				continue
			}
			if len(o.pos) == 0 && t == "help" {
				request = true
				continue
			}
			if len(o.pos) == 0 || len(o.pos) == 1 && o.pos[0] == "task" {
				o.pos = append(o.pos, t)
			}
		}
	}
	// Help is available even when a command is malformed. Only use an
	// unambiguous, valid explicit label in examples. Never copy a session ID.
	if labels := o.flags["as"]; len(labels) != 1 || !safeLabel(labels[0]) {
		delete(o.flags, "as")
	}
	return o, request
}

var taskFlags = map[string]string{
	"add":    "owner goal acceptance collaborator path check needs question",
	"list":   "",
	"assign": "to owner",
	"note":   "to",
	"ask":    "",
	"answer": "",
}

// Some task operations are top-level commands. Guide mistaken nested
// calls to the right topic without dispatching an alternative action.
func taskTopic(sub string) string {
	if _, ok := taskFlags[sub]; ok {
		return "task " + sub
	}
	switch sub {
	case "start", "done":
		return sub
	case "show", "status":
		return "explain"
	}
	return "task"
}

// Keep rejected commands tied to the same syntax as --help. Show the
// explicit worker when known, without copying session IDs or free text.
func (o options) syntax(format string, args ...any) error {
	reason := fmt.Sprintf(format, args...)
	topic := o.cmd
	if topic == "task" && len(o.pos) > 0 {
		topic = taskTopic(o.pos[0])
	}
	entry, ok := commandHelp[topic]
	if !ok {
		return bad("%s. See atc help", reason)
	}
	atc := "atc"
	if topic != "hook" {
		if worker := o.get("as"); safeLabel(worker) {
			atc += " --as " + worker
		}
		if o.has("session") {
			atc += " --session ID"
		}
	}
	switch topic {
	case "install", "uninstall":
		project := "add"
		if topic == "uninstall" {
			project = "remove"
		}
		return bad("%s. For this project use atc %s HOST once per client. For user-level changes see atc help %s", reason, project, topic)
	case "task list":
		if o.has("mine") {
			return bad("%s. See your assignments with %s status --mine", reason, atc)
		}
	case "task add":
		if len(o.pos) > 2 {
			return bad("%s. Quote a multiword name as one argument. Repeat --path for each planning path. See atc help task add", reason)
		}
	case "start":
		return bad("%s. Find your task ID with %s next --mine, then use %s start TASK", reason, atc, atc)
	case "done":
		return bad("%s. Confirm your active task with %s status --mine, then use %s done without a task ID", reason, atc, atc)
	case "read":
		return bad("%s. Read one file per call with %s read FILE. Claim files together with %s claim FILE... or use claim --review FILE... for reviewed drafts", reason, atc, atc)
	case "status":
		if o.has("task") || len(o.pos) > 0 {
			return bad("%s. For one task use atc explain ID. For your assignments use %s status --mine", reason, atc)
		}
	case "wait", "cancel", "logs", "receipt":
		return bad("%s. Use %s %s with the request ID from atc check", reason, atc, entry.usage)
	}
	return bad("%s. Use %s %s. See atc help %s", reason, atc, entry.usage, topic)
}

func (o options) valueError(k string) error {
	if o.cmd != "" && k != "as" && k != "session" && !slices.Contains(strings.Fields(flags[o.cmd]), k+"=") {
		return o.syntax("unexpected --%s for %s", k, o.cmd)
	}
	switch k {
	case "task", "stack", "needs":
		return bad("use --%s ID with a positive task number from atc task list", k)
	case "apply":
		return bad("--apply needs the full reviewed plan ID or @FILE containing the saved preview")
	case "message":
		return bad("use -m MESSAGE with nonempty UTF-8 text or --message=VALUE for text starting with a dash. Use --preview to inspect without saving")
	case "note", "goal", "acceptance", "question", "path":
		return bad("--%s needs a nonempty UTF-8 value. Use --%s=VALUE for a literal flag", k, k)
	}
	return o.syntax("--%s needs a nonempty UTF-8 value", k)
}

func validateTaskOptions(o options) error {
	if len(o.pos) == 0 {
		return o.syntax("choose a task command")
	}
	sub := o.pos[0]
	names, ok := taskFlags[sub]
	if !ok {
		return o.syntax("unknown task command %q", sub)
	}
	if sub == "add" && o.has("to") {
		return bad("use atc task add NAME --owner WORKER. Use --to when assigning an existing task")
	}
	if sub == "assign" && o.has("to") && o.has("owner") {
		return bad("specify one owner with atc task assign ID --to WORKER")
	}
	allowed := strings.Fields(names + " as session json")
	for k := range o.flags {
		if !slices.Contains(allowed, k) {
			return o.syntax("unexpected --%s for task %s", k, sub)
		}
	}
	return nil
}

type helpEntry struct{ usage, description string }

const approvalHelp = "Review --preview --json first. PLAN is the full 64-character top-level plan value or @FILE containing the saved preview. A changed plan needs a fresh review."

var commandHelp = map[string]helpEntry{
	"version": {"version", "Print the installed CLI version."},
	"doctor":  {"doctor", "Check Git, Git LFS media, checkout state and configuration. Inspect the policy before authorizing project commands."},
	"init":    {"init [--trust]", "Import this checkout privately. Use --trust only for a policy you have reviewed."},
	"trust":   {"trust --digest HASH", "Authorize the exact reviewed atc.toml digest reported by atc doctor."},
	"upgrade": {"upgrade", "Upgrade the initialized project's local state after installing a new ATC binary."},
	"clean":   {"clean", "Clean eligible ATC verification state. Private task history is retained."},
	"task": {"task (add | list | assign | note | ask | answer)",
		"Create work with atc task add NAME --owner W1. Find IDs with atc task list and inspect one with atc explain ID.\n" +
			"Use atc --as W1 start ID to begin and atc --as W1 done to finish the active task.\n" +
			"Use task note ID TEXT for updates. Quote multiword names and messages as one argument.\n" +
			"Use task ask only to block work until task answer. See atc help task add for planning options."},
	"task add": {"task add NAME [--owner W] [--collaborator W] [--path FILE_OR_DIR] [--goal TEXT] [--acceptance TEXT] [--needs ID] [--check PROFILE] [--question TEXT]",
		"Example   atc task add port --owner lead --collaborator W1 --collaborator W2 --path port/\n" +
			"Repeat --collaborator, --path, --needs or --check. Paths are planning hints only.\n" +
			"Use a trailing slash for a new directory. Claim individual files before edits.\n" +
			"Use the returned task ID with start. An open --question blocks work."},
	"task list":   {"task list", "List task IDs, owners, collaborators, goals and prerequisites. Use atc explain ID for next steps."},
	"task assign": {"task assign ID --to WORKER", "Set the owner of an existing task. Use handoff for passing drafts and a note."},
	"task note": {"task note ID TEXT [--to WORKER]",
		"Send a nonblocking update to other task members. On a solo task, specify a recipient to send an inbox notice.\n" +
			"Use --to with the exact, case-sensitive worker label. The default lead label is lowercase.\n" +
			"Example   atc --as W1 task note 2 \"Interfaces ready\" --to lead"},
	"task ask":    {"task ask ID TEXT", "Blocks work on this task until task answer ID TEXT. Use task note ID TEXT for a nonblocking question or update."},
	"task answer": {"task answer ID TEXT", "If authorized, resolve the open question before starting. Use atc --as W1 task answer 2 TEXT. An inbox acknowledgement leaves the question open. Use task note ID TEXT for a routine reply."},
	"start": {"start TASK [--new] [--client NAME]", "If a question is open, read atc --as W1 inbox before starting. Only answer it when authorized.\n" +
		"Example   atc --as W1 start 2\nSee your session, claims, drafts and next steps. Keep using --as W1. For an explicit binding, pass --session ID.\nRead drafts marked for review before claim --review. Release active claims before changing tasks or using --new."},
	"read": {"read FILE",
		"Read and record one file per call. For a handoff, inspect each draft, then reclaim the group together.\n" +
			"  atc --as W1 read src/main.go\n" +
			"  atc --as W1 read src/main_test.go\n" +
			"  atc --as W1 claim --review src/main.go src/main_test.go\n" +
			"Use -- before a filename starting with a dash. A missing file gives an absence notice on stderr or absent=true in JSON.\n" +
			"An empty file prints no bytes. Non-UTF-8 files use content_base64 in JSON. Git LFS files over 64 MiB return the pointer or content_omitted=true with lfs metadata in JSON."},
	"claim": {"claim [--review] [--generation N] [FILE...] [--resource NAME]",
		"Example   atc --as W1 claim src/main.go src/main_test.go\n" +
			"Reserve exact files together before editing, including both ends of moves. Name new files before creating them.\n" +
			"For drafts needing review, run atc --as W1 read FILE once per path, inspect each one, then use claim --review FILE... for the group.\n" +
			"Claim a named resource to coordinate a shared generator."},
	"release": {"release [FILE...] [--resource NAME] [--generation N]",
		"End the selected claims. Without a selection, release all your matching claims. Changed files remain drafts.\n" +
			"A checkpoint already releases the files it captures. Use status --mine before releasing anything else.\n" +
			"To leave one file as a draft and free a reservation together, use atc --as W1 release src/main.go --resource build."},
	"renew": {"renew [FILE...] [--resource NAME] [--generation N]", "Extend active leases. Without a selection, renew all your matching claims. Use status --mine to inspect remaining time.\nExample   atc --as W1 renew --resource schema"},
	"stop":  {"stop", "Release your active claims and stop the current session. Changes remain available for review. Wait for quick commands holding named resources to finish first."},
	"handoff": {"handoff TASK --to WORKER [--note TEXT]", "Finish only the work you want to save. Checkpoint those exact files and release your other claims, including resources.\n" +
		"Example   atc --as W1 handoff 2 --to Finisher --note \"Review the remaining draft\"\n" +
		"The recipient should start TASK, read one draft per call and claim --review FILE... together. See atc help read."},
	"done": {"done",
		"Example   atc --as W1 done\n" +
			"Confirm the active task with atc --as W1 status --mine. The done command takes no task ID.\n" +
			"Checkpoint edits and resolve all claims and drafts on the task first. Coordinate with collaborators. Verification is separate."},
	"quick": {"quick [--resource NAME]", "Run the trusted quick command on live files. This gives immediate feedback. Use check for retained evidence."},
	"diff": {"diff [--mine | --task ID [--live]] [--stat] [FILE...]",
		"Use atc --as W1 diff --mine for your claimed edits and drafts. Plain diff shows all live changes.\n" +
			"Use atc --as W1 diff --mine --stat for paths and line counts. Review the full diff before checkpointing.\n" +
			"Moved draft notices name both paths on stderr or in JSON moves. The patch shows net changes.\n" +
			"Use diff --task 2 --live for the task's edits before a checkpoint. Use diff --task 2 for its saved contribution."},
	"history": {"history [--task ID] [--before TASK.N] [--limit N]", "List local checkpoints, newest first. Use atc history --task 2 to find labels such as 2.1 for atc show. If more is true, pass before to --before for the next page."},
	"show":    {"show TASK.N [--stat]", "Example   atc show 2.1\nInspect the checkpoint relative to its preceding revision. Use --stat for paths and line counts."},
	"checkpoint": {"checkpoint [FILE...] (--preview | -m MESSAGE [--apply PLAN]) [--request-id ID]",
		"Review live edits with diff --mine. Without file arguments, include changed files in your active claims.\n" +
			"Include both paths of a moved draft. A source back at baseline is checked and released with the destination.\n" +
			"\nWith local authorization, save a private checkpoint in one step.\n" +
			"  atc --as W1 checkpoint src/main.go -m \"Fix startup\"\n" +
			"Use --message=VALUE for messages starting with a dash.\n" +
			"\nFor two-step approval, save the preview outside the checkout.\n" +
			"  atc --as W1 checkpoint src/main.go --preview --json\n" +
			"Review the preview. After approval, apply it with the same file selection.\n" +
			"  atc --as W1 checkpoint src/main.go -m \"Fix startup\" --apply @FILE\n" +
			"Replace FILE with the saved preview path or replace @FILE with the full 64-character top-level plan ID.\n" +
			"A stale plan needs a fresh diff and preview. Captured claims end automatically. Check status --mine for remaining claims."},
	"depends": {"depends UPPER LOWER [--via LOWER.N] (--preview | --apply PLAN) [--request-id ID]", "Restack UPPER on LOWER. Use --via only for a reviewed intermediate step through a newer checkpoint already carried by a sibling. The stack remains outdated until the current parent is incorporated. " + approvalHelp},
	"restack": {"restack PARENT... (--preview | --apply PLAN) [--request-id ID]", "Move outdated checkpointed descendants to their existing parents together. If branches block each other, name each disjoint parent in the same preview. Review every source, path and resulting tree. The combined tree must be unchanged. " + approvalHelp},
	"restore": {"restore TASK.N (--preview | --apply PLAN) [--request-id ID]", "Append a new checkpoint restoring one earlier task revision. Do not edit the live files manually.\n" +
		"Find the checkpoint label with atc history --task 2. Inspect atc show 2.1, then atc restore 2.1 --preview --json.\n" +
		"Restore requires matching ancestry, clean selected paths and one Linux mount for state and destinations. Separate bind mounts can prevent it.\n" +
		"To check an old revision without changing files use atc check PROFILE --checkpoint 2.1 --wait.\n" + approvalHelp},
	"reconcile": {"reconcile (--preview | --apply PLAN) [--request-id ID]", "Inspect external drift and preserve protected changes. " + approvalHelp},
	"recover":   {"recover [--preview | --apply PLAN]", "Inspect interrupted work before deciding whether to resume or retire it. " + approvalHelp},
	"check": {"check PROFILE [--task ID | --stack ID | --each | --workspace | --checkpoint TASK.N | --export ID] [--wait] [--final]",
		"Run a trusted [checks.NAME] profile on a pinned revision. Use atc quick for [quick] on live files.\n" +
			"The default target is the integrated workspace.\n" +
			"Example   atc check all --task 2 --wait\n" +
			"Use the task number from atc task list. Use --checkpoint 2.1 for a specific revision from atc history.\n" +
			"Use --export ID with the top-level export value from a completed export.\n" +
			"PROFILE is one configured check name. Use atc explain ID for the task and atc doctor for the configured profiles.\n" +
			"Run a separate check for each required profile. The name all selects [checks.all] only.\n" +
			"Use the returned request ID for wait, receipt, logs or cancel. Several requests can share a job.\n" +
			"Use --each for separate task checks. Use --final only for workspace or export. It waits for completion.\n" +
			"Resolve drafts and claims before atc check all --workspace --final."},
	"jobs":    {"jobs [--limit N] [--after JOB]", "Show running jobs first. To list all jobs by increasing ID start with --after 0, then pass after to --after. Use wait_request to wait for active work. Use the request ID from check for receipt, cancel or logs."},
	"wait":    {"wait REQUEST", "Wait for a check request and report its outcome."},
	"logs":    {"logs REQUEST [--offset BYTES] [--limit BYTES]", "Stream retained output. Offsets start at zero. JSON pages are at most 64 MiB. Use next_offset for more and log_base64 for non-UTF-8 data."},
	"cancel":  {"cancel REQUEST", "Cancel this request. A shared execution may still have other requesters."},
	"receipt": {"receipt REQUEST", "Inspect a request's pinned result, validation and current applicability."},
	"run":     {"run", "Drain retained verification jobs using the current trusted environment."},
	"status":  {"status [--mine] [--watch]", "Use atc --as W1 status --mine for your active task and assignments. Use atc explain ID for one task. --watch keeps running. Reading status leaves notices unread."},
	"board":   {"board [--once | --watch]", "Use atc board --once in a tool call. The default continuously refreshes a terminal pane."},
	"next":    {"next [--mine]", "Prioritize unblocked tasks. Use atc --as W1 next --mine to see actions for your own assignments."},
	"explain": {"explain ID", "Inspect a task's dependencies, open questions, draft status and verification evidence."},
	"review":  {"review [--task ID]", "Review recorded task contributions and applicability. Use diff --mine to see your live edits."},
	"events":  {"events [--after SEQ] [--limit N] [--watch]", "Read the event stream after a sequence number. If more is true, continue with --after and the returned after cursor. --watch continues until interrupted."},
	"inbox": {"inbox [--after SEQ] [--limit N] | inbox --ack SEQ", "Read unread notices for your worker label. If more is true, pass after as --after SEQ and repeat the same --limit.\n" +
		"Use the event sequence with inbox --ack SEQ. This acknowledges only that notice."},
	"export": {"export --task ID [--dest PATH] [--branch NAME] (--preview | --apply PLAN) [--request-id ID]",
		"Create a separate local review checkout with authorization. For --dest choose a new absolute path outside all checkouts and Git stores.\n" +
			"Review lfs_objects copied to the ordinary Git LFS cache. " + approvalHelp + "\n" +
			"Use the completed export's top-level export value with atc check PROFILE --export ID --wait."},
	"publish": {"publish (--task ID | --export ID) [--remote NAME] [--branch NAME] (--preview | --apply PLAN) [--request-id ID]",
		"Use --task ID for the latest recorded export of a task or --export ID for a specific completed export.\n" +
			"Publication requires explicit authorization for the remote and branch. Review lfs_objects uploaded before the ref update. " + approvalHelp},
	"hooks":     {"hooks HOST", "Print project hooks for review. See atc help add to configure a project."},
	"install":   {"install", "Install the personal atc-setup skill for Codex, Claude Code, Droid and Antigravity. Works outside a project. See atc help setup. For project hooks use atc add HOST. The older install HOST spelling still works."},
	"uninstall": {"uninstall [--keep-binary]", "Remove user-level ATC skills and matching standalone hooks, then this atc executable. Use --keep-binary for package-managed installs. Project files, history and drafts are preserved. The older uninstall HOST spelling is a project-only alias for remove HOST."},
	"add":       {"add [HOST]", "Add reviewed project hooks and role skills for all clients or one of codex, claude, droid or agy. Inspect atc hooks HOST first. See atc help setup for project configuration."},
	"remove":    {"remove [HOST]", "Remove matching project hooks and role skills for all clients or one of codex, claude, droid or agy. Keep atc.toml, private history, drafts, user skills and the executable."},
	"launch":    {"launch HOST -- ARGS", "Launch a client with your ATC worker identity. Place client arguments after --."},
	"hook":      {"hook HOST", "Client hook entry point. Use atc hooks HOST for the supported protocol."},
}

func helpFor(topic []string, worker string) (M, error) {
	if len(topic) == 0 || topic[0] == "help" {
		return M{"help": help, "_text": help}, nil
	}
	key := strings.Join(topic, " ")
	// Return the exact installed bytes for comparison, independently
	// of any checkout, project state or client settings.
	if key == "lead" || key == "worker" || key == "setup" {
		doc, err := skills.Files.ReadFile("atc-" + key + "/SKILL.md")
		if err != nil {
			return nil, err
		}
		return M{"topic": key, "usage": "help " + key, "help": string(doc), "_text": string(doc)}, nil
	}
	entry, ok := commandHelp[key]
	if !ok {
		if len(topic) == 2 && topic[0] == "task" {
			return nil, bad("unknown help topic %q. See atc help %s", key, taskTopic(topic[1]))
		}
		return nil, bad("unknown help topic %q. Run atc help for available commands", key)
	}
	prefix := "atc [--json] [--as WORKER] [--session ID]"
	switch key {
	case "install", "uninstall":
		prefix = "atc [--json]"
	case "launch":
		prefix = "atc [--as WORKER] [--session ID]"
	case "hook":
		prefix = "atc"
	}
	description := entry.description
	if worker != "" {
		description = strings.ReplaceAll(description, "--as W1", "--as "+worker)
		if key == "task note" && strings.EqualFold(worker, "lead") {
			description = strings.ReplaceAll(description, "--to lead", "--to W2")
		}
		if key == "handoff" && worker == "Finisher" {
			description = strings.ReplaceAll(description, "--to Finisher", "--to W2")
		}
	}
	text := fmt.Sprintf("%s %s\n\n%s\n", prefix, entry.usage, description)
	return M{"topic": key, "usage": entry.usage, "help": text, "_text": text}, nil
}
