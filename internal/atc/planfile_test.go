package atc

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func savePreview(t *testing.T, raw []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "reviewed preview.json")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return "@" + file
}

func TestReviewedPlanLiteral(t *testing.T) {
	id := strings.Repeat("0123456789abcdef", 4)
	if got, err := reviewedPlan(id); err != nil || got != id {
		t.Fatalf("full plan changed: %q %v", got, err)
	}
	for _, value := range []string{"", "@", "latest", id[:12], id[:63], id + "0",
		strings.ToUpper(id), "x" + id[1:], id + "\n", " " + id} {
		got, err := reviewedPlan(value)
		if exit(err) != usage || got != "" || !strings.Contains(err.Error(), "64") {
			t.Fatalf("invalid literal %q: %q %v", value, got, err)
		}
	}
}

func TestReviewedPlanPreservesEncodedReview(t *testing.T) {
	// Re-encoding through an unordered map or float64 would corrupt these.
	for _, review := range []any{
		proposal{Action: "checkpoint", Identity: "a", Generation: 9007199254740993,
			Paths: []string{"<&>\t雪", "two words"}, Leases: map[string]int64{"two words": 8}},
		deliveryIntent{Task: 3, Tip: "a", Generation: 4, Index: "b", Evidence: []int64{7, 12}},
		M{"operation": "op", "phase": "intent", "decision": "retain draft"},
	} {
		id := digest(review)
		plain := M{"plan": id, "review": review}
		pretty, err := json.MarshalIndent(plain, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		machine := M{"plan": id, "review": review, "version": 1, "ok": true}
		for _, raw := range [][]byte{pretty, []byte(encode(plain)), []byte(encode(machine) + "\n")} {
			got, err := reviewedPlan(savePreview(t, raw))
			if err != nil || got != id {
				t.Fatalf("saved preview: want %s, got %s %v", id, got, err)
			}
		}
	}
}

func TestPreviewRejectsAmbiguousOrModifiedInput(t *testing.T) {
	// Include otherwise matching hashes for malformed or ambiguous reviews.
	wrap := func(review string) string {
		return fmt.Sprintf(`{"ok":true,"plan":"%x","review":%s,"version":1}`, sha256.Sum256([]byte(review)), review)
	}
	valid := wrap(`{"action":"checkpoint","worker":"private-worker-text"}`)
	for name, raw := range map[string]string{
		"trailing":             valid + "\n{}",
		"partial":              valid[:len(valid)-1],
		"unknown":              strings.Replace(valid, `"ok":true`, `"ok":true,"other":true`, 1),
		"failed":               strings.Replace(valid, `"ok":true`, `"ok":false`, 1),
		"wrong type":           strings.Replace(valid, `"ok":true`, `"ok":"true"`, 1),
		"version":              strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"missing version":      strings.Replace(valid, `,"version":1`, "", 1),
		"missing status":       strings.Replace(valid, `"ok":true,`, "", 1),
		"missing review":       `{"plan":"` + strings.Repeat("0", 64) + `"}`,
		"missing plan":         `{"review":{"action":"checkpoint"}}`,
		"nested approval":      `{"review":{"plan":"` + strings.Repeat("0", 64) + `"}}`,
		"wrong plan":           strings.Replace(valid, `"plan":"`, `"plan":"f`, 1),
		"edited review":        strings.Replace(valid, "checkpoint", "restore", 1),
		"duplicate top level":  strings.Replace(valid, `"plan":`, `"pl\u0061n":"bad","plan":`, 1),
		"duplicate key":        wrap(`{"worker":"A","worker":"B"}`),
		"duplicate nested key": wrap(`{"paths":[{"id":1,"\u0069d":2}]}`),
		"wrong shape":          wrap(`[{"action":"checkpoint"}]`),
		"empty":                wrap("{}"),
		"null":                 wrap("null"),
		"invalid utf8":         wrap("{\"worker\":\"\xff\"}"),
		"deep":                 wrap(`{"x":` + strings.Repeat("[", 70) + "1" + strings.Repeat("]", 70) + "}"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := previewDigest([]byte(raw))
			if exit(err) != usage || got != "" || strings.Contains(err.Error(), "private-worker-text") {
				t.Fatalf("unsafe preview returned %q %v", got, err)
			}
		})
	}
}

func TestReviewAuditNeedsSuccessfulMachineOutput(t *testing.T) {
	for _, pins := range [][]string{{}, {"missing"}} {
		review := M{"generation": 1, "repair_pins": pins, "retained": 2}
		data := M{"plan": digest(review), "review": review}
		if _, err := previewDigest([]byte(encode(data))); exit(err) != usage {
			t.Fatal("plain audit output could mask an fsck failure")
		}
		data["version"], data["ok"] = 1, true
		_, err := previewDigest([]byte(encode(data)))
		if (err == nil) != (len(pins) == 0) {
			t.Fatalf("unexpected recovery decision %v", err)
		}
	}
}

func TestReviewedPlanFileBoundary(t *testing.T) {
	review := M{"operation": "saved"}
	raw := []byte(encode(M{"plan": digest(review), "review": review}))
	file := strings.TrimPrefix(savePreview(t, raw), "@")
	dir := filepath.Dir(file)
	refuse := func(path string) {
		t.Helper()
		if got, err := reviewedPlan("@" + path); got != "" || exit(err) != usage {
			t.Fatalf("accepted unsuitable preview %q: %q %v", path, got, err)
		}
	}
	refuse(dir)
	refuse(filepath.Join(dir, "absent"))
	for _, mode := range []os.FileMode{0660, 0602, 0666} {
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
		refuse(file)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewedPlan("@" + file); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(file, alias); err != nil {
		t.Fatal(err)
	}
	refuse(alias)
	linkDir := filepath.Join(dir, "linked-directory")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	refuse(filepath.Join(linkDir, filepath.Base(file)))
	fifo := filepath.Join(dir, "pipe")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	refuse(fifo)
	if err := os.Link(file, filepath.Join(dir, "second-link")); err != nil {
		t.Fatal(err)
	}
	refuse(file)
	large := strings.TrimPrefix(savePreview(t, nil), "@")
	refuse(large)
	if err := os.Truncate(large, maxPreviewBytes+1); err != nil {
		t.Fatal(err)
	}
	refuse(large)
}

func TestCLIApplyPreviouslyReviewedFile(t *testing.T) {
	d := newLab(t, policy)
	// Bad input is a usage error even before initialization.
	d.expect(usage, "recover", "--apply", strings.Repeat("a", 63))
	d.expect(usage, "recover", "--apply", savePreview(t, []byte("private-worker-text")))
	d.init()
	d.start("A", 1)
	d.ok("--as", "A", "claim", "auth")
	d.put("auth", "first\n")
	args := []string{"--as", "A", "checkpoint", "--preview"}
	old := d.invoke(nil, args...)
	if old.err != nil || old.code != 0 {
		t.Fatalf("preview failed: %v %s", old.err, old.output)
	}
	if err := os.WriteFile(filepath.Join(d.base, "checkpoint preview.json"), old.output, 0600); err != nil {
		t.Fatal(err)
	}
	d.put("auth", "second\n")
	d.expect(coordination, "--as", "A", "checkpoint", "--apply=@../checkpoint preview.json", "-m", "stale")
	d.assertGen(0)

	// Capture default human-readable output in a different process.
	cmd := exec.Command(d.bin, args...)
	cmd.Env, cmd.Dir = d.env, d.root
	pretty, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var preview M
	if err := json.Unmarshal(pretty, &preview); err != nil {
		t.Fatal(err)
	}
	current := savePreview(t, pretty)
	apply := []string{"--as", "A", "checkpoint", "-m", "exact", "--request-id", "saved-review", "--apply"}
	accepted := d.ok(append(apply, current)...)
	// Literal and file forms identify the very same idempotent operation.
	replayed := d.ok(append(apply, preview["plan"].(string))...)
	if accepted["checkpoint"] != "1.1" || replayed["commit"] != accepted["commit"] || d.get("auth") != "second\n" {
		t.Fatalf("unexpected checkpoint or replay: %v %v", accepted, replayed)
	}
	d.assertGen(1)
	after, err := os.ReadFile(strings.TrimPrefix(current, "@"))
	if err != nil || !bytes.Equal(after, pretty) {
		t.Fatal("applying the file changed it")
	}
	audit := d.invoke(nil, "recover", "--preview")
	if audit.err != nil || audit.code != 0 {
		t.Fatalf("audit failed: %v %s", audit.err, audit.output)
	}
	d.ok("recover", "--apply", savePreview(t, audit.output))
	d.assertGen(1)
}
