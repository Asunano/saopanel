package appinstall

// The direct backend: the agent starts the app's process itself.
//
// It exists for machines without systemd — a container, mostly. What systemd
// would have given us is reimplemented in the small: a config test before the
// start, a detached child with its own process group, stdout/stderr in the log
// slot, a pid file for Stop/Running, and the manifest's reload signal. What is
// deliberately not reimplemented: restart-on-crash and boot-time start. A
// container's restart policy covers the second, and a service that dies stays
// down until the operator or the panel starts it again.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"saopanel/internal/appstore/manifest"
	"saopanel/internal/paths"
)

type directBackend struct{ i *Installer }

const (
	// directStartSettle is the window in which a freshly started process must
	// stay alive. A wrapper that exits immediately must not be reported as a
	// successful start just because exec.Cmd.Start() returned.
	directStartSettle = 500 * time.Millisecond
	directStartPoll   = 50 * time.Millisecond
)

func (d directBackend) Kind() string { return BackendDirect }

// Register has nothing to install: no unit, no daemon-reload. The log directory
// is the only thing the start needs to exist beforehand.
func (d directBackend) Register(ctx context.Context, app manifest.Manifest) error {
	if err := d.i.ensureAppRuntimeDirectory(app); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Dir(d.logPath(app)), 0o750)
}

func (d directBackend) Unregister(ctx context.Context, app manifest.Manifest) error {
	_ = os.Remove(d.pidPath(app))
	return nil
}

// Settle has nothing to reload: there is no daemon holding a file open.
func (d directBackend) Settle(ctx context.Context, app manifest.Manifest) error {
	_ = os.Remove(d.pidPath(app))
	return nil
}

func (d directBackend) Start(ctx context.Context, app manifest.Manifest) error {
	if err := app.Runtime.ValidateForInstall(); err != nil {
		return coded(CodeManifest, err.Error(), nil)
	}
	if err := d.i.ensureAppRuntimeDirectory(app); err != nil {
		return err
	}
	dir := d.i.Current(app.ID)
	bin := filepath.Join(dir, app.Runtime.Executable)
	if _, err := os.Stat(bin); err != nil {
		return coded(CodeNotInstalled, app.ID+" is not installed", err)
	}
	if pid, ok := d.pid(app); ok && processAlive(pid) {
		return nil
	}
	if err := d.configTest(ctx, app, dir, bin); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.logPath(app)), 0o750); err != nil {
		return coded(CodeUnpack, "create log dir", err)
	}
	logFile, err := os.OpenFile(d.logPath(app), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return coded(CodeUnpack, "open app log", err)
	}
	pid, err := d.spawn(app, dir, bin, logFile)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(d.pidPath(app)), 0o755); err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		return coded(CodeStartFailed, "create pid dir", err)
	}
	if err := os.WriteFile(d.pidPath(app), []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		return coded(CodeStartFailed, "write pid file", err)
	}
	if err := waitDirectStart(ctx, pid, directStartSettle); err != nil {
		_ = d.Stop(ctx, app)
		return coded(CodeStartFailed, "start "+app.ID, err)
	}
	if err := d.i.probe(ctx, ports(app)); err != nil {
		_ = d.Stop(ctx, app)
		return err
	}
	return nil
}

// spawn starts the direct child with the manifest's credentials and ambient
// capabilities. It is separate from Start so the lifecycle checks stay readable.
func (d directBackend) spawn(app manifest.Manifest, dir, bin string, logFile *os.File) (int, error) {
	cmd := exec.Command(bin, expandRuntimeArgs(app.Runtime.Args, dir)...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// Own session: the job child that starts the service exits immediately, and a
	// service in the caller's process group would die with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	d.dropPrivileges(cmd, app)
	if caps := ambientCapabilities(app); len(caps) > 0 {
		cmd.SysProcAttr.AmbientCaps = caps
	}

	if err := cmd.Start(); err != nil {
		logFile.Close()
		return 0, coded(CodeStartFailed, "start "+app.ID, err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	_ = logFile.Close()
	return pid, nil
}

func waitDirectStart(ctx context.Context, pid int, settle time.Duration) error {
	deadline := time.Now().Add(settle)
	for {
		if !processAlive(pid) {
			return errors.New("process exited during startup")
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(directStartPoll):
		}
	}
}

func (d directBackend) Stop(ctx context.Context, app manifest.Manifest) error {
	pid, ok := d.pid(app)
	if !ok {
		return nil
	}
	if !processAlive(pid) {
		_ = os.Remove(d.pidPath(app))
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return coded(CodeStopFailed, "signal "+app.ID, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			_ = os.Remove(d.pidPath(app))
			return nil
		}
		select {
		case <-ctx.Done():
			return coded(CodeStopFailed, "stop cancelled", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	_ = os.Remove(d.pidPath(app))
	return nil
}

func (d directBackend) Reload(ctx context.Context, app manifest.Manifest) error {
	pid, ok := d.pid(app)
	if !ok || !processAlive(pid) {
		return coded(CodeNotInstalled, app.ID+" is not running", nil)
	}
	sig, ok := reloadSignal(app.Runtime.ReloadSignal)
	if !ok {
		return coded(CodeManifest, "reload_signal "+app.Runtime.ReloadSignal+" is not supported", nil)
	}
	if err := syscall.Kill(pid, sig); err != nil {
		return coded(CodeStartFailed, "signal "+app.ID, err)
	}
	return nil
}

func (d directBackend) Running(ctx context.Context, app manifest.Manifest) (bool, error) {
	pid, ok := d.pid(app)
	if !ok {
		return false, nil
	}
	return processAlive(pid), nil
}

// configTest runs the manifest's test args exactly as the service will run: the
// same binary, the same arguments, the same account.
func (d directBackend) configTest(ctx context.Context, app manifest.Manifest, dir, bin string) error {
	if len(app.Runtime.TestArgs) == 0 {
		return nil
	}
	cmd := exec.CommandContext(ctx, bin, expandRuntimeArgs(app.Runtime.TestArgs, dir)...)
	cmd.Dir = dir
	d.dropPrivileges(cmd, app)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return coded(CodeConfigTest, "runtime test refused the managed config", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out))))
	}
	return nil
}

// dropPrivileges makes the child run as the app's account. A missing account is
// not fatal here: it is a container without the host's service users, and the
// child then runs as the agent (root inside that container).
func (d directBackend) dropPrivileges(cmd *exec.Cmd, app manifest.Manifest) {
	cmd.SysProcAttr = withCredentialGroup(cmd.SysProcAttr, d.i.userFor(app), d.i.groupFor(app))
}

// withCredential returns attr with the account's uid/gid attached, allocating
// the struct when the caller had none. It is pure so the nil case can be tested
// without root: the config test builds a bare exec.Cmd, and assigning into a nil
// SysProcAttr is a panic, not a fallback.
func withCredential(attr *syscall.SysProcAttr, name string) *syscall.SysProcAttr {
	return withCredentialGroup(attr, name, "")
}

// withCredentialGroup is withCredential plus the manifest's explicit runtime
// group. systemd sets both User= and Group=; a direct child that only sets the
// user's primary group creates sockets (MariaDB/PostgreSQL/Redis) with the
// wrong group, and the panel account cannot reach them.
func withCredentialGroup(attr *syscall.SysProcAttr, userName, groupName string) *syscall.SysProcAttr {
	if attr == nil {
		attr = &syscall.SysProcAttr{}
	}
	if userName == "" || userName == "root" || os.Geteuid() != 0 {
		return attr
	}
	u, err := user.Lookup(userName)
	if err != nil {
		return attr
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil {
		return attr
	}
	if groupName != "" {
		if g, err := user.LookupGroup(groupName); err == nil {
			if id, err := strconv.Atoi(g.Gid); err == nil {
				gid = id
			}
		}
	}
	// Supplementary groups come too: the socket php-fpm opens is 0660 owned by
	// its group, and nginx connects to it through membership. Dropping to the
	// bare gid made every fastcgi request fail with EACCES on a box where
	// `id saopanel` showed the right group — the process did not have it.
	var groups []uint32
	if ids, err := u.GroupIds(); err == nil {
		for _, id := range ids {
			if g, err := strconv.Atoi(id); err == nil && g != gid {
				groups = append(groups, uint32(g))
			}
		}
	}
	attr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups}
	return attr
}

// ambientCapabilities maps the manifest's capability names to Linux capability
// numbers. systemd turns these into AmbientCapabilities=; the direct backend
// must do the same, otherwise nginx is started as saopanel and cannot bind :80.
func ambientCapabilities(app manifest.Manifest) []uintptr {
	var out []uintptr
	for _, name := range app.Runtime.Capabilities {
		switch name {
		case "net_bind_service":
			out = append(out, 10) // CAP_NET_BIND_SERVICE
		}
	}
	return out
}

// pidPath lives on tmpfs, not in the app tree: a pid is meaningful only while
// the machine has not restarted, and a stale file on a volume made a recreated
// container believe the service was already up (the old pid belonged to
// something else by then).
func (d directBackend) pidPath(app manifest.Manifest) string {
	return filepath.Join(paths.RunDir(), "apps", app.ID+".pid")
}

func (d directBackend) pid(app manifest.Manifest) (int, bool) {
	raw, err := os.ReadFile(d.pidPath(app))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	// A pid reused by another process would answer "still running" for a service
	// that is gone, so the command line has to name this app's tree.
	cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return 0, false
	}
	// An empty command line means the child is between fork and exec, not that
	// the pid belongs to someone else: Running() right after Start() sees exactly
	// that window.
	marker := filepath.Join(d.i.root, app.ID) + string(os.PathSeparator)
	if len(cmdline) > 0 && !strings.Contains(string(cmdline), marker) {
		_ = os.Remove(d.pidPath(app))
		return 0, false
	}
	return pid, true
}

// logPath is the app's log in the layout's log slot: <root>/log/apps/<id>.log.
func (d directBackend) logPath(app manifest.Manifest) string {
	root := filepath.Dir(d.i.root) // <root>/apps -> <root>
	return filepath.Join(root, "log", "apps", app.ID+".log")
}

// processAlive is kill(0) plus one correction: a zombie is dead. The child is
// released so the agent does not wait on it, and until its parent reaps it
// kill(0) still succeeds — counting that as "running" made Stop wait out its
// full timeout on a process that had already exited.
func processAlive(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return errors.Is(err, syscall.EPERM)
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	if i := strings.LastIndexByte(string(raw), ')'); i >= 0 && i+2 < len(raw) {
		return raw[i+2] != 'Z'
	}
	return true
}

func reloadSignal(name string) (syscall.Signal, bool) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "HUP":
		return syscall.SIGHUP, true
	case "USR1":
		return syscall.SIGUSR1, true
	case "USR2":
		return syscall.SIGUSR2, true
	case "QUIT":
		return syscall.SIGQUIT, true
	case "TERM":
		return syscall.SIGTERM, true
	default:
		return 0, false
	}
}
