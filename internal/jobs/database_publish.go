package jobs

// Dumps created by a root job must be readable by the unprivileged panel:
// the panel hashes them for a site archive and serves the download endpoint.
// The file stays 0600; only its owner changes.

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
)

func publishDatabaseArtifact(path, account string) error {
	if account == "" {
		return nil
	}
	u, err := user.Lookup(account)
	if err != nil {
		// A container may run both sides as root and have no service account.
		return nil
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return nil
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(path, uid, gid); err != nil {
			return fmt.Errorf("publish database dump to %s: %w", account, err)
		}
	}
	return os.Chmod(path, 0o600)
}
