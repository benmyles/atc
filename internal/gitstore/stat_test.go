package gitstore

import (
	"errors"
	"testing"
)

func TestParseDiffStat(t *testing.T) {
	raw := "13\t3\tfirst\trow\nsecond\x00-\t-\t.binary\x000\t0\tempty\x00"
	got, err := parseStat(raw, nil)
	if err != nil || len(got.Files) != 3 || got.Additions != 13 || got.Deletions != 3 || got.BinaryFiles != 1 ||
		got.Files[0].Path != "first\trow\nsecond" || got.Files[1].Deletions != nil || *got.Files[2].Additions != 0 {
		t.Fatal(got, err)
	}
	fail := errors.New("diff failed")
	if _, err = parseStat(raw, fail); !errors.Is(err, fail) {
		t.Fatal("accepted partial output")
	}
	for _, tail := range []string{
		"1\t2\tpartial", "4\tname\x00", "-\t0\tpartial\x00", "1\t-\tpartial\x00",
		"-1\t1\tnegative\x00", "999999999999999999999\t0\toverflow\x00", "1\t0\t../parent\x00",
		"1\t2\t.binary\x00", "1\t2\t\x00", "1\t2\t\x00a\x00b\x00",
	} {
		if bad, err := parseStat(raw+tail, nil); err == nil || len(bad.Files) > 0 {
			t.Fatalf("accepted %q or kept a partial result", tail)
		}
	}
}

func FuzzParseDiffStat(f *testing.F) {
	for _, sample := range []string{"", "3\t1\tpath\x00", "-\t-\timage\x00", "1\t0\ttab\tline\nbreak\x00", "1\t0\tpartial"} {
		f.Add(sample)
	}
	f.Fuzz(func(t *testing.T, data string) {
		stat, err := parseStat(data, nil)
		if err != nil {
			return
		}
		var plus, minus uint64
		var binaries int
		for _, v := range stat.Files {
			if v.Binary {
				if v.Additions != nil || v.Deletions != nil {
					t.Fatal(v)
				}
				binaries++
			} else {
				plus += *v.Additions
				minus += *v.Deletions
			}
		}
		if plus != stat.Additions || minus != stat.Deletions || binaries != stat.BinaryFiles {
			t.Fatal("incorrect summary")
		}
	})
}
