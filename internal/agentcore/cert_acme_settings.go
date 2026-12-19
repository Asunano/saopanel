package agentcore

// ACME account input remembered for automatic renewal. The certificate route
// accepts the account email (and optional directory) from the caller, but an
// agent background renewal has no browser to ask: one small mode-0600 file
// under the ACME root keeps the last successful issuance settings. The private
// account key itself remains account.key in the same directory.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const acmeAccountSettingsName = "account.json"

type acmeAccountSettings struct {
	Email     string `json:"email"`
	Directory string `json:"directory,omitempty"`
}

func (m *SiteManager) saveACMEAccountSettings(email, directory string) error {
	if m == nil || strings.TrimSpace(m.opts.AcmeRoot) == "" {
		return errors.New("ACME root is not configured")
	}
	if err := os.MkdirAll(m.opts.AcmeRoot, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(acmeAccountSettings{
		Email: strings.TrimSpace(email), Directory: strings.TrimSpace(directory),
	})
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(m.opts.AcmeRoot, acmeAccountSettingsName), raw, 0o600); err != nil {
		return fmt.Errorf("write ACME account settings: %w", err)
	}
	return nil
}

// loadACMEAccountSettings returns the remembered email and directory. A
// missing file is not an error: a certificate issued before this file existed
// simply has no auto-renewal contact until the operator renews it once.
func (m *SiteManager) loadACMEAccountSettings() (email, directory string, err error) {
	if m == nil || strings.TrimSpace(m.opts.AcmeRoot) == "" {
		return "", "", nil
	}
	raw, err := os.ReadFile(filepath.Join(m.opts.AcmeRoot, acmeAccountSettingsName))
	if errors.Is(err, os.ErrNotExist) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("read ACME account settings: %w", err)
	}
	var settings acmeAccountSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "", "", fmt.Errorf("parse ACME account settings: %w", err)
	}
	return strings.TrimSpace(settings.Email), strings.TrimSpace(settings.Directory), nil
}
