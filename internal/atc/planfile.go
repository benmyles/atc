package atc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const maxPreviewBytes = 8 << 20

var fullPlanID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Resolve an explicitly supplied approval before opening the project. The
// command still computes its own current plan and compares the full digest.
// Never take arguments, selected paths or an operation from the saved file.
func reviewedPlan(value string) (string, error) {
	if fullPlanID.MatchString(value) {
		return value, nil
	}
	path, file := strings.CutPrefix(value, "@")
	if !file || path == "" {
		return "", bad("--apply requires the full 64 lowercase hexadecimal characters from the reviewed preview's top-level plan. Received %d characters. For a saved --preview --json file, put @ before the path with --apply @FILE", utf8.RuneCountInString(value))
	}
	raw, err := readPreview(path)
	if err != nil {
		return "", err
	}
	return previewDigest(raw)
}

func readPreview(path string) ([]byte, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NOCTTY,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil, bad("cannot open --apply @FILE. Use an existing readable preview file without symlinks")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG ||
		before.Nlink != 1 || before.Uid != uint32(os.Geteuid()) || before.Mode&0022 != 0 {
		return nil, bad("--apply @FILE requires a regular file owned by you, with one link and no group or world write permission")
	}
	if before.Size <= 0 {
		return nil, bad("--apply @FILE received an empty file. Save and review a successful --preview --json outside the checkout")
	}
	if before.Size > maxPreviewBytes {
		return nil, bad("--apply @FILE accepts at most 8 MiB. After reviewing the full preview, use --apply with its 64-character top-level plan ID")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxPreviewBytes+1))
	if err != nil || int64(len(raw)) != before.Size || unix.Lstat(path, &after) != nil ||
		after.Dev != before.Dev || after.Ino != before.Ino || after.Mode != before.Mode ||
		after.Uid != before.Uid || after.Nlink != before.Nlink ||
		after.Size != before.Size || after.Mtim != before.Mtim || after.Ctim != before.Ctim {
		return nil, bad("could not read a stable preview from --apply @FILE. Review the file again")
	}
	return raw, nil
}

// Unmarshal accepts repeated object keys. Check decoded names at every level,
// including escaped spellings, before accepting a document for human review.
func uniquePreviewValue(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	open, container := token.(json.Delim)
	if !container {
		return true
	}
	var names map[string]bool
	if open == '{' {
		names = make(map[string]bool)
	}
	for d.More() {
		if names != nil {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || names[name] {
				return false
			}
			names[name] = true
		}
		if !uniquePreviewValue(d, depth+1) {
			return false
		}
	}
	closeToken, err := d.Token()
	return err == nil && (open == '{' && closeToken == json.Delim('}') ||
		open == '[' && closeToken == json.Delim(']'))
}

func previewDigest(raw []byte) (string, error) {
	invalid := bad("--apply @FILE needs one complete, successful ATC preview. Save and review the original --preview --json output")
	var envelope map[string]json.RawMessage
	if !utf8.Valid(raw) || json.Unmarshal(raw, &envelope) != nil {
		return "", invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !uniquePreviewValue(d, 0) {
		return "", bad("ambiguous --apply @FILE preview. Use the original output without duplicate keys")
	}
	// Default output contains only plan and review. Machine output also
	// requires the complete success envelope for the supported version.
	machine := len(envelope) == 4 && string(envelope["ok"]) == "true" && string(envelope["version"]) == "1"
	var plan string
	var review map[string]json.RawMessage
	if (!machine && len(envelope) != 2) || json.Unmarshal(envelope["plan"], &plan) != nil ||
		!fullPlanID.MatchString(plan) || json.Unmarshal(envelope["review"], &review) != nil || len(review) == 0 {
		return "", invalid
	}
	// Plain audit output can accompany a failed fsck with the diagnostic
	// printed only to stderr. Require affirmative success for these plans.
	if pins, audit := review["repair_pins"]; audit {
		var missing []string
		if !machine || json.Unmarshal(pins, &missing) != nil || missing == nil || len(missing) != 0 {
			return "", bad("use a successful recover --preview --json for --apply @FILE. Inspect missing objects and review repairs before manually copying a full plan")
		}
	}
	// Keep the exact field order, escaping and number spelling used by ATC.
	// Re-encoding through map[string]any would change struct order and int64s.
	var compact bytes.Buffer
	if json.Compact(&compact, envelope["review"]) != nil {
		return "", invalid
	}
	sum := sha256.Sum256(compact.Bytes())
	if hex.EncodeToString(sum[:]) != plan {
		return "", bad("saved review does not match the plan. Inspect a fresh preview before applying")
	}
	return plan, nil
}
