package policy

// The administrator root capability. It is a separate decision path, not a
// wider set of rules: the allowlist's floor, dot-entry and read-only gates are
// answers to "which managed tree may this tool touch", and the file manager has
// already answered "the whole server".

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// FullRoot reports whether this policy carries the administrator root
// capability. Callers use it to publish "/" as a browsable root and to stop
// pretending a managed root is the only place they may write.
func (p *Policy) FullRoot() bool { return p.fullRoot }

// decideRoot is the full-root capability. The only checks left are the ones
// that make a path mean what it says: non-empty, absolute, no NUL, and every
// symlink resolved before the caller opens anything. There is deliberately no
// floor, no dot-entry rule and no read-only group: the panel administrator is
// the server administrator, so /etc, /root and state/secrets are ordinary
// paths. A missing leaf is accepted (the caller creates it); a missing parent
// resolves through its nearest existing ancestor like DecideCreate.
func (p *Policy) decideRoot(input string, want Mode) Decision {
	d := Decision{Input: input, Zone: ZoneRoot, Granted: ModeWrite, Root: "/",
		Reason: ReasonInvalidPath}
	if input == "" || containsNUL(input) {
		return d
	}
	if !filepath.IsAbs(input) {
		d.Reason = ReasonNotAbsolute
		return d
	}
	// Unlike the allowlist path, ".." is not an escape here: "/" is the
	// boundary, so Clean clamps every traversal at the root. The request still
	// names one concrete path after cleaning, which is what the caller acts on.
	d.Path = resolveRootPath(filepath.Clean(input))
	if d.Path == "" {
		d.Reason = ReasonUnresolvable
		return d
	}
	d.Allowed = true
	d.Reason = ReasonOK
	return d
}

// resolveRootPath resolves symlinks in the whole path, including the leaf. A
// missing suffix is kept and re-attached to its nearest existing ancestor so a
// create request answers a concrete path. It returns "" for a symlink loop or
// a path whose existing ancestor cannot be resolved.
func resolveRootPath(clean string) string {
	resolved, err := filepath.EvalSymlinks(clean)
	if err == nil {
		return resolved
	}
	// Only a missing suffix is allowed to continue; a loop, a non-directory
	// component or an unreadable ancestor has no concrete answer.
	if !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	ancestor := filepath.Dir(clean)
	for {
		next := filepath.Dir(ancestor)
		if next == ancestor {
			return ""
		}
		if _, err := filepath.EvalSymlinks(ancestor); err == nil {
			break
		}
		ancestor = next
	}
	resolved, err = filepath.EvalSymlinks(ancestor)
	if err != nil {
		return ""
	}
	rest, err := filepath.Rel(ancestor, clean)
	if err != nil || rest == ".." || strings.HasPrefix(rest, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.Join(resolved, rest)
}
