// Package webapp is the shared contract between the app store and the site
// module for applications that are a PHP site rather than a service.
//
// It deliberately contains no implementation and no dependency on either
// module: the app store downloads and prepares the payload, the site module
// creates the nginx site, and the composition root gives one to the other.
package webapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Spec is one Web App the site module should make reachable.
type Spec struct {
	// ID is the site id and the app id. It is stable across reinstalls.
	ID string
	// Name is the display name.
	Name string
	// Domains is the certificate and server_name list.
	Domains []string
	// Root is the document root. The site module validates it against its
	// configured web root.
	Root string
	// PHPVersion is the runtime the site renders against, for example 8.3.
	PHPVersion string
	// PayloadDir is the prepared application tree, under the app store's
	// version directory. The agent copies it into Root.
	PayloadDir string
	// AuthFile is an nginx htpasswd file outside the web root.
	AuthFile string
	// DatabaseHost and DatabasePort are rendered into config.inc.php by the
	// caller. They are not credentials.
	DatabaseHost string
	DatabasePort int
}

// Result is the reachable Web App.
type Result struct {
	SiteID string
	URL    string
}

// Installer is provided by the site module and consumed by the app store.
type Installer interface {
	EnsureWebApp(ctx context.Context, spec Spec) (Result, error)
	RemoveWebApp(ctx context.Context, siteID string) error
}

// Lookup answers "is this Web App installed, and where".
type Lookup interface {
	WebAppURL(ctx context.Context, id string) (string, bool)
}

// State is the durable description of an installed Web App. It contains no
// password and no secret; the htpasswd file and blowfish secret live in
// separate 0600 files.
type State struct {
	ID           string    `json:"id"`
	Version      string    `json:"version"`
	Build        string    `json:"build"`
	Domain       string    `json:"domain"`
	URL          string    `json:"url"`
	Root         string    `json:"root"`
	AuthUser     string    `json:"auth_user"`
	DatabaseHost string    `json:"database_host,omitempty"`
	DatabasePort int       `json:"database_port,omitempty"`
	InstalledAt  time.Time `json:"installed_at"`
}

// Dir is the per-app state directory under the panel data directory.
func Dir(dataDir, id string) string {
	return filepath.Join(dataDir, "webapps", id)
}

// AuthPath is the htpasswd file nginx reads. It is not under the web root.
func AuthPath(dataDir, id string) string {
	return filepath.Join(Dir(dataDir, id), "htpasswd")
}

// SecretPath is the blowfish secret file. It is 0600 and never leaves the node.
func SecretPath(dataDir, id string) string {
	return filepath.Join(Dir(dataDir, id), "blowfish_secret")
}

// StatePath is the JSON state file.
func StatePath(dataDir, id string) string {
	return filepath.Join(Dir(dataDir, id), "webapp.json")
}

// TempPath is a writable directory for the PHP application.
func TempPath(dataDir, id string) string {
	return filepath.Join(Dir(dataDir, id), "tmp")
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Read returns the installed state for id.
func Read(dataDir, id string) (State, error) {
	if !idPattern.MatchString(id) {
		return State{}, errors.New("webapp: invalid id")
	}
	raw, err := os.ReadFile(StatePath(dataDir, id))
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, fmt.Errorf("webapp: read state: %w", err)
	}
	if st.ID != id {
		return State{}, fmt.Errorf("webapp: state id %q does not match %q", st.ID, id)
	}
	return st, nil
}

// Write stores the state atomically with 0600.
func Write(dataDir string, st State) error {
	if !idPattern.MatchString(st.ID) {
		return errors.New("webapp: invalid id")
	}
	dir := Dir(dataDir, st.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".webapp-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, StatePath(dataDir, st.ID))
}

// RemoveState deletes the state file. It does not remove the web root.
func RemoveState(dataDir, id string) error {
	err := os.Remove(StatePath(dataDir, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Remove deletes one panel-owned Web App file.
func Remove(path string) error { return os.Remove(path) }
