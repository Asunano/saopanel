package api

import (
	"net/http"

	"saopanel/internal/core/registry"
)

// ModuleLister is the registry surface GET /api/modules needs.
type ModuleLister interface {
	AllMenus() []registry.Menu
}

// moduleView is one sidebar entry. The SPA renders navigation from this list
// and never hard-codes a module name (05 §M0-4 ①).
type moduleView struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Icon      string `json:"icon"`
	Group     string `json:"group"`
	Order     int    `json:"order"`
	Path      string `json:"path"`
	Component string `json:"component"`
	// Enabled is false for a module switched off in config or by the circuit
	// breaker. The roster always has 14 entries; the SPA renders only enabled
	// ones.
	Enabled bool `json:"enabled"`
	// Health is "ok" or "unhealthy"; a module can be unhealthy while still
	// enabled (panicked once, breaker not tripped yet).
	Health string `json:"health"`
}

type modulesResponse struct {
	Modules []moduleView `json:"modules"`
	// Groups preserves sidebar order without the SPA inventing one.
	Groups []string `json:"groups"`
	// Disabled lets the UI explain why a documented module is missing instead
	// of looking broken.
	Disabled []string `json:"disabled"`
}

func (o Options) handleModules(w http.ResponseWriter, r *http.Request) {
	if o.Modules == nil {
		writeError(w, http.StatusServiceUnavailable, "internal", "registry is not wired")
		return
	}

	menus := o.Modules.AllMenus()
	resp := modulesResponse{
		Modules:  make([]moduleView, 0, len(menus)),
		Groups:   make([]string, 0, 6),
		Disabled: make([]string, 0, 1),
	}
	seen := make(map[string]bool, len(menus))
	for _, m := range menus {
		resp.Modules = append(resp.Modules, moduleView{
			Name:      m.Name,
			Title:     m.Title,
			Icon:      m.Icon,
			Group:     m.Group,
			Order:     m.Order,
			Path:      m.Path,
			Component: m.Component,
			Enabled:   m.Enabled,
			Health:    m.Health,
		})
		if !m.Enabled {
			resp.Disabled = append(resp.Disabled, m.Name)
			continue
		}
		// Only enabled modules contribute a group: an empty sidebar section
		// (all its modules off) would be noise.
		if !seen[m.Group] {
			seen[m.Group] = true
			resp.Groups = append(resp.Groups, m.Group)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
