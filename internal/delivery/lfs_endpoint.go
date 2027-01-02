package delivery

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Git LFS can upload to a different repository from the Git push.
// Read the reviewed .lfsconfig bytes with Git's parser, then apply the
// ordinary Git settings. "git lfs env" only reports download endpoints.
func (g git) localLFSEndpoint(remote string, reviewed []byte) (string, error) {
	prefix := "remote." + remote + "."
	settings := make(map[string]string)
	if len(reviewed) != 0 {
		cfg, err := g.run(string(reviewed), "config", "--file", "-", "--null", "--list", "--no-includes")
		if err != nil {
			return "", errors.New("cannot read the approved .lfsconfig for publication")
		}
		for record := range strings.SplitSeq(cfg, "\x00") {
			key, value, _ := strings.Cut(record, "\n")
			switch key {
			case "lfs.pushurl", "lfs.url", prefix + "lfsurl":
				settings[key] = value
			}
		}
	}
	cfg, err := g.read("config", "--null", "--list", "--includes")
	if err != nil {
		return "", err
	}
	for record := range strings.SplitSeq(cfg, "\x00") {
		key, value, _ := strings.Cut(record, "\n")
		settings[key] = value
	}
	var push string
	for _, key := range []string{"lfs.pushurl", "lfs.url", prefix + "lfspushurl", prefix + "lfsurl", prefix + "pushurl", prefix + "url"} {
		if push = settings[key]; push != "" {
			break
		}
	}
	// A pushInsteadOf rewrite need not match Git's fetch URL. Refuse
	// local aliases rather than guess which directory receives the bytes.
	local := func(s string) bool { return filepath.IsAbs(s) || strings.HasPrefix(s, "file://") }
	for record := range strings.SplitSeq(cfg, "\x00") {
		key, value, _ := strings.Cut(record, "\n")
		if base, ok := strings.CutPrefix(key, "url."); ok && strings.HasPrefix(push, value) &&
			(strings.HasSuffix(key, ".insteadof") || strings.HasSuffix(key, ".pushinsteadof")) &&
			(local(push) || local(base)) {
			return "", errors.New("use a direct local Git LFS upload URL without an insteadOf or pushInsteadOf rewrite")
		}
	}
	if !local(push) {
		if strings.HasPrefix(push, "https://") || strings.HasPrefix(push, "http://") ||
			strings.HasPrefix(push, "ssh://") || scpURL.MatchString(push) {
			// Network configuration is bound by the policy and commit.
			return "", nil
		}
		return "", errors.New("use an absolute path or a file URL for a local Git LFS endpoint")
	}
	// Git opens a plain path literally. Git LFS parses it as a file URL,
	// decoding percent escapes and discarding queries and fragments.
	if filepath.IsAbs(push) && strings.ContainsAny(push, "?#%") {
		return "", errors.New("ambiguous local Git LFS path. Use a percent-encoded file:// URL for special characters")
	}
	target, err := identifyEndpoint(push)
	if err != nil {
		return "", fmt.Errorf("inspect local Git LFS endpoint: %w", err)
	}
	return fingerprint([]string{target.digest, target.worktree}), nil
}
