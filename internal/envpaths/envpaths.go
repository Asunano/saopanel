// Package envpaths holds the three paths the app store touches, with the
// environment overrides that make tests and odd deployments possible.
//
// Both halves need them and they must agree: the panel reads the manifest
// directory to draw the store, the agent re-reads the same directory to install
// from it. One package keeps the defaults in one place instead of two.
package envpaths

import (
	"os"
	"path/filepath"
	"strings"
)

// Defaults as deployed by deploy/install.sh.
const (
	DefaultManifestDir = "/usr/share/saopanel/apps"
	DefaultAppsRoot    = "/var/lib/saopanel/apps"
	DefaultUnitDir     = "/etc/systemd/system"
)

// AppManifestDir is the root-owned package directory.
//
// SAOPANEL_APP_DIR overrides it for a panel started from a checkout and for
// tests; a deployment never sets it.
func AppManifestDir() string { return envOr("SAOPANEL_APP_DIR", DefaultManifestDir) }

// AppsRoot is where versioned app trees live. dataDir is the panel's data
// directory, which is the default root's parent; passing it keeps a -data
// instance self-contained.
func AppsRoot(dataDir string) string {
	if v := envOr("SAOPANEL_APPS_ROOT", ""); v != "" {
		return v
	}
	if dataDir == "" {
		return DefaultAppsRoot
	}
	return filepath.Join(dataDir, "apps")
}

// UnitDir is where the agent writes the units it manages. The override exists so
// a test never writes into the host's unit directory.
func UnitDir() string { return envOr("SAOPANEL_UNIT_DIR", DefaultUnitDir) }

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
