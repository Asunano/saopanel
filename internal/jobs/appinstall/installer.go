package appinstall

// The five-step install of 06 §5.5, with the rollback that makes it safe to
// retry: fetch → verify → unpack beside the target → test the binary → register
// and start the unit → probe. Any failure after unpack removes what this run
// created and puts the previous version back.
//
// Nothing here touches /etc/nginx or any distro package: the app lives under
// <apps>/<id>/<version>-<build>/ and the unit is <unit dir>/saopanel-<id>.service.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"saopanel/internal/appstore/manifest"
)

// Codes the module maps onto the wire. They are stable.
const (
	CodeIncompatible = "app_incompatible"
	CodeDownload     = "download_failed"
	CodeChecksum     = "checksum_mismatch"
	CodeUnpack       = "unpack_failed"
	CodeConfigTest   = "config_test_failed"
	CodeUnit         = "unit_failed"
	CodeProbe        = "probe_failed"
	CodeBusy         = "app_busy"
	CodeNotInstalled = "not_installed"
	// CodeManifest is a manifest this deployment refuses to act on: an empty or
	// escaping uninstall list, a unit that is not ours.
	CodeManifest = "manifest_invalid"
	// CodeUninstallIncomplete is "the removal reported success but the unit or
	// the tree is still there".
	CodeUninstallIncomplete = "uninstall_incomplete"
	// CodeRuntimeMissing is an old manifest that has no runtime executable.
	CodeRuntimeMissing = "runtime_missing"
	// CodeCurrentDangling is current/ pointing at a tree that has no runtime
	// executable: a unit that can never start, wearing the label of an
	// installed app.
	CodeCurrentDangling = "current_dangling"
)

// Error is a coded install failure.
type Error struct {
	Code string
	Msg  string
	Err  error
}

// CodeOf splits an installer error into the code a client branches on and a
// message a human can read. Anything that is not an *Error is "internal".
func CodeOf(err error) (code, msg string) {
	var e *Error
	if errors.As(err, &e) {
		if e.Err != nil {
			return e.Code, e.Msg + ": " + e.Err.Error()
		}
		return e.Code, e.Msg
	}
	return "internal", err.Error()
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Msg + ": " + e.Err.Error()
	}
	return e.Code + ": " + e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// Coded builds a coded error for callers outside this package.
func Coded(code, msg string, err error) *Error { return coded(code, msg, err) }

func coded(code, msg string, err error) *Error { return &Error{Code: code, Msg: msg, Err: err} }

// Progress receives coarse progress for the UI. It runs on the installer's
// goroutine, so a slow consumer slows the install.
type Progress func(pct int, step string)

// Options wires an Installer.
type Options struct {
	// AppsRoot is where versioned app trees live (/var/lib/saopanel/apps).
	AppsRoot string
	// UnitDir is where units are written (/etc/systemd/system).
	UnitDir string
	Env     Env
	Logger  *slog.Logger
	Now     func() time.Time
	// ServiceUser is the account the managed units run as. Empty means
	// "saopanel", the account install.sh creates.
	ServiceUser string
}

// Installer installs, upgrades and removes one app at a time per id.
type Installer struct {
	root        string
	unit        string
	env         Env
	log         *slog.Logger
	now         func() time.Time
	serviceUser string
	locks       sync.Map // id → *sync.Mutex
}

// New validates the wiring.
func New(o Options) (*Installer, error) {
	if o.AppsRoot == "" || o.UnitDir == "" || o.Env == nil {
		return nil, errors.New("installer: apps root, unit dir and env are required")
	}
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	user := o.ServiceUser
	if user == "" {
		user = "saopanel"
	}
	return &Installer{root: o.AppsRoot, unit: o.UnitDir, env: o.Env, log: log, now: now,
		serviceUser: user}, nil
}

// lock takes the per-app mutex, or reports that another operation holds it.
func (i *Installer) lock(id string) (func(), error) {
	mu, _ := i.locks.LoadOrStore(id, &sync.Mutex{})
	m := mu.(*sync.Mutex)
	if !m.TryLock() {
		return nil, coded(CodeBusy, "another operation on "+id+" is in progress", nil)
	}
	return m.Unlock, nil
}

// VersionDir is <apps>/<id>/<version>-<build>.
func (i *Installer) VersionDir(id, dir string) string {
	return filepath.Join(i.root, id, dir)
}

// Current is the symlink the unit points at.
func (i *Installer) Current(id string) string { return filepath.Join(i.root, id, "current") }

// UnitPath is the unit file this panel owns.
func (i *Installer) UnitPath(unit string) string {
	return filepath.Join(i.unit, unit+".service")
}

// Install fetches and starts one version, replacing nothing.
func (i *Installer) Install(ctx context.Context, app manifest.Manifest, p Progress) error {
	unlock, err := i.lock(app.ID)
	if err != nil {
		return err
	}
	defer unlock()

	// A manifest that cannot describe its own removal is refused before anything
	// is unpacked: an app you cannot uninstall is worse than an app you cannot
	// install.
	if _, err := i.uninstallPlan(app); err != nil {
		return err
	}
	if strings.TrimSpace(app.Runtime.Executable) == "" {
		return coded(CodeRuntimeMissing,
			"manifest has no runtime.executable; re-render the app manifest", nil)
	}
	if err := app.Runtime.ValidateForInstall(); err != nil {
		return coded(CodeManifest, err.Error(), nil)
	}
	dir := i.VersionDir(app.ID, app.Dir())
	progress(p, 5, "检查架构")
	if err := app.Compatible(i.env.Arch()); err != nil {
		return coded(CodeIncompatible, err.Error(), nil)
	}
	if _, err := os.Stat(filepath.Join(dir, app.Runtime.Executable)); err == nil {
		return i.activate(ctx, app, dir, p) // a retry after a failed start must not redownload
	}
	if err := i.stage(ctx, app, dir, p); err != nil {
		return err
	}
	return i.activate(ctx, app, dir, p)
}

// stage puts the new version on disk: download, checksum, unpack, config test.
func (i *Installer) stage(ctx context.Context, app manifest.Manifest, dir string, p Progress) error {
	if err := i.ensureAppsRoot(); err != nil {
		return coded(CodeDownload, "create app root", err)
	}
	// The app directory has to exist before the download can land in it, and the
	// archive is cleaned up even when the checksum rejects it: a failed install
	// must leave the app directory exactly as it found it.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return coded(CodeDownload, "create app dir", err)
	}
	archive := dir + ".tar.gz"
	defer os.Remove(archive)
	progress(p, 15, "下载安装包")
	if err := i.fetch(ctx, app, archive); err != nil {
		return err
	}
	progress(p, 45, "解包")
	if err := i.unpack(archive, dir+".tmp"); err != nil {
		os.RemoveAll(dir + ".tmp")
		return err
	}
	if err := os.Rename(dir+".tmp", dir); err != nil {
		os.RemoveAll(dir + ".tmp")
		return coded(CodeUnpack, "move into place", err)
	}
	// The managed config keeps its pid and temp files inside the prefix, and
	// nginx only creates the leaf directory: without these the config test (and
	// the service) fails with "mkdir() ... No such file or directory" on a fresh
	// machine. They are created before -t, which is the first thing that needs
	// them, and owned by the account the unit runs as.
	if err := i.makeRuntimeDirs(app, dir); err != nil {
		os.RemoveAll(dir)
		return err
	}

	progress(p, 65, "校验配置")
	if err := i.testConfigWithCurrent(ctx, app, dir); err != nil {
		os.RemoveAll(dir)
		return err
	}
	return nil
}

// ensureAppsRoot creates the shared apps directory and, when this process is
// root (the agent), hands it to the service account. The panel runs as that
// account and must be able to create a sibling directory for a Web App; an
// apps root created by an earlier root-run app install would otherwise be
// writable only by root.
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

// testConfigWithCurrent points current at the newly unpacked tree for the
// duration of the config test, then restores the previous link. Packages such
// as PHP-FPM keep paths relative to current/; a first install has no current/
// yet, so testing before activate used to fail every clean install.
func (i *Installer) testConfigWithCurrent(ctx context.Context, app manifest.Manifest, dir string) error {
	previous, hadPrevious := i.currentTarget(app.ID)
	if hadPrevious && !usable(app, previous) {
		hadPrevious = false
	}
	if err := i.pointCurrent(app.ID, dir); err != nil {
		return err
	}
	testErr := i.testConfig(ctx, app, dir)
	if hadPrevious {
		if restoreErr := i.pointCurrent(app.ID, previous); restoreErr != nil {
			i.log.Warn("restore current after config test", "app", app.ID, "err", restoreErr)
		}
	} else if err := os.Remove(i.Current(app.ID)); err != nil && !os.IsNotExist(err) {
		i.log.Warn("remove current after config test", "app", app.ID, "err", err)
	}
	return testErr
}

// activate registers the unit, starts it, probes it and points current at it.
func (i *Installer) activate(ctx context.Context, app manifest.Manifest, dir string, p Progress) error {
	unit := unitName(app)
	// current/ is what the unit executes, so it has to point at the new tree
	// before anything starts. Doing this last meant a first install exec'd a
	// dangling symlink (203/EXEC) and an upgrade restarted the old binary.
	previous, hadPrevious := i.currentTarget(app.ID)
	if hadPrevious && !usable(app, previous) {
		// Pointing back at a tree that is gone would only move the breakage.
		hadPrevious = false
	}
	if err := i.rememberPrevious(app.ID, previous); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err := i.pointCurrent(app.ID, dir); err != nil {
		os.RemoveAll(dir)
		i.forgetPrevious(app.ID)
		return err
	}
	rollback := func() {
		i.forgetPrevious(app.ID)
		if hadPrevious {
			_ = i.pointCurrent(app.ID, previous)
		} else if err := os.Remove(i.Current(app.ID)); err != nil && !os.IsNotExist(err) {
			i.log.Warn("remove current after a failed install", "app", app.ID, "err", err)
		}
	}
	progress(p, 80, "注册服务")
	if err := i.writeUnit(app); err != nil {
		_ = os.Remove(dir)
		rollback()
		return err
	}
	if err := i.startUnit(ctx, unit); err != nil {
		i.cleanupFailed(ctx, unit, dir)
		rollback()
		return err
	}
	progress(p, 95, "探活")
	if err := i.probe(ctx, ports(app)); err != nil {
		i.cleanupFailed(ctx, unit, dir)
		rollback()
		return err
	}
	i.forgetPrevious(app.ID)
	progress(p, 100, "已启动")
	return i.verifyCurrent(app)
}

// Cleanup puts the box back the way the attempt found it.
//
// It exists because a cancelled job dies by signal and cannot clean up after
// itself: the parent calls this after the child is gone. Removing the half
// unpacked tree is the easy half. The half that was wrong: a first install left
// current/ pointing at the deleted tree and a unit behind, and a reinstall left
// the previously working version stopped instead of putting it back.
func (i *Installer) Cleanup(ctx context.Context, app manifest.Manifest) {
	dir := i.VersionDir(app.ID, app.Dir())
	for _, path := range []string{dir, dir + ".tmp", dir + ".tar.gz"} {
		if err := os.RemoveAll(path); err != nil {
			i.log.Warn("cleanup after a failed install", "path", path, "err", err)
		}
	}
	// Stop the unit before anything else. Removing a unit file does not stop what
	// it started: without this, cancelling an install that had already reached
	// "start" left an nginx master running with no unit pointing at it, and the
	// next install fought it for port 80.
	unit := unitName(app)
	if _, err := i.env.Systemctl(ctx, "disable", "--now", unit); err != nil {
		i.log.Warn("stop the unit being cancelled", "unit", unit, "err", err)
	}

	previous, recorded := i.readPrevious(app.ID)
	i.forgetPrevious(app.ID)

	if recorded && usable(app, previous) && previous != dir {
		// There was a working version before this attempt: it is the version that
		// has to be running when the dust settles.
		i.log.Info("cleanup.restore", "app", app.ID, "previous", previous)
		if err := i.restore(ctx, app, previous); err != nil {
			i.log.Warn("could not restore the previous version", "app", app.ID, "err", err)
		}
		return
	}
	// Nothing was installed before: leave no trace of the attempt, not even a
	// symlink into a directory that no longer exists.
	i.log.Info("cleanup.fresh", "app", app.ID)
	if err := os.Remove(i.Current(app.ID)); err != nil && !os.IsNotExist(err) {
		i.log.Warn("remove current after a cancelled first install", "app", app.ID, "err", err)
	}
	if err := os.Remove(i.UnitPath(unit)); err != nil && !os.IsNotExist(err) {
		i.log.Warn("remove unit after a cancelled first install", "app", app.ID, "err", err)
	}
	_, _ = i.env.Systemctl(ctx, "reset-failed", unit)
	_, _ = i.env.Systemctl(ctx, "daemon-reload")
	if err := i.verifyCurrent(app); err != nil {
		i.log.Error("current is not honest after cleanup", "app", app.ID, "err", err)
	}
}

// probe waits for the service to answer its health endpoint.
func (i *Installer) probe(ctx context.Context, ports []int) error {
	if len(ports) == 0 {
		return nil
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", ports[0])
	// systemd needs a moment to fork the unit, and nginx needs a moment to bind.
	// One curl was never the question: give it 30s of retries before calling the
	// install failed.
	deadline := i.now().Add(30 * time.Second)
	var last error
	for i.now().Before(deadline) {
		code, err := i.env.Probe(ctx, url)
		if err == nil && code == 200 {
			return nil
		}
		last = err
		select {
		case <-ctx.Done():
			return coded(CodeProbe, "probe cancelled", ctx.Err())
		case <-time.After(300 * time.Millisecond):
		}
	}
	return coded(CodeProbe, "the service did not answer "+url, last)
}
