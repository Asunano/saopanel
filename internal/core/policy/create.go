package policy

import (
	"path/filepath"
	"strings"
)

// DecideCreate is Decide for a target that does not exist yet.
//
// A new file's parents may be missing too (mkdir -p, upload into a new
// directory). EvalSymlinks then fails with ENOENT and Decide would answer
// "unresolvable_parent" even though the nearest existing ancestor is
// allowlisted. This variant resolves that ancestor, re-attaches the missing
// suffix, and runs the same floor/zone/dot/mount checks on the full path — so
// "/data/.ssh/x" is still refused because of the dot component, not because
// its parent was missing.
//
// Any other denial reason is returned untouched: this is a narrower resolver,
// not a weaker policy.
func (p *Policy) DecideCreate(input string, want Mode) Decision {
	p.mu.RLock()
	defer p.mu.RUnlock()
	d := p.decide(input, want)
	if d.Allowed || d.Reason != ReasonUnresolvable {
		return d
	}
	clean := filepath.Clean(input)
	if !filepath.IsAbs(clean) {
		return d
	}
	ancestor := filepath.Dir(clean)
	for {
		next := filepath.Dir(ancestor)
		if next == ancestor {
			return d
		}
		if _, err := filepath.EvalSymlinks(ancestor); err == nil {
			break
		}
		ancestor = next
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return d
	}
	rest, err := filepath.Rel(ancestor, clean)
	if err != nil || rest == "." || strings.HasPrefix(rest, "..") {
		return d
	}
	out := Decision{Input: input, Path: filepath.Join(resolved, rest), Zone: ZoneUnknown, Reason: ReasonInvalidPath}
	p.classify(&out, out.Path, want)
	return out
}

// AllowCreate is DecideCreate plus error conversion.
func (p *Policy) AllowCreate(path string, want Mode) error {
	d := p.DecideCreate(path, want)
	if d.Allowed {
		return nil
	}
	return &DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
}
