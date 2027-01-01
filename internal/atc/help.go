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
				name, _, has := strings.Cut(strings.TrimPrefix(t, "--"), "=")
				if !has && (t == "-m" || valueFlags[name]) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++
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

func validateTaskOptions(o options) error {
	if len(o.pos) == 0 {
		return bad("choose a task command. See atc help task")
	}
	sub := o.pos[0]
	names, ok := taskFlags[sub]
	if !ok {
		return bad("unknown task command %q. See atc help task", sub)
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
			return bad("unexpected --%s for task %s. See atc help task %s", k, sub, sub)
		}
	}
	return nil
}

type helpEntry struct{ usage, description string }

const approvalHelp = "Review --preview --json first. PLAN is its full 64-character ID or @FILE containing the saved preview. A changed plan needs a fresh review."

var commandHelp = map[string]helpEntry{
	"version": {"version", "Print the installed CLI version."},
	"doctor":  {"doctor", "Check Git, Git LFS media, checkout state and configuration. Inspect the policy before authorizing project commands."},
	"init":    {"init [--trust]", "Import this checkout privately. Use --trust only for a policy you have reviewed."},
	"trust":   {"trust --digest HASH", "Authorize the exact reviewed atc.toml digest reported by atc doctor."},
	"upgrade": {"upgrade", "Upgrade the initialized project's local state after installing a new ATC binary."},
	"clean":   {"clean", "Clean eligible ATC verification state. Private task history is retained."},
	"task": {"task (add | list | assign | note | ask | answer)",
		"Create work with atc task add NAME --owner W1. Use task note ID TEXT for updates.\n" +
			"Use task ask only to block work until task answer. See atc help task add for planning options."},
	"task add": {"task add NAME [--owner W] [--collaborator W] [--path FILE_OR_DIR] [--goal TEXT] [--acceptance TEXT] [--needs ID] [--check PROFILE] [--question TEXT]",
		"Example   atc task add port --owner lead --collaborator W1 --collaborator W2 --path port/\n" +
			"Repeat --collaborator, --path, --needs or --check. Paths are planning hints only.\n" +
			"Use a trailing slash for a new directory. Claim individual files before edits.\n" +
			"Use the returned task ID with start. An open --question blocks work."},
	"task list":   {"task list", "List task IDs, owners, collaborators, goals and prerequisites. Use atc explain ID for next steps."},
	"task assign": {"task assign ID --to WORKER", "Set the owner of an existing task. Use handoff for passing drafts and a note."},
	"task note": {"task note ID TEXT [--to WORKER]",
		"Send a nonblocking update to the other task members or one worker's inbox.\n" +
			"Example   atc --as W1 task note 2 \"Interfaces ready\" --to W2"},
	"task ask":    {"task ask ID TEXT", "Blocks work on this task until task answer ID TEXT. Use task note ID TEXT for a nonblocking question or update."},
	"task answer": {"task answer ID TEXT", "Resolve the task's open question. Use task note ID TEXT for a routine reply."},
	"start":       {"start TASK [--new] [--client NAME]", "Example   atc --as W1 start 2\nSee your session, claims, drafts and next steps. Keep using --as W1. For an explicit binding, pass --session ID.\nRead drafts marked for review before claim --review. Release active claims before changing tasks or using --new."},
	"read":        {"read FILE", "Read one file and record its version. A missing file gives an absence notice on stderr or absent=true in JSON. An empty file prints no bytes. Non-UTF-8 files use content_base64 in JSON. Git LFS files over 64 MiB return the pointer or content_omitted=true with lfs metadata in JSON. Repeat for each path before reclaiming a reviewed draft."},
	"claim": {"claim [--review] [--generation N] [FILE...] [--resource NAME]",
		"Example   atc --as W1 claim src/main.go src/main_test.go\n" +
			"Reserve exact files together before editing, including both ends of moves. Name new files before creating them.\n" +
			"If a draft needs review, read each file, inspect it, then use claim --review FILE... for the group.\n" +
			"Claim a named resource to coordinate a shared generator."},
	"release": {"release [FILE...] [--resource NAME] [--generation N]",
		"End the selected claims. Without a selection, release all your matching claims. Changed files remain drafts.\n" +
			"A checkpoint already releases the files it captures. Use status --mine before releasing anything else."},
	"renew":   {"renew [FILE...] [--resource NAME] [--generation N]", "Extend active leases. Without a selection, renew all your matching claims. Use status --mine to inspect remaining time.\nExample   atc --as W1 renew --resource schema"},
	"stop":    {"stop", "Release your active claims and stop the current session. Changes remain available for review. Wait for quick commands holding named resources to finish first."},
	"handoff": {"handoff TASK --to WORKER --note TEXT", "Release your claims first. The recipient should start TASK, read the drafts and claim --review before editing."},
	"done":    {"done", "Mark your active task done after checkpointing edits and resolving outstanding claims and drafts. Verification is separate."},
	"quick":   {"quick [--resource NAME]", "Run the trusted quick command on live files. This gives immediate feedback. Use check for retained evidence."},
	"diff": {"diff [--mine | --task ID [--live]] [--stat] [FILE...]",
		"Use atc --as W1 diff --mine for your claimed edits and drafts. Plain diff shows all live changes.\n" +
			"Use atc --as W1 diff --mine --stat for paths and line counts. Review the full diff before checkpointing.\n" +
			"Moved draft notices name both paths on stderr or in JSON moves. The patch shows net changes.\n" +
			"Use diff --task 2 --live for the task's edits before a checkpoint. Use diff --task 2 for its saved contribution."},
	"history": {"history [--task ID] [--before TASK.N] [--limit N]", "List local checkpoints, newest first. If more is true, pass before to --before for the next page. Use atc show TASK.N for one recorded change."},
	"show":    {"show TASK.N [--stat]", "Example   atc show 2.1\nInspect the checkpoint relative to its preceding revision. Use --stat for paths and line counts."},
	"checkpoint": {"checkpoint [FILE...] (--preview | -m MESSAGE [--apply PLAN]) [--request-id ID]",
		"Review live edits with diff --mine. Without file arguments, include changed files in your active claims.\n" +
			"Include both paths of a moved draft. A source back at baseline is checked and released with the destination.\n" +
			"Preview   atc --as W1 checkpoint src/main.go --preview --json\n" +
			"Apply     atc --as W1 checkpoint src/main.go -m \"Fix startup\" --apply @FILE\n" +
			"Use the same file selection when applying. " + approvalHelp + "\n" +
			"With local authorization, checkpoint -m MESSAGE directly captures the current selection. Captured claims end automatically.\n" +
			"Check status --mine for leftover claims. Reclaim released drafts before checkpointing."},
	"depends":   {"depends UPPER LOWER [--via LOWER.N] (--preview | --apply PLAN) [--request-id ID]", "Restack UPPER on LOWER. Use --via only for a reviewed intermediate step through a newer checkpoint already carried by a sibling. The stack remains outdated until the current parent is incorporated. " + approvalHelp},
	"restack":   {"restack PARENT... (--preview | --apply PLAN) [--request-id ID]", "Move outdated checkpointed descendants to their existing parents together. If branches block each other, name each disjoint parent in the same preview. Review every source, path and resulting tree. The combined tree must be unchanged. " + approvalHelp},
	"restore":   {"restore TASK.N (--preview | --apply PLAN) [--request-id ID]", "Restore reviewed files as a new checkpoint. " + approvalHelp},
	"reconcile": {"reconcile (--preview | --apply PLAN) [--request-id ID]", "Inspect external drift and preserve protected changes. " + approvalHelp},
	"recover":   {"recover [--preview | --apply PLAN]", "Inspect interrupted work before deciding whether to resume or retire it. " + approvalHelp},
	"check": {"check PROFILE [--task ID | --stack ID | --each | --workspace | --checkpoint TASK.N | --export ID] [--wait] [--final]",
		"Run a trusted [checks.NAME] profile on a pinned revision. Use atc quick for [quick] on live files.\n" +
			"The default target is the integrated workspace.\n" +
			"Example   atc check all --task 2 --wait\n" +
			"Use --each for separate task checks. Use --final only for workspace or export. It waits for completion.\n" +
			"Resolve drafts and claims before atc check all --workspace --final."},
	"jobs":      {"jobs [--limit N] [--after JOB]", "Show running jobs first. To list all jobs by increasing ID start with --after 0, then pass after to --after. Use wait_request to wait for active work. Use the request ID from check for receipt, cancel or logs."},
	"wait":      {"wait REQUEST", "Wait for a check request and report its outcome."},
	"logs":      {"logs REQUEST [--offset BYTES] [--limit BYTES]", "Stream retained output. Offsets start at zero. JSON pages are at most 64 MiB. Use next_offset for more and log_base64 for non-UTF-8 data."},
	"cancel":    {"cancel REQUEST", "Cancel this request. A shared execution may still have other requesters."},
	"receipt":   {"receipt REQUEST", "Inspect a request's pinned result, validation and current applicability."},
	"run":       {"run", "Drain retained verification jobs using the current trusted environment."},
	"status":    {"status [--mine] [--watch]", "Use atc --as W1 status --mine for a single worker snapshot. --watch keeps running. Reading status leaves notices unread."},
	"board":     {"board [--once | --watch]", "Use atc board --once in a tool call. The default continuously refreshes a terminal pane."},
	"next":      {"next [--mine]", "Prioritize unblocked tasks. Use atc --as W1 next --mine to see actions for your own assignments."},
	"explain":   {"explain ID", "Inspect a task's dependencies, open questions, draft status and verification evidence."},
	"review":    {"review [--task ID]", "Review recorded task contributions and applicability. Use diff --mine to see your live edits."},
	"events":    {"events [--after SEQ] [--limit N] [--watch]", "Read the event stream after a sequence number. If more is true, continue with --after and the returned after cursor. --watch continues until interrupted."},
	"inbox":     {"inbox [--after SEQ] [--limit N] | inbox --ack SEQ", "Read unread notices for your worker label. If more is true, pass after as --after SEQ. Acknowledge one notice explicitly after handling it."},
	"export":    {"export --task ID [--dest PATH] [--branch NAME] (--preview | --apply PLAN) [--request-id ID]", "Create a separate local review checkout with authorization. Review lfs_objects copied to the ordinary Git LFS cache. " + approvalHelp},
	"publish":   {"publish (--task ID | --export ID) [--remote NAME] [--branch NAME] (--preview | --apply PLAN) [--request-id ID]", "Publication requires explicit authorization for the remote and branch. Review lfs_objects uploaded before the ref update. " + approvalHelp},
	"hooks":     {"hooks HOST", "Print project hooks for review. See atc help add to configure a project."},
	"install":   {"install", "Install the personal atc-setup skill for Codex, Claude Code, Droid and Antigravity. Works outside a project. See atc help setup. For project hooks use atc add HOST. The older install HOST spelling still works."},
	"uninstall": {"uninstall [--keep-binary]", "Remove user-level ATC skills and matching standalone hooks, then this atc executable. Use --keep-binary for package-managed installs. Project files, history and drafts are preserved. The older uninstall HOST spelling is a project-only alias for remove HOST."},
	"add":       {"add [HOST]", "Add reviewed project hooks and role skills for all clients or one of codex, claude, droid or agy. Inspect atc hooks HOST first. See atc help setup for project configuration."},
	"remove":    {"remove [HOST]", "Remove matching project hooks and role skills for all clients or one of codex, claude, droid or agy. Keep atc.toml, private history, drafts, user skills and the executable."},
	"launch":    {"launch HOST -- ARGS", "Launch a client with your ATC worker identity. Place client arguments after --."},
	"hook":      {"hook", "Client hook entry point. Use atc hooks HOST for the supported protocol."},
}

func helpFor(topic []string) (M, error) {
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
		return nil, bad("unknown help topic %q. Run atc help for available commands", key)
	}
	prefix := "atc [--json] [--as WORKER] [--session ID]"
	if key == "install" || key == "uninstall" {
		prefix = "atc [--json]"
	}
	text := fmt.Sprintf("%s %s\n\n%s\n", prefix, entry.usage, entry.description)
	return M{"topic": key, "usage": entry.usage, "help": text, "_text": text}, nil
}
