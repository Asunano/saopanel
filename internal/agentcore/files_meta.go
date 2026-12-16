package agentcore

// Metadata shared by the file reads: the owner ids an Explorer shows, the
// symlink target and the sensitive-file marker. None of these decide access;
// the policy does that. The marker exists so a red label can say "this is a
// credential" while the read itself stays allowed (P9-5 §3.6.4).

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// sensitiveNames are credential-looking base names. The list is deliberately
// about recognition, not refusal: /etc/shadow and state/secrets are readable by
// the administrator, and marking them is the whole warning.
var sensitiveNames = map[string]bool{
	".env": true, ".netrc": true, ".pgpass": true, ".htpasswd": true,
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true,
	"authorized_keys": true, "known_hosts": true,
	"shadow": true, "gshadow": true, "sudoers": true,
	"client_keys.json": true, "server.key": true, "server.pem": true,
	// The agent's own credential and the panel/node databases (P9 §3.6.4).
	"api.token": true, "node.token": true, "saopanel.db": true, "node.db": true,
}

var sensitiveSuffixes = []string{".key", ".pem", ".p12", ".pfx", ".jks", ".keystore"}

// fileSensitive reports whether a path should carry the red credential marker.
// It never returns a decision reason: the marker is presentational.
func fileSensitive(path string) bool {
	clean := filepath.Clean(path)
	if strings.Contains(clean, "/state/secrets/") || strings.HasSuffix(clean, "/state/secrets") {
		return true
	}
	base := filepath.Base(clean)
	if sensitiveNames[base] || strings.HasPrefix(base, ".env.") || base == ".ssh" {
		return true
	}
	for _, suffix := range sensitiveSuffixes {
		if strings.HasSuffix(strings.ToLower(base), suffix) {
			return true
		}
	}
	return strings.HasPrefix(base, "ssh_host_")
}

// fileLinkTarget returns the raw readlink value of a symlink, or "".
func fileLinkTarget(path string, info fs.FileInfo) string {
	if info == nil || info.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	target, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	return target
}

// fileFollowInfo is the target's FileInfo for a symlink, else the link's own.
// A dangling link keeps its own metadata and reports Dir=false.
func fileFollowInfo(path string, info fs.FileInfo) fs.FileInfo {
	if info == nil || info.Mode()&os.ModeSymlink == 0 {
		return info
	}
	target, err := os.Stat(path)
	if err != nil {
		return info
	}
	return target
}
