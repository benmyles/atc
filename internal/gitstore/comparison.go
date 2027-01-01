package gitstore

import "fmt"

// Comparison uses live rules for proposed changes while preserving the
// meaning of entries in the retained tree. Like LiveView, it is valid for
// one observation of the requested paths.
type Comparison struct {
	live     *Repo
	ordinary map[string]string
}

// ComparisonView takes the entries at rev for paths. Only live LFS matches
// with a corresponding saved blob can hide an edit by cleaning to that blob.
func (r *Repo) ComparisonView(rev string, paths []string, expected map[string]Entry) (*Comparison, error) {
	if err := r.validateOID(rev); err != nil {
		return nil, err
	}
	live, err := r.LiveView(paths)
	if err != nil {
		return nil, err
	}
	var candidates []string
	for _, path := range paths {
		if live.liveLFS[path] && expected[path].OID != "" {
			candidates = append(candidates, path)
		}
	}
	tracked, err := attributes(r.Store, rev, candidates, false)
	if err != nil {
		return nil, err
	}
	v := &Comparison{live: live, ordinary: map[string]string{}}
	for _, path := range candidates {
		if !tracked[path] {
			v.ordinary[path] = expected[path].OID
		}
	}
	return v, nil
}

func (v *Comparison) Capture(path string, allowLink bool) (Captured, error) {
	f, err := v.live.capture(path, allowLink, false)
	return v.compare(path, f, err)
}

// ReadCapture returns the bytes shown to a worker under the same comparison
// rules used for admission, even if the raw file needs a second capture.
func (v *Comparison) ReadCapture(path string) (Captured, error) {
	f, err := v.live.ReadCapture(path)
	f, err = v.compare(path, f, err)
	if f.LFS == nil {
		f.Content = f.Data
	}
	return f, err
}

func (v *Comparison) MoveCapture(path string, allowLink bool) (Captured, error) {
	f, err := v.live.MoveCapture(path, allowLink)
	return v.compare(path, f, err)
}

func (v *Comparison) compare(path string, f Captured, err error) (Captured, error) {
	if err != nil || f.LFS == nil || f.Pointer || v.ordinary[path] != f.OID {
		return f, err
	}
	// The saved pointer-shaped text is an ordinary file. A new rule
	// (even an ignored one) could make an entirely different worktree
	// file compare equal. Recover its raw bytes for review and check
	// that the two captures saw the same version.
	raw, err := v.live.CaptureAs(path, false)
	if err != nil {
		return Captured{}, err
	}
	if raw.Identity != f.Identity || raw.OID != f.Alternate {
		return Captured{}, fmt.Errorf("%q changed during Git LFS comparison", path)
	}
	raw.Alternate = f.OID
	return raw, nil
}
