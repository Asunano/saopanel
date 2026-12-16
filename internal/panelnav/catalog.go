// Package panelnav is the panel's static page catalog.
//
// A page is something the user can open: a route, the builtin component the SPA
// mounts, and the sidebar label. The catalog deliberately knows nothing about
// backend modules — no database, no tools, no imports from
// internal/modules — so deleting a domain module (P7) cannot delete a page.
// The page keeps calling the BFF/agent API; the module keeps its abilities.
//
// The catalog is immutable and fully static: it is validated while building, so
// a duplicate route or key fails at startup instead of producing an ambiguous
// sidebar at runtime.
package panelnav

import (
	"fmt"
	"strings"
)

// Page is one navigable panel page.
type Page struct {
	// Key is the stable page identifier. It is also the module namespace the
	// page used to belong to and appears as `name` in /api/modules.
	Key string
	// Path is the SPA route, always absolute.
	Path string
	// Component is the builtin Vue view ModuleView mounts for the route.
	Component string
	Title     string
	Icon      string
	// Order is the module-declared menu sort hint that /api/modules exposes.
	// It is metadata only: the catalog's own sequence is the sidebar order,
	// because the established order is not ascending (appstore and system both
	// declare 20) and sorting by it would reshuffle the shipped sidebar.
	Order int
	Group string
	// Enabled is the page's default visibility. The registry still ANDs it with
	// the owning module's state while that module is registered, so disabling a
	// module in config keeps its page visible but switched off.
	Enabled bool
}

// Catalog is an immutable, validated page list.
type Catalog struct {
	pages []Page
}

// New validates pages and returns a catalog in the given order.
//
// The sequence is the sidebar order and is part of the contract: the catalog
// is built once, so every run renders the same navigation. Duplicate keys or
// paths are rejected — two sidebar entries sharing one key or route is always
// a wiring mistake, not a feature.
func New(pages []Page) (*Catalog, error) {
	keys := make(map[string]int, len(pages))
	paths := make(map[string]int, len(pages))
	out := make([]Page, len(pages))
	for i, p := range pages {
		if err := p.validate(); err != nil {
			return nil, fmt.Errorf("panelnav: page %d: %w", i, err)
		}
		if first, dup := keys[p.Key]; dup {
			return nil, fmt.Errorf("panelnav: page %d repeats key %q of page %d", i, p.Key, first)
		}
		keys[p.Key] = i
		if first, dup := paths[p.Path]; dup {
			return nil, fmt.Errorf("panelnav: page %d repeats path %q of page %d", i, p.Path, first)
		}
		paths[p.Path] = i
		out[i] = p
	}
	return &Catalog{pages: out}, nil
}

// Pages returns the catalog in sidebar order. The copy keeps the catalog
// immutable: a caller cannot reorder or relabel the navigation by accident.
func (c *Catalog) Pages() []Page {
	if c == nil || len(c.pages) == 0 {
		return nil
	}
	out := make([]Page, len(c.pages))
	copy(out, c.pages)
	return out
}

// Len reports how many pages the catalog holds.
func (c *Catalog) Len() int {
	if c == nil {
		return 0
	}
	return len(c.pages)
}

// Lookup resolves one page by key.
func (c *Catalog) Lookup(key string) (Page, bool) {
	if c == nil {
		return Page{}, false
	}
	for _, p := range c.pages {
		if p.Key == key {
			return p, true
		}
	}
	return Page{}, false
}

// validate rejects a page the SPA could not render or the API could not
// identify. The checks are structural, not cosmetic: an empty component would
// mount the placeholder, and an empty path would produce a dead menu entry.
func (p Page) validate() error {
	switch {
	case p.Key == "":
		return fmt.Errorf("key is empty")
	case strings.ContainsAny(p.Key, "/. \t"):
		return fmt.Errorf("key %q contains a path or name separator", p.Key)
	case p.Path == "" || !strings.HasPrefix(p.Path, "/"):
		return fmt.Errorf("key %q: path %q must start with /", p.Key, p.Path)
	case len(p.Path) > 1 && strings.HasSuffix(p.Path, "/"):
		return fmt.Errorf("key %q: path %q must not end with /", p.Key, p.Path)
	case p.Component == "":
		return fmt.Errorf("key %q: component is empty", p.Key)
	case p.Title == "":
		return fmt.Errorf("key %q: title is empty", p.Key)
	case p.Icon == "":
		return fmt.Errorf("key %q: icon is empty", p.Key)
	case p.Order <= 0:
		return fmt.Errorf("key %q: order %d must be positive", p.Key, p.Order)
	case p.Group == "":
		return fmt.Errorf("key %q: group is empty", p.Key)
	}
	return nil
}
