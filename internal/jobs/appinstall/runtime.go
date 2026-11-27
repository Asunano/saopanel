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
	"strings"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/paths"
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
	account := i.userFor(app)
	u, err := user.Lookup(account)
	if err != nil {
		return coded(CodeUnpack, "account "+account+" does not exist (an app may only name an account the deployment already provides)", err)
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
	if app.Runtime.LogDir != "" {
		if err := i.makeLogDir(app.Runtime.LogDir, uid, gid); err != nil {
			return err
		}
	}
	if app.Runtime.DataDir {
		if err := i.makeAppDataDir(app, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// makeAppDataDir creates <root>/data/<id> and hands it to the app's account.
// The directory is what an uninstall keeps: the manifest's plan removes the
// version tree, never the data slot.
func (i *Installer) makeAppDataDir(app manifest.Manifest, uid, gid int) error {
	dir := filepath.Join(filepath.Dir(i.root), "data", app.ID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return coded(CodeUnpack, "create data dir "+dir, err)
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		return coded(CodeUnpack, "chown data dir "+dir, err)
	}
	return nil
}

// makeLogDir prepares the manifest-declared log directory.
//
// The directory is shared: every app logs into log/apps, with one file each. So
// it is group-writable and setgid rather than owned by whichever app happened to
// install last — a chown to the installing account locks the next app out of the
// directory it was told to log into, which php-fpm found the hard way
// ("failed to open error_log: Permission denied" right after MariaDB installed).
// The group is the web account's: install.sh puts the panel in it, and the log
// files are the only thing the accounts share.
func (i *Installer) makeLogDir(dir string, uid, gid int) error {
	root := filepath.Clean(paths.Log())
	clean := filepath.Clean(dir)
	if clean != root && !strings.HasPrefix(clean, root+"/") {
		return coded(CodeManifest, "runtime.log_dir must be under "+root, nil)
	}
	if err := os.MkdirAll(clean, 0o775); err != nil {
		return coded(CodeUnpack, "create log dir "+clean, err)
	}
	group := gid
	if u, err := user.Lookup(paths.WebUser); err == nil {
		if g, err := strconv.Atoi(u.Gid); err == nil {
			group = g
		}
	}
	if err := os.Chown(clean, -1, group); err != nil {
		return coded(CodeUnpack, "chgrp log dir "+clean, err)
	}
	if err := os.Chmod(clean, 0o775|os.ModeSetgid); err != nil {
		return coded(CodeUnpack, "chmod log dir "+clean, err)
	}
	return nil
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
