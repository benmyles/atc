package atc

import (
	"fmt"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

// Both views receive the same scoped paths. Only a live view has an
// empty destination revision. An empty live selection must stay empty.
func (a *App) diffResult(m M, from, to string, paths []string, summary bool) (M, error) {
	var err error
	if summary {
		var stat gitstore.DiffStat
		if to == "" {
			stat, err = a.repo.LiveStat(from, paths)
		} else {
			stat, err = a.repo.Stat(from, to, paths)
		}
		if err != nil {
			return nil, err
		}
		m["stat"], m["_text"] = stat, statText(stat)
	} else {
		var diff string
		if to == "" {
			diff, err = a.repo.LiveDiff(from, paths)
		} else {
			diff, err = a.repo.Diff(from, to, paths)
		}
		if err != nil {
			return nil, err
		}
		m.putText("diff", diff)
		m["_text"] = diff
	}
	return m, nil
}

func statText(stat gitstore.DiffStat) string {
	var b strings.Builder
	for _, f := range stat.Files {
		if f.Binary {
			fmt.Fprintf(&b, "binary     %s\n", display(f.Path))
		} else {
			fmt.Fprintf(&b, "+%d -%d   %s\n", *f.Additions, *f.Deletions, display(f.Path))
		}
	}
	count := func(n uint64, unit string) string {
		if n != 1 {
			unit += "s"
		}
		return fmt.Sprintf("%d %s", n, unit)
	}
	fmt.Fprintf(&b, "%s changed, %s, %s", count(uint64(len(stat.Files)), "file"),
		count(stat.Additions, "insertion"), count(stat.Deletions, "deletion"))
	if stat.BinaryFiles > 0 {
		fmt.Fprintf(&b, ", %s", count(uint64(stat.BinaryFiles), "binary file"))
	}
	return b.String() + "\n"
}
