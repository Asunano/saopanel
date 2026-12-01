package backup

import (
	"fmt"
	"regexp"
	"strings"

	"saopanel/internal/storage"
)

var (
	siteArtifactRE = regexp.MustCompile(
		`^site/[A-Za-z0-9][A-Za-z0-9._-]{0,63}/[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.tar\.gz(\.manifest\.json)?$`)
	databaseArtifactRE = regexp.MustCompile(
		`^database/[A-Za-z0-9][A-Za-z0-9._-]{0,63}/(?:[A-Za-z0-9][A-Za-z0-9._-]{0,127}/)?` +
			`[A-Za-z0-9][A-Za-z0-9._-]{0,127}\.(?:sql|db|dump|tar\.gz|gz)(?:\.manifest\.json|\.remote\.json)?$`)
)

// SiteRemoteKey is the one remote name for one site archive.
func SiteRemoteKey(siteID, backupID string) (string, error) {
	key := "site/" + siteID + "/" + backupID + ".tar.gz"
	if err := storage.ValidateKey(key); err != nil {
		return "", fmt.Errorf("backup: site remote key: %w", err)
	}
	return key, nil
}

// DatabaseServerRemoteKey is the server-first database artifact name.
func DatabaseServerRemoteKey(serverID, database, name string) (string, error) {
	key := "database/" + serverID + "/" + database + "/" + name
	if err := storage.ValidateKey(key); err != nil {
		return "", fmt.Errorf("backup: database remote key: %w", err)
	}
	return key, nil
}

// DatabaseLegacyRemoteKey is the source-based database artifact name.
func DatabaseLegacyRemoteKey(sourceID, name string) (string, error) {
	key := "database/" + sourceID + "/" + name
	if err := storage.ValidateKey(key); err != nil {
		return "", fmt.Errorf("backup: database remote key: %w", err)
	}
	return key, nil
}

// IsPanelArtifact is the retention allowlist. It must reject a name before any
// delete is issued; a prefix alone is not enough.
func IsPanelArtifact(key string) bool {
	if strings.Contains(key, "..") || strings.HasPrefix(key, "/") {
		return false
	}
	return siteArtifactRE.MatchString(key) || databaseArtifactRE.MatchString(key)
}
