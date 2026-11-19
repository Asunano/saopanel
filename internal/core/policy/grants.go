package policy

// Grants: turning a declaration into a rule, and adding one at runtime
// (auto-enrol, user approval, one-shot grant). Split out of policy.go to keep
// both files inside the 400-line budget; nothing here decides a path.

import (
	"fmt"
	"path/filepath"
)

// AddGrant adds a grant at runtime (auto-enroll, user approval, one-shot grant).
func (p *Policy) AddGrant(g Grant) error {
	r, err := grantToRule(g)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rules = append(p.rules, r)
	sortRules(p.rules)
	return nil
}

// ReloadMounts re-reads the mount table. Needed after a mount changes under a
// running panel (install scripts, tests).
func (p *Policy) ReloadMounts() error {
	return p.mounts.reload()
}

func grantToRule(g Grant) (rule, error) {
	if g.Path == "" {
		return rule{}, fmt.Errorf("policy: grant path is empty")
	}
	if !filepath.IsAbs(g.Path) {
		return rule{}, fmt.Errorf("policy: grant path %q must be absolute", g.Path)
	}
	mode, err := ParseMode(g.Mode)
	if err != nil {
		return rule{}, err
	}
	zone := Zone(g.Zone)
	switch zone {
	case ZoneSystem, ZoneManaged, ZoneWorkspace:
	default:
		return rule{}, fmt.Errorf("policy: grant zone %q invalid", g.Zone)
	}
	return rule{
		root:       cleanRoot(g.Path),
		zone:       zone,
		mode:       mode,
		dotBlocked: zone != ZoneSystem,
		source:     g.Source,
		ref:        g.Ref,
		expires:    g.Expires,
	}, nil
}
