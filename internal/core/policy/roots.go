package policy

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Placeholders a module may declare instead of hard-coded host paths (08 §6 ②).
//
// A declaration says which *ring* a module works in, not where the ring is:
// the roots themselves come from the live allowlist, so an auto-enrolled
// directory or a user grant reaches the tool list without a code change and
// without a module knowing the data directory.
const (
	PlaceholderManaged   = "$managed"
	PlaceholderWorkspace = "$workspace"
	PlaceholderSystem    = "$system"
)

// Roots returns the live roots of one ring, most specific first. Grants added
// at runtime are included: the answer is "what policy allows now", not "what
// policy shipped with".
func (p *Policy) Roots(z Zone) []string {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.rootsLocked(z)
}

// rootsLocked is Roots without the lock: ExpandRoots resolves several
// placeholders under one RLock instead of taking it per lookup.
func (p *Policy) rootsLocked(z Zone) []string {
	if z == ZoneUnknown {
		return nil
	}
	// The root capability is one synthesised root, not an allowlist entry: "/"
	// covers every rule the managed/system rings could have named.
	if z == ZoneRoot && p.fullRoot {
		return []string{"/"}
	}
	out := make([]string, 0, len(p.rules))
	for _, r := range p.rules {
		if r.zone == z {
			out = append(out, r.root)
		}
	}
	return out
}

// ExpandRoots resolves a module's declared roots into absolute paths.
//
// An absolute entry passes through unchanged: a module may name one fixed
// location. A placeholder expands to every live root of its ring. Anything else
// is an error, never a skip — a declaration the panel cannot resolve must fail
// loudly, because dropping it silently would make the tool look unrooted (and
// therefore invisible) for a reason nobody can see.
func (p *Policy) ExpandRoots(spec []string) ([]string, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]string, 0, len(spec))
	seen := make(map[string]bool, len(spec))
	add := func(root string) {
		root = filepath.Clean(root)
		if root == "" || root == "." || seen[root] {
			return
		}
		seen[root] = true
		out = append(out, root)
	}
	for _, entry := range spec {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.HasPrefix(entry, "$") {
			roots, err := p.zoneRoots(entry)
			if err != nil {
				return nil, err
			}
			for _, r := range roots {
				add(r)
			}
			continue
		}
		if !filepath.IsAbs(entry) {
			return nil, fmt.Errorf("policy: root %q must be absolute or one of %s, %s, %s",
				entry, PlaceholderManaged, PlaceholderWorkspace, PlaceholderSystem)
		}
		add(entry)
	}
	return out, nil
}

// zoneRoots maps one placeholder to its ring.
func (p *Policy) zoneRoots(placeholder string) ([]string, error) {
	var zone Zone
	switch placeholder {
	case PlaceholderManaged:
		zone = ZoneManaged
	case PlaceholderWorkspace:
		zone = ZoneWorkspace
	case PlaceholderSystem:
		zone = ZoneSystem
	default:
		return nil, fmt.Errorf("policy: unknown root placeholder %q (want %s, %s or %s)",
			placeholder, PlaceholderManaged, PlaceholderWorkspace, PlaceholderSystem)
	}
	roots := p.rootsLocked(zone)
	if len(roots) == 0 {
		return nil, fmt.Errorf("policy: placeholder %q resolves to no root", placeholder)
	}
	return roots, nil
}

// WithinRoot reports whether p is inside root, compared by path components so
// /var/wwwx does not count as inside /var/www. Both arguments must already be
// clean absolute paths; callers get them from Clean/Abs or from a rule root.
func WithinRoot(p, root string) bool {
	p, root = filepath.Clean(p), filepath.Clean(root)
	if !filepath.IsAbs(p) || !filepath.IsAbs(root) {
		return false
	}
	if p == root {
		return true
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
