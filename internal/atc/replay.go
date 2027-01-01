package atc

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/benmyles/atc/internal/delivery"
)

// Retries describe the original operation. Do not consult current file
// contents, task tips or a remote to reconstruct a lost response.
func (a *App) checkHistoryReply(id string, o options, saved, raw []byte) error {
	broken := func() error { return inconsistent("saved history operation " + id + " disagrees with its result") }
	var it intent
	var result struct {
		Generation  int64        `json:"generation"`
		Integration string       `json:"integration"`
		Commit      string       `json:"commit"`
		Tree        string       `json:"tree"`
		Checkpoint  string       `json:"checkpoint"`
		Checkpoints []Checkpoint `json:"checkpoints"`
		Released    []string     `json:"released"`
	}
	if json.Unmarshal(saved, &it) != nil || json.Unmarshal(raw, &result) != nil || it.ID != id || it.Plan.Worker != a.worker || it.Plan.Action != o.cmd || it.Plan.Generation+1 != result.Generation || it.Integration != result.Integration || it.NewTip != result.Commit {
		return broken()
	}
	var gen int64
	var integration string
	err := a.db.QueryRow("SELECT id,integration FROM generations WHERE operation=?", id).Scan(&gen, &integration)
	if err == sql.ErrNoRows {
		return broken()
	}
	if err != nil {
		return err
	}
	if gen != result.Generation || integration != result.Integration {
		return broken()
	}
	match := func(cp Checkpoint) bool {
		label := fmt.Sprintf("%d.%d", cp.Task, cp.Number)
		recorded, err := a.checkpoint(label)
		return err == nil && cp.Operation == id && cp.Worker == a.worker && cp.Action == o.cmd && encode(recorded) == encode(cp)
	}
	if cp := it.Checkpoint; cp != nil {
		if result.Checkpoint != fmt.Sprintf("%d.%d", cp.Task, cp.Number) || cp.Commit != result.Commit || cp.Tree != result.Tree || !match(*cp) {
			return broken()
		}
	} else if result.Checkpoint != "" || result.Tree != "" || result.Commit != "" || o.cmd == "checkpoint" || o.cmd == "restore" {
		return broken()
	}
	if (o.cmd == "restack") != (len(it.Restacked) > 0) || len(it.Restacked) != len(result.Checkpoints) {
		return broken()
	}
	for i, cp := range it.Restacked {
		if encode(cp) != encode(result.Checkpoints[i]) || !match(cp) {
			return broken()
		}
	}
	if o.cmd != "checkpoint" {
		return nil
	}
	reviewed := it.Plan.reviewedPaths()
	if result.Released != nil && !slices.Equal(result.Released, reviewed) {
		return broken()
	}
	if len(o.pos) == 0 {
		return nil
	}
	// An identical argument string can name a different file in another
	// working directory. A retry need not reopen the original selection.
	names := make([]string, 0, len(o.pos))
	for _, name := range o.pos {
		if !filepath.IsAbs(name) {
			name = filepath.Join(a.cwd, name)
		}
		path, err := filepath.Rel(a.repo.Root, name)
		if err != nil {
			return err
		}
		names = append(names, path)
	}
	slices.Sort(names)
	if !slices.Equal(names, reviewed) {
		return conflict("request ID %s selected different paths. Retry from the original directory or use a new request ID for this work", id)
	}
	return nil
}

func (a *App) checkDeliveryReply(id, action string, saved, raw []byte) error {
	broken := func() error {
		return inconsistent("saved delivery operation " + id + " disagrees with its result. Inspect the destination and do not retry automatically")
	}
	var it deliveryIntent
	var result struct {
		Export    string              `json:"export"`
		Candidate *delivery.Exported  `json:"candidate"`
		Published *delivery.Published `json:"published"`
		Observed  string              `json:"observed"`
		Recovered bool                `json:"recovered"`
	}
	if json.Unmarshal(saved, &it) != nil || json.Unmarshal(raw, &result) != nil {
		return broken()
	}
	if action == "export" {
		if it.Export == nil || it.Export.ID != result.Export || result.Candidate == nil || result.Published != nil || result.Recovered || result.Observed != "" {
			return broken()
		}
		ex, task, tip, err := a.lookupExport(result.Export, 0)
		if err != nil || task != it.Task || tip != it.Tip || encode(ex) != encode(result.Candidate) {
			return broken()
		}
		return nil
	}
	p := it.Publish
	if p == nil || it.Record == nil || it.Record.Task != it.Task || it.Record.Tip != it.Tip || !p.Identifies(it.Record.Data) || result.Candidate != nil || result.Export != "" {
		return broken()
	}
	if result.Recovered {
		if result.Observed != p.Commit || result.Published != nil {
			return broken()
		}
		return nil
	}
	want := delivery.Published{PlanID: p.ID, Remote: p.Remote, Branch: p.Branch, Previous: p.Expected, Commit: p.Commit, Tree: p.Tree}
	if result.Published == nil || *result.Published != want || result.Observed != "" {
		return broken()
	}
	return nil
}
