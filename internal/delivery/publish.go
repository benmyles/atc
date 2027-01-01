package delivery

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

// PublishPlan binds an independently approved remote operation to an ordinary
// export and the observed remote tip. Expected is empty only for branch creation.
type PublishPlan struct {
	ID             string               `json:"id"`
	ExportID       string               `json:"export_id"`
	Remote         string               `json:"remote"`
	EndpointDigest string               `json:"endpoint_digest"`
	Branch         string               `json:"branch"`
	Expected       string               `json:"expected"`
	Commit         string               `json:"commit"`
	Tree           string               `json:"tree"`
	Policy         Policy               `json:"policy"`
	LFS            []gitstore.LFSObject `json:"lfs_objects,omitempty"`
}

type Published struct {
	PlanID   string `json:"plan_id"`
	Remote   string `json:"remote"`
	Branch   string `json:"branch"`
	Previous string `json:"previous"`
	Commit   string `json:"commit"`
	Tree     string `json:"tree"`
}

// ErrPublishUncertain means the server might have accepted the update.
var ErrPublishUncertain = errors.New("publication outcome requires reconciliation, do not retry")

var remoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var objectID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func (g git) endpoint(remote string) (string, error) {
	if !remoteName.MatchString(remote) {
		return "", errors.New("supply a configured Git remote name")
	}
	// Inspect via the same endpoint that receives the push. A remote with
	// several push URLs or separate fetch and push destinations is ambiguous.
	fetch, err := g.read("remote", "get-url", "--all", remote)
	if err != nil {
		return "", errors.New("remote is not configured")
	}
	push, err := g.read("remote", "get-url", "--push", "--all", remote)
	if err != nil || push != fetch || push == "" || strings.ContainsAny(push, "\r\n") {
		return "", errors.New("expected a single, identical fetch and push endpoint")
	}
	if !filepath.IsAbs(push) && !strings.HasPrefix(push, "file://") &&
		!strings.HasPrefix(push, "ssh://") && !strings.HasPrefix(push, "https://") &&
		!scpURL.MatchString(push) {
		return "", errors.New("use an absolute local path or a file, HTTPS or SSH remote")
	}
	mirror, err := g.read("config", "--bool", "--default=false", "--get", "remote."+remote+".mirror")
	if err != nil || mirror != "false" {
		return "", errors.New("mirroring remotes cannot receive review branches")
	}
	// A configured server push option can open a merge request or perform
	// another operation beyond the approved ref update.
	options, err := g.read("config", "--null", "--get-all", "push.pushOption")
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return "", err
	}
	// An empty last value clears options inherited from earlier config.
	options = strings.TrimSuffix(options, "\x00")
	if options != "" && !strings.HasSuffix(options, "\x00") {
		return "", errors.New("delivery does not authorize additional server push options")
	}
	// Local remotes can be swapped at an unchanged URL. Include the directory
	// identity in approval, including for an empty remote with no refs.
	path := push
	if strings.HasPrefix(push, "file://") {
		u, err := url.Parse(push)
		if err != nil || u.Host != "" && u.Host != "localhost" || !filepath.IsAbs(u.Path) {
			return "", errors.New("invalid local remote URL")
		}
		path = u.Path
	}
	var key string
	if filepath.IsAbs(path) {
		key, err = directoryKey(filepath.Clean(path))
		if err != nil {
			return "", errors.New("local remote directory is unavailable or aliased")
		}
	}
	return fingerprint([]string{push, key}), nil
}

var scpURL = regexp.MustCompile(`^([a-zA-Z0-9._-]+@)?[a-zA-Z0-9._-]+:[^:/].*$`)

func (g git) remoteTip(remote, branch string) (string, error) {
	ref := "refs/heads/" + branch
	out, err := g.read("ls-remote", "--refs", "--", remote, ref)
	if err != nil {
		return "", fmt.Errorf("inspect remote target: %w", err)
	}
	if out == "" {
		return "", nil
	}
	oid, recorded, ok := strings.Cut(out, "\t")
	if !ok || recorded != ref || !objectID.MatchString(oid) {
		return "", errors.New("ambiguous response for remote target")
	}
	return oid, nil
}

func publicationMedia(e Exported) ([]gitstore.LFSObject, error) {
	work, err := gitstore.Discover(e.Destination)
	if err != nil {
		return nil, err
	}
	work.Store = work.Root
	objects, err := mediaFor(work, append([]string{e.Base}, e.Commits...))
	if err != nil || len(objects) == 0 {
		return objects, err
	}
	if _, err := exec.LookPath("git-lfs"); err != nil {
		return nil, errors.New("install Git LFS before publishing this export")
	}
	storage, err := work.LFSStorage()
	if err != nil {
		return nil, err
	}
	for _, o := range objects {
		if err = o.WriteTo(storage, io.Discard); err != nil {
			return nil, fmt.Errorf("verify Git LFS object %s before publishing: %w", o.OID, err)
		}
	}
	// Git LFS reads this file even if ignored. Only the reviewed version
	// may configure an endpoint outside the ordinary Git policy digest.
	config, err := work.Entries(e.Commit, []string{".lfsconfig"})
	if err != nil {
		return nil, err
	}
	actual, err := work.CaptureAs(".lfsconfig", false)
	if err != nil || actual.Entry != config[".lfsconfig"] {
		return nil, errors.New("unexpected Git LFS configuration in export checkout")
	}
	return objects, nil
}

func PreviewPublish(e Exported, remote, branch string) (PublishPlan, error) {
	p := PublishPlan{Remote: remote, Branch: branch, ExportID: e.PlanID, Commit: e.Commit, Tree: e.Tree}
	if err := InspectExport(e); err != nil {
		return p, err
	}
	g := git(e.Destination)
	if err := g.branch(branch); err != nil {
		return p, err
	}
	var err error
	p.EndpointDigest, err = g.endpoint(remote)
	if err != nil {
		return p, err
	}
	p.Policy, err = g.policy()
	if err != nil {
		return p, err
	}
	p.LFS, err = publicationMedia(e)
	if err != nil {
		return p, err
	}
	p.Expected, err = g.remoteTip(remote, branch)
	if err != nil {
		return p, err
	}
	if p.Expected == e.Commit {
		return p, errors.New("remote target already names this export, reconcile any previous attempt")
	}
	if p.Expected != "" {
		// A lease protects concurrent writes but also permits force updates.
		// Independently require a proven fast-forward of an existing branch.
		if _, err := g.read("merge-base", "--is-ancestor", p.Expected, e.Commit); err != nil {
			return p, errors.New("remote target is not a known ancestor of the approved export")
		}
	}
	if err := g.unchanged(p.Policy); err != nil {
		return p, err
	}
	if err := InspectExport(e); err != nil {
		return p, err
	}
	p.ID = fingerprint(p)
	return p, nil
}

// InspectPublication is advisory evidence for recovery after a lost reply.
// Even an unchanged target does not grant permission for a second attempt.
func InspectPublication(e Exported, p PublishPlan) (string, error) {
	state, _, err := ObservePublication(e, p)
	return state, err
}

// ObservePublication returns both the classification and the exact
// destination tip from a single read. An absent branch has an empty
// tip. Recovery must distinguish two different divergent tips.
func ObservePublication(e Exported, p PublishPlan) (state, tip string, err error) {
	g := git(e.Destination)
	if !p.Identifies(e) {
		return "", "", errors.New("publication does not identify this export")
	}
	work, err := gitstore.Discover(e.Destination)
	if err != nil || work.Identity != e.Identity || work.Root != e.Destination {
		return "", "", errors.New("review worktree identity changed since publication")
	}
	if err := g.branch(p.Branch); err != nil {
		return "", "", err
	}
	if endpoint, err := g.endpoint(p.Remote); err != nil || endpoint != p.EndpointDigest {
		return "", "", errors.New("remote endpoint changed or became unavailable")
	}
	tip, err = g.remoteTip(p.Remote, p.Branch)
	if err != nil {
		return "", "", err
	}
	switch tip {
	case p.Commit:
		return "applied", tip, nil
	case p.Expected:
		return "unchanged", tip, nil
	default:
		return "diverged", tip, nil
	}
}

// Identifies checks the saved approval before any target inspection.
func (p PublishPlan) Identifies(e Exported) bool {
	id := p.ID
	p.ID = ""
	return p.ExportID == e.PlanID && p.Commit == e.Commit && p.Tree == e.Tree && id == fingerprint(p)
}

// Publish sends exactly one full public commit ID to one reviewed ref. A
// pre-push hook still runs. The server compares the ref against the observed
// value, including expected absence, even if it changes after the local check.
func Publish(e Exported, remote, branch, approval string) (Published, error) {
	return PublishChecked(e, remote, branch, approval, nil)
}

// PublishChecked repeats the coordinator's approval check after the
// potentially slow remote inspection. No push has run if it refuses.
func PublishChecked(e Exported, remote, branch, approval string, check func() error) (Published, error) {
	var result Published
	p, err := PreviewPublish(e, remote, branch)
	if err != nil {
		return result, err
	}
	if approval == "" || p.ID != approval {
		return result, errors.New("publication approval does not match the current plan, preview again")
	}
	ref := "refs/heads/" + p.Branch
	g := git(e.Destination)
	if check != nil {
		if err := check(); err != nil {
			return result, err
		}
	}
	if endpoint, err := g.endpoint(remote); err != nil || endpoint != p.EndpointDigest {
		return result, errors.New("remote endpoint changed or became unavailable before publication")
	}
	if err := g.unchanged(p.Policy); err != nil {
		return result, err
	}
	if len(p.LFS) > 0 {
		// A missing or customized pre-push hook must never leave a public
		// pointer dangling. Upload only explicitly approved object IDs.
		var ids strings.Builder
		for _, o := range p.LFS {
			ids.WriteString(o.OID + "\n")
		}
		if _, err = g.run(ids.String(), "lfs", "push", "--object-id", "--stdin", p.Remote); err != nil {
			return result, fmt.Errorf("%w: Git LFS upload failed before the ref update: %v", ErrPublishUncertain, err)
		}
		if err = InspectExport(e); err == nil && check != nil {
			err = check()
		}
		if err == nil {
			err = g.unchanged(p.Policy)
		}
		if err == nil {
			if endpoint, e := g.endpoint(remote); e != nil || endpoint != p.EndpointDigest {
				err = errors.New("remote endpoint changed")
			}
		}
		if err != nil {
			return result, fmt.Errorf("%w: Git LFS upload completed but ref update stopped: %v", ErrPublishUncertain, err)
		}
	}
	_, err = g.read("push", "--atomic", "--no-follow-tags", "--recurse-submodules=no",
		"--force-with-lease="+ref+":"+p.Expected, "--", p.Remote, p.Commit+":"+ref)
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrPublishUncertain, err)
	}
	if state, err := InspectPublication(e, p); err != nil || state != "applied" {
		return result, fmt.Errorf("%w: remote did not confirm the approved commit", ErrPublishUncertain)
	}
	if err := InspectExport(e); err != nil {
		return result, fmt.Errorf("%w: %v", ErrPublishUncertain, err)
	}
	return Published{PlanID: p.ID, Remote: p.Remote, Branch: p.Branch, Previous: p.Expected,
		Commit: p.Commit, Tree: p.Tree}, nil
}
