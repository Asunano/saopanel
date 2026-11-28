package manifest

// Files an app needs written after unpacking, and the secrets they carry.
//
// phpMyAdmin refuses to start without config.inc.php, and that file needs a
// blowfish secret that must not be in the tarball. The manifest already owns the
// bytes; rendering one template from a generated secret keeps that knowledge in
// the package instead of teaching the installer what phpMyAdmin is.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Render is one template to fill after unpacking.
type Render struct {
	// From is the template, relative to the version prefix.
	From string `yaml:"from"`
	// To is the file to write, relative to the version prefix.
	To string `yaml:"to"`
	// Mode is the octal file mode, default 0640: the file holds a secret.
	Mode string `yaml:"mode,omitempty"`
	// Owner is the account the file belongs to. Empty means the app's runtime
	// user when it has one, else the panel's service account.
	Owner string `yaml:"owner,omitempty"`
	// Secrets names the placeholders and the byte length to generate for each.
	// A placeholder without an entry here is refused: a template that still says
	// {{something}} after rendering is a broken install.
	Secrets map[string]int `yaml:"secrets,omitempty"`
	// KeepExisting leaves a file that is already there alone. True by default:
	// regenerating a secret on upgrade logs the operator out of the app.
	KeepExisting *bool `yaml:"keep_existing,omitempty"`
}

// KeepsExisting reports the default-on behaviour.
func (r Render) KeepsExisting() bool { return r.KeepExisting == nil || *r.KeepExisting }

var (
	renderModePattern   = regexp.MustCompile(`^0?[0-7]{3}$`)
	renderSecretPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

// validate checks one entry. Paths are relative and clean for the same reason
// uninstall paths are: the installer resolves them against the version tree, and
// a template that can write outside it is a bug in the manifest that must not
// become a bug in the panel.
func (r Render) validate() error {
	if err := validateCleanRelative(r.From, r.From); err != nil {
		return fmt.Errorf("install.render.from: %w", err)
	}
	if err := validateCleanRelative(r.To, r.To); err != nil {
		return fmt.Errorf("install.render.to: %w", err)
	}
	if r.Mode != "" && !renderModePattern.MatchString(r.Mode) {
		return fmt.Errorf("install.render.mode %q is not an octal mode", r.Mode)
	}
	if r.Owner != "" && r.Owner != "root" {
		if err := validateRuntimeUser(r.Owner); err != nil {
			return fmt.Errorf("install.render.owner: %w", err)
		}
	}
	for name, size := range r.Secrets {
		if !renderSecretPattern.MatchString(name) {
			return fmt.Errorf("install.render.secrets %q is not a placeholder name", name)
		}
		if size < 8 || size > 64 {
			return fmt.Errorf("install.render.secrets %q: %d bytes is outside 8..64", name, size)
		}
	}
	return nil
}

// FileMode is the mode the rendered file gets.
func (r Render) FileMode() uint32 {
	if r.Mode == "" {
		return 0o640
	}
	v, err := strconv.ParseUint(strings.TrimPrefix(r.Mode, "0"), 8, 32)
	if err != nil {
		return 0o640
	}
	return uint32(v)
}
