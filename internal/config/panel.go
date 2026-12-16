package config

// Panel identity (P8-4). A node has exactly one writing panel at a time, and
// the writer lease records holder_panel_id. That value must be stable across
// restarts and unique to this panel; the node id is the wrong identity because
// it names the machine being managed, not the panel managing it.
//
// Default: the hostname. Containers often get a random hostname per recreate,
// so a deployment that writes to shared nodes should set panel.id explicitly
// or export SAOPANEL_PANEL_ID (environment wins over the file, 06 §2).
//
// The allowed alphabet is deliberately narrow: the id travels into SQL,
// structured audit fields and HTTP error bodies. Spaces, slashes, control
// characters and quotes have no legitimate place in it, and rejecting them at
// startup is cheaper than escaping them at every use.

import (
	"fmt"
	"os"
	"strings"
)

const (
	// PanelIDMaxLen bounds the holder string and every audit/error copy of it.
	PanelIDMaxLen = 128
	// PanelIDEnv is the environment override (highest precedence).
	PanelIDEnv = "SAOPANEL_PANEL_ID"
)

// Panel is the `panel:` configuration block.
type Panel struct {
	ID string `yaml:"id"`
}

// ResolvePanelID fills an empty Panel.ID with the hostname and validates the
// result. Load calls it after the environment overlay, so an operator sees a
// startup error instead of a lease holder that changes on every boot.
func (c *Config) ResolvePanelID() error {
	id := strings.TrimSpace(c.Panel.ID)
	if id == "" {
		host, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("panel.id is empty and the hostname is unavailable: %w", err)
		}
		id = strings.TrimSpace(host)
	}
	if err := ValidatePanelID(id); err != nil {
		return err
	}
	c.Panel.ID = id
	return nil
}

// ValidatePanelID accepts a non-empty, bounded, shell/SQL/URL-safe token:
// letters, digits, '.', '-' and '_'. A hostname satisfies this; so does an
// operator-chosen "panel-a".
func ValidatePanelID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("panel.id must not be empty")
	}
	if len(id) > PanelIDMaxLen {
		return fmt.Errorf("panel.id must be at most %d bytes", PanelIDMaxLen)
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_':
		default:
			return fmt.Errorf("panel.id %q contains %q; use only letters, digits, '.', '-' and '_'", id, r)
		}
	}
	return nil
}
