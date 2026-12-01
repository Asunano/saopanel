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
	"fmt"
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
	if err := i.ensureAppRuntimeDirectory(app); err != nil {
		return err
	}
	return nil
}

// ensureAppRuntimeDirectory creates the systemd RuntimeDirectory equivalent
// for the direct backend. systemd creates /run/<runtime_directory> before the
// service starts; a container has no systemd, so without this Redis starts as
// the redis account but cannot even chgrp/chmod its own socket directory.
//
// The directory is corrected on every call: an old image or an earlier root-run
// start may have left it root-owned, and the service account needs both ownership
// and the setgid bit before it can create the socket.
func (i *Installer) ensureAppRuntimeDirectory(app manifest.Manifest) error {
	raw := strings.TrimSpace(app.Runtime.RuntimeDirectory)
	if raw == "" {
		return nil
	}
	dir, err := runtimeDirectoryPath(raw)
	if err != nil {
		return coded(CodeManifest, err.Error(), nil)
	}

	uid, gid, err := i.runtimeDirectoryOwner(app)
	if err != nil {
		return err
	}

	runDir := paths.RunDir()
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return coded(CodeUnpack, "create run dir "+runDir, err)
	}
	if err := os.Chmod(runDir, 0o755); err != nil {
		// The panel runs as saopanel; /run/saopanel is root-owned 0755. A
		// non-owner cannot chmod it, but it is already traversable. Only fail
		// when the existing mode really blocks traversal.
		if fi, statErr := os.Stat(runDir); statErr != nil || fi.Mode().Perm()&0o111 == 0 {
			return coded(CodeUnpack, "chmod run dir "+runDir, err)
		}
	}
	if err := os.MkdirAll(dir, 0o770); err != nil {
		return coded(CodeUnpack, "create runtime dir "+dir, err)
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		// A panel process running as saopanel cannot chown a runtime directory
		// owned by mysql/postgres/redis. The entrypoint creates these with the
		// right owner; a permission error here is not a hard failure unless the
		// directory is actually unusable.
		if !os.IsPermission(err) {
			return coded(CodeUnpack, "chown runtime dir "+dir, err)
		}
	}
	if err := os.Chmod(dir, os.ModeSetgid|0o770); err != nil {
		if !os.IsPermission(err) {
			return coded(CodeUnpack, "chmod runtime dir "+dir, err)
		}
	}
	return nil
}

func (i *Installer) runtimeDirectoryOwner(app manifest.Manifest) (int, int, error) {
	userName := i.userFor(app)
	u, err := user.Lookup(userName)
	if err != nil {
		return 0, 0, coded(CodeUnpack,
			"account "+userName+" does not exist (an app may only name an account the deployment already provides)", err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, coded(CodeUnpack, "account "+userName+" has no numeric uid", err)
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return 0, 0, coded(CodeUnpack, "account "+userName+" has no numeric gid", err)
	}
	if groupName := strings.TrimSpace(app.Runtime.Group); groupName != "" {
		g, err := user.LookupGroup(groupName)
		if err != nil {
			return 0, 0, coded(CodeUnpack,
				"group "+groupName+" does not exist (an app may only name a group the deployment already provides)", err)
		}
		gid, err = strconv.Atoi(g.Gid)
		if err != nil {
			return 0, 0, coded(CodeUnpack, "group "+groupName+" has no numeric gid", err)
		}
	}
	return uid, gid, nil
}

// runtimeDirectoryPath maps systemd's /run-relative RuntimeDirectory into the
// deployment's RunDir. All shipped manifests use saopanel/<app>; keeping the
// mapping here makes tests able to set SAOPANEL_RUN_DIR to a temp tree without
// writing to the machine's /run.
func runtimeDirectoryPath(raw string) (string, error) {
	clean := filepath.Clean("/" + strings.TrimSpace(raw))
	if clean == "/" || strings.HasPrefix(clean, "/../") || clean == "/.." {
		return "", fmt.Errorf("runtime.runtime_directory %q escapes /run", raw)
	}
	rel := strings.TrimPrefix(clean, "/")
	if rel == "saopanel" {
		return paths.RunDir(), nil
	}
	if strings.HasPrefix(rel, "saopanel/") {
		return filepath.Join(paths.RunDir(), strings.TrimPrefix(rel, "saopanel/")), nil
	}
	return filepath.Join(filepath.Dir(paths.RunDir()), rel), nil
}

// makeAppDataDir creates <root>/data/<id> and hands it to the app's account
// and, when runtime.group is set, that group with mode 0770. The directory is
// what an uninstall keeps: the manifest's plan removes the version tree, never
// the data slot.
func (i *Installer) makeAppDataDir(app manifest.Manifest, uid, gid int) error {
	dir := filepath.Join(filepath.Dir(i.root), "data", app.ID)
	mode := os.FileMode(0o750)
	if group := strings.TrimSpace(app.Runtime.Group); group != "" {
		g, err := user.LookupGroup(group)
		if err != nil {
			return coded(CodeUnpack, "group "+group+" does not exist (an app may only name a group the deployment already provides)", err)
		}
		groupID, err := strconv.Atoi(g.Gid)
		if err != nil {
			return coded(CodeUnpack, "group "+group+" has no numeric id", err)
		}
		gid = groupID
		mode = 0o770
	}
	if err := os.MkdirAll(dir, mode); err != nil {
		return coded(CodeUnpack, "create data dir "+dir, err)
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		return coded(CodeUnpack, "chown data dir "+dir, err)
	}
	if app.Runtime.Group != "" {
		// MkdirAll keeps the mode of an existing directory, so an upgrade must
		// apply the group-readable mode explicitly.
		if err := os.Chmod(dir, mode); err != nil {
			return coded(CodeUnpack, "chmod data dir "+dir, err)
		}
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
