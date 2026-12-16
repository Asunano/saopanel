package registry

// The sidebar projection: panelnav owns the pages, the registry owns the
// module state. This file is the only place where the two meet.

// Menu is one sidebar entry, projected from a panelnav page plus the owning
// module's runtime state (when that module is still registered).
type Menu struct {
	Name      string
	Title     string
	Icon      string
	Group     string
	Order     int
	Path      string
	Component string
	// Enabled is false for a page switched off in config or by the supervisor.
	// Menus() hides those; AllMenus() keeps them so /api/modules can report the
	// full roster with an explicit flag (05 §M0-4 ②).
	Enabled bool
	// Health is "ok" or "unhealthy". A module can be unhealthy while still
	// enabled (it panicked but has not tripped the breaker yet), so the two
	// fields are independent. A page whose module is gone reports "ok".
	Health string
}

// Menus returns the active sidebar entries in catalog order. Disabled pages
// are absent: the SPA builds its navigation from this list and never hard-codes
// a page name.
func (r *Registry) Menus() []Menu {
	all := r.AllMenus()
	out := make([]Menu, 0, len(all))
	for _, m := range all {
		if m.Enabled {
			out = append(out, m)
		}
	}
	return out
}

// AllMenus returns every panelnav page in catalog order. A page is disabled
// when its owning module is registered and switched off (config or supervisor);
// it stays listed with Enabled=false. A page whose module has been deleted is
// still listed and stays enabled: the catalog, not module registration, is the
// navigation source, so removing a domain module cannot remove a page.
//
// The API uses the full list to show a complete roster: "off" and "not
// installed" are different states, and the UI must be able to tell them apart.
func (r *Registry) AllMenus() []Menu {
	r.mu.RLock()
	defer r.mu.RUnlock()
	pages := r.nav.Pages()
	out := make([]Menu, 0, len(pages))
	for _, p := range pages {
		enabled := p.Enabled
		health := "ok"
		if _, registered := r.mods[p.Key]; registered {
			enabled = p.Enabled && !r.disabled[p.Key] && !r.runtime[p.Key]
			if h := r.health[p.Key]; h != "" {
				health = h
			}
		}
		out = append(out, Menu{
			Name:      p.Key,
			Title:     p.Title,
			Icon:      p.Icon,
			Group:     p.Group,
			Order:     p.Order,
			Path:      p.Path,
			Component: p.Component,
			Enabled:   enabled,
			Health:    health,
		})
	}
	return out
}
