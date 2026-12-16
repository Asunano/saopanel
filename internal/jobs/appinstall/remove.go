package appinstall

// Taking an app away: stop the unit, delete exactly what the manifest lists, and
// clear up after a cancelled install.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/appstore/manifest"
)

// UninstallOptions is the operator's data choice. The manifest's removal list
// cannot name the data tree (it lives beside the apps root, outside the tree a
// manifest may delete), so DeleteData is this installer's own, explicitly
// guarded removal of <data>/<id>. KeepData is the recorded choice; a zero
// options value means "no data decision" and deletes nothing, which keeps the
// legacy Uninstall call safe.
type UninstallOptions struct {
	KeepData   bool
	DeleteData bool
}

// Uninstall stops the unit and deletes only what the manifest lists.
func (i *Installer) Uninstall(ctx context.Context, app manifest.Manifest, p Progress) error {
	return i.UninstallWithOptions(ctx, app, UninstallOptions{}, p)
}

// UninstallWithOptions is Uninstall with the keep/delete-data choice. The
// manifest still owns the removal list; keep_data only narrows it, so a package
// can never make this flag delete something outside the app's data tree.
func (i *Installer) UninstallWithOptions(ctx context.Context, app manifest.Manifest,
	opts UninstallOptions, p Progress) error {
	if app.IsDocker() {
		// A docker app's persistent state is its named volumes, which this
		// installer never removes. Its {data} directory is kept for both choices
		// rather than silently deleting a tree the manifest did not list.
		return i.uninstallDocker(ctx, app, p)
	}
	if stale := i.staleAttempt(app); stale {
		return nil
	}
	plan, err := i.uninstallPlan(app)
	if err != nil {
		return err
	}
	unlock, err := i.lock(app.ID)
	if err != nil {
		return err
	}
	defer unlock()

	// 20 stop, 40 per path, 80 verify, 100 done. An empty plan never gets past
	// 20: it is an error, not a success with nothing to do.
	progress(p, 20, "停止服务")
	if !app.IsFiles() {
		if err := i.backend.Stop(ctx, app); err != nil {
			// A service that is not running is not a reason to refuse the uninstall.
			i.log.Warn("stop before uninstall", "app", app.ID, "err", err)
		}
	}
	if err := i.removePaths(plan, p); err != nil {
		return err
	}
	if !app.IsFiles() {
		if err := i.backend.Settle(ctx, app); err != nil {
			i.log.Warn("settle service", "app", app.ID, "err", err)
		}
	}

	// current/ is not in the manifest's remove list - it is not a version - but a
	// full uninstall must not leave a symlink into the tree it just deleted.
	if !i.hasVersion(app) {
		if err := os.Remove(i.Current(app.ID)); err != nil && !os.IsNotExist(err) {
			i.log.Warn("remove current after uninstall", "app", app.ID, "err", err)
		}
	}
	i.forgetPrevious(app.ID)
	return i.finishUninstall(app, opts, p)
}

// finishUninstall is the option-dependent tail: the guarded data deletion, the
// post-condition and the final progress. Keeping it separate keeps the main
// path readable and the destructive step in one named place.
func (i *Installer) finishUninstall(app manifest.Manifest, opts UninstallOptions,
	p Progress) error {
	if opts.DeleteData && !opts.KeepData {
		progress(p, 70, "删除数据目录")
		if err := i.removeDataTree(app); err != nil {
			return err
		}
	}
	progress(p, 80, "校验")
	if err := i.verifyGone(app); err != nil {
		return err
	}
	progress(p, 100, "已卸载")
	return nil
}

// removePaths deletes the resolved manifest plan with progress. It is the one
// place the uninstall's removal loop lives, so the option handling around it
// stays readable.
func (i *Installer) removePaths(plan []string, p Progress) error {
	for _, path := range plan {
		progress(p, 40, "删除 "+path)
		if err := os.RemoveAll(path); err != nil {
			i.log.Error("uninstall.remove", "path", path, "err", err)
			return coded("remove_failed", "remove "+path, err)
		}
		i.log.Info("uninstall.remove", "path", path, "err", nil)
	}
	return nil
}

// uninstallPlan resolves the manifest's removal list and refuses anything that
// is not this app's own tree or its own unit.
//
// The list comes from a root-owned manifest, but "root-owned" is not "correct":
// a manifest with an empty list made an uninstall report success while leaving
// the unit and the version directory in place, and a list pointing anywhere
// would be a foot-gun of a different size.
func (i *Installer) uninstallPlan(app manifest.Manifest) ([]string, error) {
	if err := app.ValidateUninstallPlan(); err != nil {
		return nil, coded(CodeManifest, err.Error(), nil)
	}
	appRoot := filepath.Join(i.root, app.ID)
	unit := i.UnitPath(unitName(app))
	out := make([]string, 0, len(app.Uninstall.Remove))
	for _, raw := range app.Uninstall.Remove {
		resolved, err := i.resolveUninstallPath(app, raw, appRoot, unit)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	i.log.Info("uninstall.plan", "app", app.ID, "raw", app.Uninstall.Remove, "resolved", out)
	return out, nil
}

// resolveUninstallPath turns a manifest removal entry into the only paths this
// installer will delete. Absolute paths are kept for the exact unit and for
// old manifests; {prefix} and relative paths follow the configured apps root,
// which is what makes --data work.
func (i *Installer) resolveUninstallPath(app manifest.Manifest, raw, appRoot, unit string) (string, error) {
	prefix := filepath.Clean(i.VersionDir(app.ID, app.Dir()))
	var resolved string
	switch {
	case raw == manifest.PrefixPlaceholder:
		resolved = prefix
	case strings.HasPrefix(raw, manifest.PrefixPlaceholder+"/"):
		resolved = filepath.Join(prefix, filepath.FromSlash(strings.TrimPrefix(raw, manifest.PrefixPlaceholder+"/")))
		if !within(prefix, resolved) {
			return "", coded(CodeManifest, "uninstall.remove "+raw+" escapes the version prefix", nil)
		}
	case filepath.IsAbs(raw):
		resolved = filepath.Clean(raw)
	default:
		resolved = filepath.Join(appRoot, filepath.FromSlash(raw))
		if !within(appRoot, resolved) {
			return "", coded(CodeManifest, "uninstall.remove "+raw+" escapes the app root", nil)
		}
	}

	if resolved == unit || resolved == appRoot || within(appRoot, resolved) {
		return resolved, nil
	}
	return "", coded(CodeManifest,
		"uninstall.remove "+raw+" is neither "+appRoot+" nor "+unit, nil)
}

// within reports whether target is root or below it. The relative result is
// the check: a ".." prefix means the path climbed out, and an absolute result
// means the two paths landed on different roots.
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel))
}

// verifyGone is the post-condition. Success is not "the loop ran" but "the unit
// and the version directory are no longer there".
func (i *Installer) verifyGone(app manifest.Manifest) error {
	if _, err := os.Stat(i.UnitPath(unitName(app))); err == nil {
		return coded(CodeUninstallIncomplete, "unit "+unitName(app)+" is still present", nil)
	}
	if _, err := os.Stat(i.VersionDir(app.ID, app.Dir())); err == nil {
		return coded(CodeUninstallIncomplete, "version directory for "+app.Dir()+" is still present", nil)
	}
	return i.verifyCurrent(app)
}

// Upgrade installs the new version beside the old one, tests it, switches the
// current symlink, restarts and probes; on any failure activate() rolls back.
// The lifecycle lives in activate so an upgrade via Install follows the same
// stop-before-start path.
func (i *Installer) Upgrade(ctx context.Context, app manifest.Manifest, p Progress) error {
	return i.Install(ctx, app, p)
}

// Start and Stop operate the unit without touching files.
func (i *Installer) Start(ctx context.Context, app manifest.Manifest) error {
	if app.IsDocker() {
		return i.startDocker(ctx, app)
	}
	if err := app.Runtime.ValidateForInstall(); err != nil {
		return coded(CodeManifest, err.Error(), nil)
	}
	if _, err := os.Stat(filepath.Join(i.Current(app.ID), app.Runtime.Executable)); err != nil {
		return coded(CodeNotInstalled, app.ID+" is not installed", err)
	}
	return i.backend.Start(ctx, app)
}

// Stop stops the unit.
func (i *Installer) Stop(ctx context.Context, app manifest.Manifest) error {
	if app.IsDocker() {
		return i.stopDocker(ctx, app)
	}
	if stale := i.staleAttempt(app); stale {
		return nil
	}
	return i.backend.Stop(ctx, app)
}

// Reload asks the service manager to re-read the app's configuration without
// restarting it: nginx keeps its listening sockets and php-fpm re-reads its
// pools. It writes nothing and takes no per-app lock, so the command's exit
// status is the whole answer.
func (i *Installer) Reload(ctx context.Context, app manifest.Manifest) error {
	if app.IsDocker() {
		return coded(CodeManifest, "runtime docker cannot reload; restart the container instead", nil)
	}
	if err := app.Runtime.ValidateForInstall(); err != nil {
		return coded(CodeManifest, err.Error(), nil)
	}
	// The unit carries an ExecReload only when the manifest names a signal. A
	// reload without one answers "Job type reload is not applicable", which is a
	// gap in the manifest, not a broken service: say so before calling systemd.
	if strings.TrimSpace(app.Runtime.ReloadSignal) == "" {
		return coded(CodeManifest, "manifest has no runtime.reload_signal: "+app.ID+" cannot be reloaded", nil)
	}
	if _, err := os.Stat(filepath.Join(i.Current(app.ID), app.Runtime.Executable)); err != nil {
		return coded(CodeNotInstalled, app.ID+" is not installed", err)
	}
	return i.backend.Reload(ctx, app)
}

// Running reports whether the service is up, through whichever backend runs it.
func (i *Installer) Running(ctx context.Context, app manifest.Manifest) (bool, error) {
	if app.IsDocker() {
		return i.runningDocker(ctx, app)
	}
	return i.backend.Running(ctx, app)
}

// abortActivation removes the process and tree this attempt created, puts
// current back and starts the version that was there before. cleanupFailed
// unregisters the failed unit, so rollback registers it again before starting
// the previous tree.
func (i *Installer) abortActivation(ctx context.Context, app manifest.Manifest, dir, previous string, hadPrevious bool, cause error) error {
	i.cleanupFailed(ctx, app, dir)
	if hadPrevious {
		i.rollback(ctx, app, previous)
	} else {
		i.dropCurrent(app)
	}
	i.forgetPrevious(app.ID)
	return cause
}

// rollback restores the previous version after a failed activation: stop the
// failed process, point current back, make the unit visible to systemd again,
// then start and probe the old tree. cleanupFailed unregisters the unit, so
// Register is not optional here.
func (i *Installer) rollback(ctx context.Context, app manifest.Manifest, previous string) {
	i.log.Warn("upgrade failed, rolling back", "app", app.ID, "to", previous)
	if err := i.backend.Stop(ctx, app); err != nil {
		i.log.Error("rollback stop", "err", err)
	}
	if err := i.pointCurrent(app.ID, previous); err != nil {
		i.log.Error("rollback symlink", "err", err)
		return
	}
	if err := i.backend.Register(ctx, app); err != nil {
		i.log.Error("rollback register", "err", err)
	}
	if err := i.backend.Settle(ctx, app); err != nil {
		i.log.Error("rollback settle", "err", err)
	}
	if err := i.backend.Start(ctx, app); err != nil {
		i.log.Error("rollback start", "err", err)
		return
	}
	if err := i.probe(ctx, ports(app)); err != nil {
		i.log.Error("rollback probe", "err", err)
	}
}

// cleanupFailed stops the failed process before deleting its tree and unit.
func (i *Installer) cleanupFailed(ctx context.Context, app manifest.Manifest, dir string) {
	if !app.IsFiles() {
		if err := i.backend.Stop(ctx, app); err != nil {
			i.log.Warn("stop failed activation", "app", app.ID, "err", err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		i.log.Warn("remove failed activation tree", "app", app.ID, "path", dir, "err", err)
	}
	if !app.IsFiles() {
		if err := i.backend.Unregister(ctx, app); err != nil {
			i.log.Warn("unregister failed activation", "app", app.ID, "err", err)
		}
	}
}

func (i *Installer) dropCurrent(app manifest.Manifest) {
	if err := os.Remove(i.Current(app.ID)); err != nil && !os.IsNotExist(err) {
		i.log.Warn("remove current after a failed install", "app", app.ID, "err", err)
	}
}

func (i *Installer) currentTarget(id string) (string, bool) {
	target, err := os.Readlink(i.Current(id))
	if err != nil {
		return "", false
	}
	return target, true
}

func (i *Installer) pointCurrent(id, dir string) error {
	link := i.Current(id)
	tmp := link + ".new"
	if err := ensureAppTreeDir(filepath.Dir(link)); err != nil {
		return coded("symlink_failed", "create app dir", err)
	}
	_ = os.Remove(tmp)
	if err := os.Symlink(dir, tmp); err != nil {
		return coded("symlink_failed", "point current at "+dir, err)
	}
	return os.Rename(tmp, link)
}

func progress(p Progress, pct int, step string) {
	if p != nil {
		p(pct, step)
	}
}

// testConfig runs the freshly unpacked binary with the manifest's test args,
// before systemd ever sees it.
func (i *Installer) testConfig(ctx context.Context, app manifest.Manifest, dir string) error {
	if err := app.Runtime.ValidateForInstall(); err != nil {
		return coded(CodeManifest, err.Error(), nil)
	}
	bin := filepath.Join(dir, app.Runtime.Executable)
	if _, err := os.Stat(bin); err != nil {
		return coded(CodeConfigTest, "runtime executable is missing: "+app.Runtime.Executable, err)
	}
	if len(app.Runtime.TestArgs) == 0 {
		return nil
	}
	args := expandRuntimeArgs(app.Runtime.TestArgs, dir)
	// Same account the unit runs as, so a config that is only valid for root
	// (an unreadable include, a directory only root may write) fails here rather
	// than at the first restart at 3am. setpriv is part of util-linux, present on
	// every Debian/Ubuntu base.
	out, err := i.env.RunAs(ctx, i.userFor(app), bin, args...)
	if err != nil {
		return coded(CodeConfigTest, "runtime test refused the managed config", fmt.Errorf("%w: %s", err, strings.TrimSpace(out)))
	}
	return nil
}

// staleAttempt reports whether this job is about a version that is no longer the
// one current points at.
//
// A job carries the app it was submitted for, not the version: when an install
// lands between the submit and the run, the uninstall that follows is about a
// tree that is not serving any more. Stopping the unit then would kill the new
// one, which is exactly the "succeeded but nothing is listening" failure this
// guard exists to prevent. It is a no-op, and it says so in the log.
func (i *Installer) staleAttempt(app manifest.Manifest) bool {
	target, ok := i.currentTarget(app.ID)
	if !ok {
		return false
	}
	if filepath.Base(filepath.Clean(target)) == app.Dir() {
		return false
	}
	i.log.Warn("stale_attempt_ignored",
		"app", app.ID, "job_version", app.Dir(), "current", filepath.Base(filepath.Clean(target)))
	return true
}
