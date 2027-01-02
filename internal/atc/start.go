package atc

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// Keep the short form useful on its own. The full task, session and draft
// entries remain available in the versioned JSON response.
func startSummary(t *Task, se *Session, claims []string, drafts []Draft, last *Receipt, quick bool, issue error, reopened bool, subdir string) M {
	prefix := "atc --as " + se.Worker
	result := M{"session": se.ID, "generation": se.Generation, "worker": se.Worker, "task": t,
		"drafts": drafts, "active_claims": claims, "quick_available": quick}
	var b strings.Builder
	fmt.Fprintf(&b, "Task %d  %s   %s   session %s\n", t.ID, display(t.Name), se.Worker, se.ID)
	if reopened {
		result["reopened"] = true
		fmt.Fprintln(&b, "Starting this completed task reopened it. Mark it done again when finished.")
	}
	field := func(label, text string) {
		if text != "" {
			fmt.Fprintf(&b, "%s  %s\n", label, display(text))
		}
	}
	if t.Goal != t.Name {
		field("Goal", t.Goal)
	}
	field("Acceptance", t.Acceptance)
	if len(t.Collaborators) > 0 {
		fmt.Fprintf(&b, "Owner  %s   Team  %s\n", t.Owner, strings.Join(t.Collaborators, ", "))
	}
	field("Required checks", strings.Join(t.Checks, ", "))
	field("Handoff", t.Note)
	if t.Question != "" {
		field("Question", t.Question)
		field("Answer", t.Answer)
	}
	if t.Parent != 0 {
		fmt.Fprintf(&b, "Parent  task %d at %s\n", t.Parent, short(t.ParentTip))
	}
	if t.Tip != "" {
		fmt.Fprintf(&b, "Checkpoint  %d.%d at %s\n", t.ID, t.Number, short(t.Tip))
	}
	if last != nil {
		r := last.Result
		result["failure"] = M{"request": last.Request, "profile": last.Input.Recipe.Profile, "job": last.Job, "commit": last.Input.Commit, "outcome": r.Outcome,
			"valid": r.Valid, "validation": r.Validation, "diagnostic": r.Diagnostic, "log": r.Log}
		fmt.Fprintf(&b, "Prior failure  %s  request %d  job %d at %s  command %s\n", display(last.Input.Recipe.Profile), last.Request, last.Job, short(last.Input.Commit), display(r.Outcome))
		fmt.Fprintf(&b, "Review result  %s receipt %d\n", prefix, last.Request)
		if r.Log != "" {
			fmt.Fprintf(&b, "Review log  %s logs %d\n", prefix, last.Request)
		}
		field("Diagnostic", r.Diagnostic)
		if !r.Valid {
			field("Invalid evidence", first(r.Validation, "check inputs before retrying"))
		}
	}
	paths := func(label string, paths []string) {
		if len(paths) == 0 {
			return
		}
		names := make([]string, len(paths))
		for i, p := range paths {
			if resource(p) {
				names[i] = "--resource " + strings.TrimPrefix(p, resourcePrefix)
			} else {
				names[i] = strconv.Quote(p)
			}
		}
		field(label, strings.Join(names, ", "))
	}
	paths("Planned", t.Paths)
	paths("Claimed by you", claims)
	grouped := false
	for _, d := range drafts {
		state := "Draft"
		if d.Review {
			state = "Review required"
		}
		if d.MoveGroup != 0 {
			state += fmt.Sprintf(" (move group %d)", d.MoveGroup)
			grouped = true
		}
		fmt.Fprintf(&b, "%s  %q  %s (%s)\n", state, d.Path, d.Worker, d.Reason)
		if d.Move != nil && d.Move.From == d.Path {
			fmt.Fprintf(&b, "Moved draft  read %q and %q separately, including an absent source. Include both paths in claim --review and checkpoint.\n", d.Move.From, d.Move.To)
		}
	}
	var guidance []string
	if subdir != "" && subdir != "." {
		result["subdirectory"] = subdir
		guidance = append(guidance, fmt.Sprintf("Paths above start at the checkout root. File arguments start in your current directory %q.", subdir))
		if len(drafts) > 0 {
			if local, err := filepath.Rel(subdir, drafts[0].Path); err == nil {
				guidance = append(guidance, fmt.Sprintf("For draft %q use %q from here, or run ATC at the checkout root.", drafts[0].Path, local))
			}
		}
	}
	if grouped {
		guidance = append(guidance, "Inspect "+prefix+" status --mine. Release any remaining claims in the move group first.",
			"Read each path and reclaim the group together. Select the intended pair when checkpointing.")
	}
	if len(drafts) > 0 {
		guidance = append(guidance, "Once per path       "+prefix+" read FILE",
			"Claim together      "+prefix+" claim --review FILE...",
			"Claim other files   "+prefix+" claim FILE...")
	} else {
		guidance = append(guidance, "Before editing      "+prefix+" claim FILE...")
	}
	guidance = append(guidance, "Claim exact files together, including new files and both ends of a move.",
		"During long edits   "+prefix+" renew")
	if quick {
		guidance = append(guidance, "Shared live check   "+prefix+" quick")
	} else if issue != nil {
		result["quick_issue"] = issue.Error()
		field("Quick unavailable", issue.Error())
	}
	guidance = append(guidance, "Check scope         "+prefix+" diff --mine --stat",
		"Review your edits   "+prefix+" diff --mine",
		"For two-step approval, save the output of "+prefix+" checkpoint FILE... --preview --json outside the checkout.",
		"Review the original JSON, then add --apply @FILE to the save command with the same paths.",
		"Authorized save     "+prefix+` checkpoint FILE... -m "MESSAGE"`,
		"A checkpoint releases the included claims. Resolve all claims and drafts before finishing.")
	if len(t.Collaborators) > 0 {
		guidance = append(guidance, "Coordinate with the team before marking this shared task complete.")
	}
	guidance = append(guidance, "When finished       "+prefix+" done")
	result["guidance"] = strings.Join(guidance, "\n")
	fmt.Fprintln(&b, result["guidance"])
	var communication string
	if len(t.Collaborators) > 0 {
		communication = fmt.Sprintf("Update teammates    %s task note %d TEXT\nUse --to LABEL for one exact, case-sensitive label. Use task ask only to block the task.", prefix, t.ID)
	} else if se.Worker != "lead" {
		communication = fmt.Sprintf("Notify default lead %s task note %d TEXT --to lead\nLabels are case-sensitive. Without --to, this solo task's notes go only to events.", prefix, t.ID)
	}
	if communication != "" {
		result["communication"] = communication + "\nRead updates        " + prefix + " inbox"
		fmt.Fprintln(&b, result["communication"])
	}
	result["_text"] = b.String()
	return result
}
