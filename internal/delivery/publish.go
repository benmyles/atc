package delivery

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/benmyles/atc/internal/gitstore"
)

// PublishPlan binds an independently approved remote operation to an ordinary
// export and the observed remote tip. Expected is empty only for branch creation.
type PublishPlan struct {
	ID                      string               `json:"id"`
	ExportID                string               `json:"export_id"`
	Remote                  string               `json:"remote"`
	EndpointDigest          string               `json:"endpoint_digest"`
	RemoteWorktreeIdentity  string               `json:"remote_worktree_identity,omitempty"`
	LocalLFSEndpointDigest  string               `json:"local_lfs_endpoint_digest,omitempty"`
	Branch                  string               `json:"branch"`
	Expected                string               `json:"expected"`
	Commit                  string               `json:"commit"`
	Tree                    string               `json:"tree"`
	Policy                  Policy               `json:"policy"`
	LFS                     []gitstore.LFSObject `json:"lfs_objects,omitempty"`
	PrePushMayUploadHistory bool                 `json:"pre_push_may_upload_history,omitempty"`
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

type endpoint struct {
	digest, worktree, local string
}

// Git updates the local tracking ref after a successful push, following
// symbolic refs. Even a lease on the server cannot protect a local branch
// named by a mirror fetch mapping or a tracking alias.
func (g git) checkTracking(remote, branch string) error {
	cfg, err := g.read("config", "--null", "--get-all", "remote."+remote+".fetch")
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return err
	}
	ref := "refs/heads/" + branch
	for spec := range strings.SplitSeq(cfg, "\x00") {
		src, dst, ok := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		if !ok || dst == "" {
			continue
		}
		if prefix, suffix, pattern := strings.Cut(src, "*"); pattern {
			middle, ok := strings.CutPrefix(ref, prefix)
			if !ok {
				continue
			}
			middle, ok = strings.CutSuffix(middle, suffix)
			if !ok {
				continue
			}
			dst = strings.Replace(dst, "*", middle, 1)
		} else if src != ref {
			continue
		}
		if !strings.HasPrefix(dst, "refs/remotes/") || !g.directRef(dst) {
			return fmt.Errorf("tracking ref could update a local branch. Review remote.%s.fetch and use a direct ref under refs/remotes/", remote)
		}
	}
	return nil
}

// Exit status 1 covers direct and missing refs. A dangling symbolic ref is
// still an alias, even when it is invisible to ls-remote.
func (g git) directRef(ref string) bool {
	_, err := g.read("symbolic-ref", "--quiet", "--no-recurse", ref)
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

func (target endpoint) checkBranch(branch string) error {
	if target.local != "" && !git(target.local).directRef("refs/heads/"+branch) {
		return errors.New("remote target is a symbolic ref or inaccessible. Choose a direct --branch")
	}
	return nil
}

func (g git) endpoint(remote string) (endpoint, error) {
	if !remoteName.MatchString(remote) {
		return endpoint{}, errors.New("supply a configured Git remote name")
	}
	// Inspect via the same endpoint that receives the push. A remote with
	// several push URLs or separate fetch and push destinations is ambiguous.
	fetch, err := g.read("remote", "get-url", "--all", remote)
	if err != nil {
		return endpoint{}, errors.New("remote is not configured")
	}
	push, err := g.read("remote", "get-url", "--push", "--all", remote)
	if err != nil || push != fetch || push == "" || strings.ContainsAny(push, "\r\n") {
		return endpoint{}, errors.New("expected a single, identical fetch and push endpoint")
	}
	if !filepath.IsAbs(push) && !strings.HasPrefix(push, "file://") &&
		!strings.HasPrefix(push, "ssh://") && !strings.HasPrefix(push, "https://") &&
		!scpURL.MatchString(push) {
		return endpoint{}, errors.New("use an absolute local path or a file, HTTPS or SSH remote")
	}
	mirror, err := g.read("config", "--bool", "--default=false", "--get", "remote."+remote+".mirror")
	if err != nil || mirror != "false" {
		return endpoint{}, errors.New("mirroring remotes cannot receive review branches")
	}
	// A configured server push option can open a merge request or perform
	// another operation beyond the approved ref update.
	options, err := g.read("config", "--null", "--get-all", "push.pushOption")
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return endpoint{}, err
	}
	// An empty last value clears options inherited from earlier config.
	options = strings.TrimSuffix(options, "\x00")
	if options != "" && !strings.HasSuffix(options, "\x00") {
		return endpoint{}, errors.New("delivery does not authorize additional server push options")
	}
	return identifyEndpoint(push)
}

func identifyEndpoint(push string) (endpoint, error) {
	// Local remotes can be swapped at an unchanged URL. Include the directory
	// identity in approval, including for an empty remote with no refs.
	path := push
	if strings.HasPrefix(push, "file://") {
		u, err := url.Parse(push)
		// Git treats an unescaped '?' or '#' as part of the local
		// filename. URL parsing would silently discard that suffix.
		if err != nil || u.User != nil || strings.ContainsAny(push, "?#") ||
			u.Host != "" && u.Host != "localhost" || !filepath.IsAbs(u.Path) {
			return endpoint{}, errors.New("invalid local remote URL")
		}
		path = u.Path
	}
	var key, worktree, local string
	var err error
	if filepath.IsAbs(path) {
		// Lexical cleaning of a symlink followed by ".." can identify
		// a different directory from the one opened by the transport.
		path = strings.TrimRight(path, "/")
		local = path
		key, err = directoryKey(path)
		if err != nil {
			return endpoint{}, errors.New("local remote directory is unavailable or aliased")
		}
		// Require a direct repository. The transport may otherwise append
		// ".git" and reach a sibling that the directory key does not cover.
		dir, err := git(path).read("rev-parse", "--absolute-git-dir")
		if err != nil {
			return endpoint{}, errors.New("use the exact local Git repository path")
		}
		if dir != path {
			r, err := gitstore.Discover(path)
			if err != nil || r.Root != path {
				return endpoint{}, errors.New("use the exact local Git repository path")
			}
			// A checkout's outer directory can survive replacement of
			// its Git directory or redirection of its linked worktree.
			worktree = r.Identity
		}
	}
	return endpoint{fingerprint([]string{push, key}), worktree, local}, nil
}

var scpURL = regexp.MustCompile(`^([a-zA-Z0-9._-]+@)?[a-zA-Z0-9._-]+:[^:/].*$`)

func (g git) remoteTip(remote, branch string, preview bool) (string, error) {
	ref := "refs/heads/" + branch
	args := []string{"ls-remote", "--symref", "--refs", "--", remote, ref}
	if preview {
		// Detect known branch conflicts before any LFS upload. Recovery
		// must still be able to observe the exact ref after such a race.
		args = append(args, ref+"/*")
		for i, c := range branch {
			if c == '/' {
				args = append(args, ref[:len("refs/heads/")+i])
			}
		}
	}
	out, err := g.read(args...)
	if err != nil {
		return "", fmt.Errorf("inspect remote target: %w", err)
	}
	if out == "" {
		return "", nil
	}
	var tip string
	for line := range strings.SplitSeq(out, "\n") {
		oid, recorded, ok := strings.Cut(line, "\t")
		if recorded == ref && strings.HasPrefix(oid, "ref: ") {
			return "", errors.New("remote target is a symbolic ref. Choose a direct --branch")
		}
		if preview && conflictingRef(ref, recorded) {
			return "", errors.New("remote target conflicts with an existing branch prefix. Choose a different --branch")
		}
		if !ok || tip != "" || recorded != ref || !objectID.MatchString(oid) {
			return "", errors.New("ambiguous response for remote target")
		}
		tip = oid
	}
	return tip, nil
}

func (p PublishPlan) hasPrePush() bool {
	return slices.Contains(p.Policy.Hooks, "pre-push")
}

func (p *PublishPlan) inspectMedia(e Exported) error {
	work, err := gitstore.Discover(e.Destination)
	if err != nil {
		return err
	}
	work.Store = work.Root
	p.LFS, err = mediaFor(work, append([]string{e.Base}, e.Commits...))
	if err != nil || len(p.LFS) == 0 && !p.hasPrePush() {
		return err
	}
	if len(p.LFS) > 0 {
		if _, err := exec.LookPath("git-lfs"); err != nil {
			return errors.New("install Git LFS before publishing this export")
		}
		if err := verifyOrdinaryMedia(work, p.LFS); err != nil {
			return err
		}
	}
	// The hook can upload older public history even with no explicit
	// objects. Git LFS reads this endpoint setting even when ignored.
	config, err := work.Entries(e.Commit, []string{".lfsconfig"})
	if err != nil {
		return err
	}
	actual, err := work.CaptureAs(".lfsconfig", false)
	if err != nil || actual.Entry != config[".lfsconfig"] {
		return errors.New("unexpected Git LFS configuration in export checkout")
	}
	p.LocalLFSEndpointDigest, err = git(e.Destination).localLFSEndpoint(p.Remote, actual.Data)
	return err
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
	target, err := g.endpoint(remote)
	if err != nil {
		return p, err
	}
	p.EndpointDigest, p.RemoteWorktreeIdentity = target.digest, target.worktree
	if err := target.checkBranch(branch); err != nil {
		return p, err
	}
	if err := g.checkTracking(remote, branch); err != nil {
		return p, err
	}
	p.Policy, err = g.policy()
	if err != nil {
		return p, err
	}
	if p.hasPrePush() {
		// Inspect only the imported base. A native hook can process
		// earlier public revisions outside the explicit LFS object list.
		base, err := g.read("rev-list", "--parents", "-1", e.Base)
		if err != nil {
			return p, err
		}
		p.PrePushMayUploadHistory = strings.Contains(base, " ")
	}
	if err := p.inspectMedia(e); err != nil {
		return p, err
	}
	p.Expected, err = g.remoteTip(remote, branch, true)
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
	// Older journal entries predate the additional worktree identity.
	target, err := g.endpoint(p.Remote)
	if err != nil || target.digest != p.EndpointDigest ||
		p.RemoteWorktreeIdentity != "" && target.worktree != p.RemoteWorktreeIdentity {
		return "", "", errors.New("remote endpoint changed or became unavailable")
	}
	if err := target.checkBranch(p.Branch); err != nil {
		return "", "", err
	}
	tip, err = g.remoteTip(p.Remote, p.Branch, false)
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
	// The coordination check and the LFS upload can both take time.
	// Reinspect the candidate, including ignored .lfsconfig and the
	// actual media, before each transport. A stock pre-push hook can
	// run Git LFS again even after the explicit upload.
	preflight := func() error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		if err := InspectExport(e); err != nil {
			return err
		}
		if len(p.LFS) > 0 || p.hasPrePush() {
			current := p
			if err := current.inspectMedia(e); err != nil {
				return err
			}
			if current.LocalLFSEndpointDigest != p.LocalLFSEndpointDigest {
				return errors.New("local Git LFS endpoint changed before publication. Review a fresh publication preview")
			}
			if !slices.Equal(current.LFS, p.LFS) {
				return errors.New("approved Git LFS object list changed. Review the export and a fresh publication preview")
			}
		}
		target, err := g.endpoint(remote)
		if err != nil || target.digest != p.EndpointDigest ||
			target.worktree != p.RemoteWorktreeIdentity {
			return errors.New("remote endpoint changed or became unavailable before publication")
		}
		if err := target.checkBranch(branch); err != nil {
			return err
		}
		if err := g.checkTracking(remote, branch); err != nil {
			return err
		}
		return g.unchanged(p.Policy)
	}
	if err := preflight(); err != nil {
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
		if err = preflight(); err != nil {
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
