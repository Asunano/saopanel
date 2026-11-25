package manifest

// Web App manifests: a package served by a managed PHP site rather than a
// systemd unit. The shape is validated here so the store never has to guess
// whether a payload or a service is behind a manifest.

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// KindService and KindWebApp are the two package shapes the store understands.
const (
	KindService = "service"
	KindWebApp  = "webapp"
)

// Web describes a PHP application the store installs as a site.
type Web struct {
	// Root is the document root the site module creates. Absolute, under the
	// web root; the site module re-checks it.
	Root string `yaml:"root"`
	// Auth is the site authentication mode. Only basic is supported.
	Auth string `yaml:"auth"`
	// TLS requires a certificate before install completes.
	TLS bool `yaml:"tls"`
	// HSTS is rendered into the TLS block only when the operator enables it.
	HSTS bool `yaml:"hsts"`
	// AdminOnly is a product promise; the API checks the caller's role.
	AdminOnly bool `yaml:"admin_only"`
	// PHPVersion is the PHP runtime the site renders against.
	PHPVersion string `yaml:"php_version,omitempty"`
}

func (w *Web) validate() error {
	if w == nil {
		return errors.New("web is required for kind webapp")
	}
	if w.Root == "" || !path.IsAbs(w.Root) || path.Clean(w.Root) != w.Root ||
		strings.Contains(w.Root, "..") {
		return fmt.Errorf("web.root %q must be a clean absolute path", w.Root)
	}
	if w.Auth != "basic" {
		return fmt.Errorf("web.auth %q: only basic is supported", w.Auth)
	}
	if w.PHPVersion == "" {
		w.PHPVersion = "8.3"
	}
	if !regexp.MustCompile(`^\d+\.\d+$`).MatchString(w.PHPVersion) {
		return fmt.Errorf("web.php_version %q is not a PHP version", w.PHPVersion)
	}
	return nil
}

// IsWebApp reports whether this package is installed as a PHP site.
func (m Manifest) IsWebApp() bool { return m.Kind == KindWebApp }
