package appinstall

// Directories the managed service needs before anything can test its config.
//
// nginx creates the leaf of a temp path but not its parents, and it opens the
// pid file even for `-t`. On a fresh machine none of run/ or tmp/<kind> exists,
// so the config test died with
//     mkdir() ".../tmp/body" failed (2: No such file or directory)
// before the unit was ever written. They are created here, owned by the account
// the unit runs as, because root-owned directories would make the service fail
// to start with EACCES instead.

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"saopanel/internal/appstore/manifest"
)

// makeRuntimeDirs creates run/ and tmp/<kind> under the version directory and
// hands them to the service account.
func (i *Installer) makeRuntimeDirs(app manifest.Manifest, dir string) error {
	// The parent directories are handed over too, not only the leaves: nginx
	// re-creates a temp path it cannot see, so a root-owned tmp/ makes it fail
	// with EACCES even though the leaf exists.
	dirs := []string{filepath.Join(dir, "run"), filepath.Join(dir, "tmp")}
	for _, k := range []string{"client_body", "proxy", "fastcgi", "uwsgi", "scgi"} {
		dirs = append(dirs, filepath.Join(dir, "tmp", k))
	}
	u, err := user.Lookup(i.serviceUser)
	if err != nil {
		return coded(CodeUnpack, "service account "+i.serviceUser+" does not exist", err)
	}
	uid, gid := atoi(u.Uid), atoi(u.Gid)
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return coded(CodeUnpack, "create "+d, err)
		}
		if err := os.Chown(d, uid, gid); err != nil {
			return coded(CodeUnpack, "chown "+d, err)
		}
	}
	return nil
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
