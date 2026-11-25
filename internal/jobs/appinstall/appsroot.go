package appinstall

// The shared apps directory. The agent creates it as root on the first service
// install, but the panel (running as the service account) must also be able to
// create a sibling directory for a Web App.

import (
	"os"
	"os/user"
	"strconv"
)

// ensureAppsRoot creates the shared apps directory and, when this process is
// root (the agent), hands it to the service account.
func (i *Installer) ensureAppsRoot() error {
	if err := os.MkdirAll(i.root, 0o755); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return nil
	}
	u, err := user.Lookup(i.serviceUser)
	if err != nil {
		i.log.Warn("apps root owner lookup", "user", i.serviceUser, "err", err)
		return nil
	}
	uid, uidErr := strconv.Atoi(u.Uid)
	gid, gidErr := strconv.Atoi(u.Gid)
	if uidErr != nil || gidErr != nil {
		return nil
	}
	if err := os.Chown(i.root, uid, gid); err != nil && !os.IsPermission(err) {
		return err
	}
	return nil
}
