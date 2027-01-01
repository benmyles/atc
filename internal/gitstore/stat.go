package gitstore

import (
	"errors"
	"strconv"
	"strings"
)

// DiffStat counts lines only in text files. Git reports a mode-only
// change as zero lines and a binary difference as two unknown counts.
type DiffStat struct {
	Files       []FileStat `json:"files"`
	Additions   uint64     `json:"additions"`
	Deletions   uint64     `json:"deletions"`
	BinaryFiles int        `json:"binary_files"`
}

type FileStat struct {
	Path      string  `json:"path"`
	Additions *uint64 `json:"additions"`
	Deletions *uint64 `json:"deletions"`
	Binary    bool    `json:"binary"`
}

func (r *Repo) LiveStat(from string, paths []string) (DiffStat, error) {
	return parseStat(r.liveDiff(from, paths, true))
}

func (r *Repo) Stat(from, to string, paths []string) (DiffStat, error) {
	return parseStat(r.diff(from, to, paths, true))
}

func parseStat(data string, err error) (DiffStat, error) {
	if err != nil {
		return DiffStat{}, err
	}
	rows, err := records([]byte(data))
	if err != nil {
		return DiffStat{}, err
	}
	result := DiffStat{Files: make([]FileStat, 0, len(rows))}
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		// --no-renames gives one complete path per NUL-delimited record.
		// A literal path may itself contain any number of tabs or newlines.
		added, rest, ok := strings.Cut(row, "\t")
		removed, path, found := strings.Cut(rest, "\t")
		if !ok || !found || seen[path] || validateName(path) != nil {
			return DiffStat{}, errors.New("invalid path in diff statistics")
		}
		seen[path] = true
		file := FileStat{Path: path}
		if added == "-" && removed == "-" {
			file.Binary = true
			result.BinaryFiles++
		} else {
			// Individual files are bounded and the raw Git response is
			// capped. The aggregate safely fits in 64 bits.
			a, ea := strconv.ParseUint(added, 10, 32)
			d, ed := strconv.ParseUint(removed, 10, 32)
			if ea != nil || ed != nil {
				return DiffStat{}, errors.New("invalid line counts in diff statistics")
			}
			file.Additions, file.Deletions = &a, &d
			result.Additions += a
			result.Deletions += d
		}
		result.Files = append(result.Files, file)
	}
	return result, nil
}
