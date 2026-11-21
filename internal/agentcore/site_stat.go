package agentcore

// Reading what is on disk, without touching it.
//
// The panel cannot do this itself. The site files live on the node, and the
// node is very often another machine: an agent on a customer box, reached
// over a websocket. A crash-recovery routine that read the file from the
// panel would work on a laptop and fail on every real deployment.
//
// So the question is asked here, of the only process that can answer it.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"saopanel/internal/site"
)

// Stat reports what is on disk for a site.
//
// It reads one file and returns its size and digest. It does not write, it
// does not reload, and it does not check that nginx would accept the file:
// the answer is about the disk, not about the running server.
func (m *SiteManager) Stat(id string) SiteStatResult {
	if !validSiteID(id) {
		return SiteStatResult{Code: "args_invalid", Msg: "bad site id"}
	}
	path := filepath.Join(m.opts.ConfDir, site.ConfigFileName(id))
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Not an error: a site that was never written has no file, and
			// "no file" is one of the answers the caller has to handle.
			return SiteStatResult{OK: true, Exists: false, ConfigPath: path}
		}
		return SiteStatResult{Code: "read_failed", Msg: err.Error(), ConfigPath: path}
	}
	digest := fileDigest(path)
	if digest == "" {
		return SiteStatResult{Code: "read_failed", Msg: "the file could not be read", ConfigPath: path}
	}
	return SiteStatResult{OK: true, Exists: true, SHA256: digest, Size: fi.Size(), ConfigPath: path}
}

// fileDigest is the sha256 of a file, as lowercase hex.
//
// It returns an empty string when the file cannot be read, because a digest
// that was computed from a partial read would be worse than none: it would
// compare equal to nothing and be treated as "the file is not what we expect".
func fileDigest(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
