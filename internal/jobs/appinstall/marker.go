package appinstall

// What was installed before this attempt.
//
// A cancelled install has to put the box back the way it found it: on a first
// install that means "nothing here", on a reinstall it means "the version that
// was running before, up and answering again". The installer knows the previous
// target only for a moment - activate() points current at the new tree early,
// because the unit executes current - so it writes it down first and Cleanup
// reads it back after the child that owned the attempt has been killed.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/appstore/manifest"
)

// previousFile is written inside the app directory, not inside a version
// directory: the version directory is exactly what a cancel deletes.
const previousFile = ".previous"

func (i *Installer) previousPath(id string) string {
	return filepath.Join(i.root, id, previousFile)
}

// rememberPrevious records the version current points at, before activate moves
// it. An empty file means "there was nothing installed", which is different from
// "no file", and the difference decides between removing current and restoring
// it.
func (i *Installer) rememberPrevious(id, target string) error {
	if err := ensureAppTreeDir(filepath.Join(i.root, id)); err != nil {
		return coded("symlink_failed", "create app dir", err)
	}
	if err := os.WriteFile(i.previousPath(id), []byte(target), 0o644); err != nil {
		return coded("symlink_failed", "record the previous version", err)
	}
	return nil
}

func (i *Installer) forgetPrevious(id string) {
	if err := os.Remove(i.previousPath(id)); err != nil && !os.IsNotExist(err) {
		i.log.Warn("forget the previous version", "app", id, "err", err)
	}
}

// readPrevious returns the recorded target and whether the record exists at all.
func (i *Installer) readPrevious(id string) (string, bool) {
	raw, err := os.ReadFile(i.previousPath(id))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(raw)), true
}

// usable checks that a directory really holds the manifest's runtime
// executable: a symlink to a tree that was already deleted is not a version to
// go back to.
// usable reports whether this version tree can be pointed at. A service needs
// its executable; a files app only needs the tree, because nothing is started
// from it.
func usable(app manifest.Manifest, dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(dir); err != nil {
		return false
	}
	if app.Runtime.Executable == "" {
		return true
	}
	_, err := os.Stat(filepath.Join(dir, app.Runtime.Executable))
	return err == nil
}

// hasVersion reports whether the app has any version tree left on disk.
func (i *Installer) hasVersion(app manifest.Manifest) bool {
	entries, err := os.ReadDir(filepath.Join(i.root, app.ID))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if usable(app, filepath.Join(i.root, app.ID, e.Name())) {
			return true
		}
	}
	return false
}

// verifyCurrent is the invariant every operation ends with: current either does
// not exist, or it resolves to a tree that holds sbin/nginx. A symlink into a
// directory that was removed is a unit that cannot start and a UI that says the
// app is installed.
func (i *Installer) verifyCurrent(app manifest.Manifest) error {
	link := i.Current(app.ID)
	target, err := os.Readlink(link)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return coded(CodeCurrentDangling, "current is not a symlink", err)
	}
	abs := target
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(filepath.Dir(link), target)
	}
	if !usable(app, abs) {
		if app.Runtime.Executable == "" {
			return coded(CodeCurrentDangling, fmt.Sprintf("current -> %s is missing", abs), nil)
		}
		return coded(CodeCurrentDangling, fmt.Sprintf("current -> %s has no %s", abs, app.Runtime.Executable), nil)
	}
	return nil
}

// restore is the reinstall branch of a cancel: current goes back to the version
// that was running, and that unit is started and probed again.
func (i *Installer) restore(ctx context.Context, app manifest.Manifest, previous string) error {
	if err := i.pointCurrent(app.ID, previous); err != nil {
		return err
	}
	if app.IsFiles() {
		// A files app has no process of its own: current is the whole restore.
		return i.verifyCurrent(app)
	}
	// The unit may have been written a moment ago and never loaded; settle first
	// so systemd reads the file it is about to start.
	if err := i.backend.Settle(ctx, app); err != nil {
		i.log.Warn("settle before restore", "app", app.ID, "err", err)
	}
	if err := i.backend.Start(ctx, app); err != nil {
		i.log.Error("restore after a cancelled install", "app", app.ID, "err", err)
		return err
	}
	if err := i.probe(ctx, ports(app)); err != nil {
		i.log.Error("restore probe after a cancelled install", "app", app.ID, "err", err)
		return err
	}
	return nil
}
