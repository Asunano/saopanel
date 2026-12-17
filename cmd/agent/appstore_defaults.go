package main

import (
	"os"
	"strings"

	"saopanel/internal/appstore/index"
)

// applyAppIndexDefaults installs the published signed app-index URL/key when
// the agent environment carries neither. The unit also bakes both values; this
// code fallback covers the first upgrade from an installer that predates that
// unit change (it leaves the old unit in place until the next run).
//
// Setting SAOPANEL_APPSTORE_INDEX_URL=local (or off) clears both variables so
// an operator who wants only the packaged local manifests can opt out.
func applyAppIndexDefaults() {
	rawURL := strings.TrimSpace(os.Getenv(index.EnvURL))
	rawKey := strings.TrimSpace(os.Getenv(index.EnvPublicKey))
	if strings.EqualFold(rawURL, "local") || strings.EqualFold(rawURL, "off") {
		_ = os.Unsetenv(index.EnvURL)
		_ = os.Unsetenv(index.EnvPublicKey)
		return
	}
	if rawURL == "" && rawKey == "" {
		_ = os.Setenv(index.EnvURL, index.DefaultURL)
		_ = os.Setenv(index.EnvPublicKey, index.DefaultPublicKey)
	}
}
