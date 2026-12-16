// Package policy implements the three-zone resource allowlist (01 §7.3).
//
// The decision object is "what is allowed", never "what is blocked". Resolution
// order is fixed:
//
//	Clean → absolute → EvalSymlinks(parents only, the leaf is left alone)
//	    → non-grantable floor → zone lookup, component by component
//	    → ro/rw check
//
// Two invariants make the result safe without ever enumerating attackers:
//   - no string prefix comparison (a component-wise walk instead),
//   - anything not matched by a rule is denied.
package policy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/core/audit"
	"saopanel/internal/paths"
)

// Decision reasons. They are stable strings so tests and audit rows can assert
// on them.
const (
	ReasonOK            = "ok"
	ReasonInvalidPath   = "invalid_path"
	ReasonNotAbsolute   = "not_absolute"
	ReasonUnresolvable  = "unresolvable_parent"
	ReasonSymlinkLeaf   = "symlink_leaf"
	ReasonNonGrantable  = "non_grantable"
	ReasonOutsideZones  = "outside_zones"
	ReasonDotEntry      = "dot_entry"
	ReasonSystemNotRead = "system_not_readable"
	ReasonReadOnly      = "granular_read_only"
	ReasonNestedMount   = "nested_mount"
	ReasonExpiredGrant  = "expired_grant"
	// ReasonMountInfoUnavailable denies writes when the mount table cannot be
	// read: without it, a bind mount could hide an unauthorised tree behind an
	// allowlisted path. Reads degrade to the last good snapshot instead.
	ReasonMountInfoUnavailable = "mountinfo_unavailable"
)

// Decision is the outcome of a path check. Path is the normalized path the
// caller should act on — never the raw input.
type Decision struct {
	Input   string
	Path    string
	Zone    Zone
	Granted Mode
	Allowed bool
	Reason  string
	Root    string // the rule root that matched
}

// DeniedError is returned by Allow/Open when a decision is negative. Code maps
// to the invoke error code so the API and the AI can branch on it.
type DeniedError struct {
	Path   string
	Reason string
	Zone   Zone
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("policy: %s denied (%s, zone=%s)", e.Path, e.Reason, e.Zone)
}

// Code is the stable machine-readable code used by the invoke envelope.
func (e *DeniedError) Code() string { return "permission_denied" }

// Options configures a Policy.
type Options struct {
	// DataDir is the panel root: the tree internal/paths describes. The built-in
	// managed roots and the non-grantable floor are derived from it, so
	// "-data /tmp/p1" behaves like the production tree.
	DataDir string
	// Extra grants, typically module Resources() or test fixtures.
	Extra []Grant
	// MountInfo is overridable for tests; defaults to /proc/self/mountinfo.
	MountInfo string
	// MountTTL overrides the mount-table cache lifetime; 0 means defaultMountTTL.
	MountTTL time.Duration
	// FullRoot grants the administrator file manager the whole filesystem.
	// Every absolute path is then classified as ZoneRoot: the managed/system
	// rings and their read-only groups no longer narrow an answer. It is off by
	// default so the least-privilege surfaces (AI tools, module roots) keep
	// their zones unless they explicitly opt in.
	FullRoot bool
	// Alert receives mount-table read failures (throttled to one per minute).
	// nil means the default audit sink (slog with a stable event name).
	Alert func(error)
	// Now is overridable for clock-dependent grant expiry tests.
	Now func() time.Time
}

// Policy is the allowlist plus the mount table snapshot used to detect bind
// mounts.
//
// rules used to be read without a lock while AddGrant appended to them: a
// benign-looking race in Go, where the deciding loop can observe a half-built
// slice header. mu guards rules (and only rules — the mount cache has its own
// lock), so a grant added at runtime is safe to read on the request path.
type Policy struct {
	mu     sync.RWMutex
	rules  []rule
	floor  []string // exact non-grantable paths, derived from the layout root
	mounts *mountCache
	now    func() time.Time
	// fullRoot switches decision to the root capability. It is set only at
	// construction: widening a running policy would leave already-snapshotted
	// decisions behind.
	fullRoot bool
}

// New builds a policy from the built-in zones plus any extra grants.
func New(o Options) *Policy {
	now := o.Now
	if now == nil {
		now = time.Now
	}
	mountInfo := o.MountInfo
	if mountInfo == "" {
		mountInfo = "/proc/self/mountinfo"
	}

	layout := paths.Under(o.DataDir)
	rules := defaults(o.DataDir)
	for _, g := range o.Extra {
		if r, err := grantToRule(g); err == nil {
			rules = append(rules, r)
		}
	}
	sortRules(rules)

	alert := o.Alert
	if alert == nil {
		alert = func(err error) {
			audit.Emit(context.Background(), audit.Event{
				Event: "policy.mountinfo_unavailable",
				Extra: map[string]any{"err": err.Error()},
			})
		}
	}
	return &Policy{
		rules:    rules,
		floor:    floorExactFor(layout),
		mounts:   newMountCache(mountInfo, o.MountTTL, now, alert),
		now:      now,
		fullRoot: o.FullRoot,
	}
}

// Decide classifies path and reports what the caller may do with it. The
// steps run in a fixed order (package doc); each helper returns false to mean
// "a rule already decided, stop here".
func (p *Policy) Decide(input string, want Mode) Decision {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.decide(input, want)
}

// decide is Decide without the lock, so DecideCreate can run the whole check
// under one RLock instead of nesting read locks (which deadlocks as soon as a
// writer is queued).
func (p *Policy) decide(input string, want Mode) Decision {
	if p.fullRoot {
		return p.decideRoot(input, want)
	}
	d := Decision{Input: input, Zone: ZoneUnknown, Reason: ReasonInvalidPath}

	logical, ok := p.resolve(&d, input, want)
	if !ok {
		return d
	}
	p.classify(&d, logical, want)
	return d
}

// classify applies the remaining gates to an already resolved path. It is a
// separate step so DecideCreate can reuse it for a target whose parents do not
// exist yet.
func (p *Policy) classify(d *Decision, logical string, want Mode) {
	// The non-grantable floor wins over every grant.
	if isNonGrantable(d.Path, p.floor) {
		d.Zone, d.Reason = ZoneSystem, ReasonNonGrantable
		return
	}
	// Zone lookup, most specific root first.
	r, ok := p.match(d.Path)
	if !ok {
		d.Reason = ReasonOutsideZones
		return
	}
	d.Zone, d.Root = r.zone, r.root

	if !p.mountAllowed(d, r, want) {
		return
	}
	// Dot entries do not inherit (grant /home/u ≠ /home/u/.ssh).
	if r.dotBlocked && hasDotComponent(r.root, d.Path) {
		d.Reason = ReasonDotEntry
		return
	}
	if !grantMode(d, r, logical) {
		return
	}
	if want == ModeWrite && d.Granted != ModeWrite {
		d.Reason = ReasonReadOnly
		return
	}
	d.Allowed = true
	d.Reason = ReasonOK
}

// resolve does the lexical work: reject NUL and relative paths, clean "..",
// resolve the parents, then handle a symlink leaf. It returns the allowlisted
// name (before leaf resolution) so the system read-only group can be matched
// on both spellings.
func (p *Policy) resolve(d *Decision, input string, want Mode) (string, bool) {
	if input == "" || containsNUL(input) {
		return "", false
	}
	if !filepath.IsAbs(input) {
		d.Reason = ReasonNotAbsolute
		return "", false
	}
	// A ".." component is a traversal attempt in its own right, even when
	// Clean would land the path inside a zone: the caller asked for a
	// different file than the one it named. Reject the lexical name instead
	// of silently resolving it (01 §6.2 path hygiene).
	if hasDotDot(input) {
		d.Path = input
		d.Reason = ReasonInvalidPath
		return "", false
	}
	clean := filepath.Clean(input)

	// Resolve parents only. The leaf is deliberately left unresolved: a
	// symlink leaf is rejected here and O_NOFOLLOW guards the open race.
	parent := filepath.Dir(clean)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		d.Path = clean
		d.Reason = ReasonUnresolvable
		return "", false
	}
	d.Path = filepath.Join(resolvedParent, filepath.Base(clean))
	logical := d.Path

	// A symlink as the final element never inherits the parent grant. Writes
	// refuse it outright (O_NOFOLLOW would fail anyway); reads resolve it
	// first so the target's zone is what gets checked.
	fi, err := os.Lstat(d.Path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return logical, true
	}
	if want == ModeWrite {
		d.Reason = ReasonSymlinkLeaf
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(d.Path)
	if err != nil {
		d.Reason = ReasonSymlinkLeaf
		return "", false
	}
	d.Path = resolved
	return logical, true
}

// mountAllowed refuses a path with a bind mount nested between the rule root
// and the target. An unreadable table fails writes closed and lets reads use
// the last good snapshot (pointsWithErr already returned it).
func (p *Policy) mountAllowed(d *Decision, r rule, want Mode) bool {
	mounts, err := p.mounts.pointsWithErr()
	if err != nil && want == ModeWrite {
		d.Reason = ReasonMountInfoUnavailable
		return false
	}
	if hasNestedMount(mounts, r.root, d.Path) {
		d.Reason = ReasonNestedMount
		return false
	}
	return true
}

// grantMode applies the system read-only group. It is matched on the
// allowlisted name as well as the resolved target, because distro files like
// /etc/os-release are symlinks into /usr.
func grantMode(d *Decision, r rule, logical string) bool {
	if r.zone != ZoneSystem {
		d.Granted = r.mode
		return true
	}
	if !matchReadOnlyGroup(logical) && !matchReadOnlyGroup(d.Path) {
		d.Reason = ReasonSystemNotRead
		return false
	}
	d.Granted = ModeRead
	return true
}

// Allow is Decide plus error conversion, for callers that only need a verdict.
func (p *Policy) Allow(path string, want Mode) error {
	d := p.Decide(path, want)
	if d.Allowed {
		return nil
	}
	return &DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
}

// Open returns a file handle for path, enforcing the allowlist and refusing to
// follow a symlink at the final component (O_NOFOLLOW covers the TOCTOU window
// between Decide and open).
func (p *Policy) Open(path string, mode Mode) (*os.File, error) {
	flags := os.O_RDONLY
	if mode == ModeWrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	d := p.Decide(path, mode)
	if !d.Allowed {
		return nil, &DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
	}
	f, err := os.OpenFile(d.Path, flags|oNoFollow, 0o600)
	if err != nil {
		if isELOOP(err) {
			return nil, &DeniedError{Path: d.Path, Reason: ReasonSymlinkLeaf, Zone: d.Zone}
		}
		return nil, err
	}
	return f, nil
}

// match returns the most specific rule covering p.
func (p *Policy) match(target string) (rule, bool) {
	for _, r := range p.rules {
		if r.expires != 0 && p.now().Unix() > r.expires {
			continue
		}
		if containsPath(r.root, target) {
			return r, true
		}
	}
	return rule{}, false
}

// hasNestedMount reports whether a mount point sits strictly below root and at
// or above path: that is what a bind mount looks like from userspace.
func hasNestedMount(mounts []string, root, target string) bool {
	for _, mp := range mounts {
		if mp == root || mp == "/" {
			continue
		}
		if containsPath(root, mp) && containsPath(mp, target) {
			return true
		}
	}
	return false
}

func containsNUL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return true
		}
	}
	return false
}

// hasDotDot reports whether any path component is "..".
func hasDotDot(p string) bool {
	for p != "" {
		part, rest, _ := strings.Cut(p, "/")
		if part == ".." {
			return true
		}
		if rest == "" {
			break
		}
		p = rest
	}
	return false
}
