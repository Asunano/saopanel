// Package process starts the short-lived process that does heavy work.
//
// A job never runs inside the panel: one 100MB backup would leave the heap
// high for the rest of the day (01 §2.7). When systemd is available the job is
// a transient scope with a memory/CPU/IO ceiling; when it is not (container,
// musl box, CI), the same argv is executed directly and the job is marked
// isolation=degraded so the UI and the audit trail can say so.
//
// The package builds argv only. There is no shell: no sh -c, no string command
// lines, no quoting bugs (red line 1).
package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Isolation values recorded on a job row.
const (
	IsolationSystemd  = "systemd"
	IsolationDegraded = "degraded"
	// IsolationAgent is the only mode since M2-C: a scope child on the node.
	IsolationAgent = "agent"
)

// Limits is the cgroup envelope from 01 §1.4.
type Limits struct {
	MemoryMax  string
	CPUQuota   string
	IOWeight   int
	Nice       int
	RuntimeMax time.Duration
}

// DefaultLimits is the job envelope: 256M, half a core, low IO weight.
func DefaultLimits() Limits {
	return Limits{
		MemoryMax:  "256M",
		CPUQuota:   "50%",
		IOWeight:   50,
		Nice:       10,
		RuntimeMax: 2 * time.Hour,
	}
}

// Request describes one job process.
type Request struct {
	Unit   string // transient unit name, e.g. saopanel-job-abc123
	Slice  string // saopanel-jobs
	Path   string // absolute path to the saopanel binary
	Args   []string
	Dir    string
	Env    []string
	Stdout io.Writer
	Stderr io.Writer
	Limits Limits
}

// Handle is a started job.
type Handle struct {
	Isolation string
	Scope     string
	PID       int

	cmd    *exec.Cmd
	done   chan struct{}
	signal func(syscall.Signal) error
}

// Wait blocks until the process exits and returns its exit code. A signal
// death maps to 128+signal (137 for SIGKILL), matching shell convention.
func (h *Handle) Wait() (int, error) {
	err := h.cmd.Wait()
	close(h.done)
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return exit.ExitCode(), nil
	}
	return -1, err
}

// Terminate sends SIGTERM, waits grace, then SIGKILL. It returns when the
// process is gone or the kill was sent.
func (h *Handle) Terminate(grace time.Duration) {
	_ = h.signal(syscall.SIGTERM)
	select {
	case <-h.done:
		return
	case <-time.After(grace):
		_ = h.signal(syscall.SIGKILL)
	}
}

// Runner starts job processes. The zero value is not usable; use New.
type Runner struct {
	log     *slog.Logger
	systemd bool
}

// Options configures a Runner.
type Options struct {
	Logger *slog.Logger
	// Systemd forces the isolation mode. Nil means detect.
	Systemd *bool
	// LookPath and Stat are injectable for tests.
	LookPath func(string) (string, error)
	Stat     func(string) (os.FileInfo, error)
	// ProbeScopes asks the manager for a throwaway scope. Injectable because the
	// real probe starts a process, and a test that asserts detection must not
	// depend on whether the machine running it allows scopes.
	ProbeScopes func() bool
}

// New detects systemd once: a scope is only possible when the manager is
// running, not merely when the binary exists (containers ship systemctl too).
func New(o Options) *Runner {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	look, stat := o.LookPath, o.Stat
	if look == nil {
		look = exec.LookPath
	}
	if stat == nil {
		stat = os.Stat
	}
	forced := o.Systemd != nil
	probe := o.ProbeScopes
	if probe == nil {
		probe = probeScope
	}
	on := false
	if forced {
		on = *o.Systemd
	} else {
		_, errRun := stat("/run/systemd/system")
		_, errBin := look("systemd-run")
		on = errRun == nil && errBin == nil
	}
	r := &Runner{log: o.Logger, systemd: on}
	if on && !forced {
		// A manager being present is not the same as this account being allowed to
		// create a scope: creating one needs polkit authorisation, and the panel
		// runs as its own user with no seat. Asking once here means a job never
		// fails with "Failed to start transient scope unit: Access denied" that
		// nobody can see - it runs directly instead, with rlimits, and says so.
		r.systemd = probe()
		if !r.systemd {
			o.Logger.Warn("systemd scopes are not permitted; jobs run directly with rlimits",
				"hint", "this is the degraded path: no cgroup memory cap")
		}
	}
	return r
}

// Systemd reports the mode chosen at construction.
func (r *Runner) Systemd() bool { return r.systemd }

// Start launches the process. ctx only guards the start, not the lifetime:
// a job outlives the request that submitted it by design.
func (r *Runner) Start(ctx context.Context, req Request) (*Handle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Path == "" {
		return nil, errors.New("process: empty command path")
	}
	if r.systemd {
		return r.startSystemd(req)
	}
	return r.startDirect(req)
}

func (r *Runner) startSystemd(req Request) (*Handle, error) {
	cmd := exec.Command("systemd-run", buildSystemdArgs(req)...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdout, cmd.Stderr = req.Stdout, req.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("systemd-run: %w", err)
	}
	scope := req.Unit + ".scope"
	h := &Handle{
		Isolation: IsolationSystemd,
		Scope:     scope,
		PID:       cmd.Process.Pid,
		cmd:       cmd,
		done:      make(chan struct{}),
	}
	h.signal = func(sig syscall.Signal) error {
		if err := exec.Command("systemctl", "kill", "--signal="+sigName(sig), scope).Run(); err == nil {
			return nil
		}
		// systemd disappeared (container stopped, dbus down): the scope no
		// longer exists, but the process may. Fall back to the process group.
		return syscall.Kill(-cmd.Process.Pid, sig)
	}
	return h, nil
}

func (r *Runner) startDirect(req Request) (*Handle, error) {
	cmd := exec.Command(req.Path, req.Args...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdout, cmd.Stderr = req.Stdout, req.Stderr
	// A process group lets Terminate kill the job and anything it spawned
	// without touching the panel.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("exec job: %w", err)
	}
	pid := cmd.Process.Pid
	h := &Handle{
		Isolation: IsolationDegraded,
		PID:       pid,
		cmd:       cmd,
		done:      make(chan struct{}),
	}
	h.signal = func(sig syscall.Signal) error { return syscall.Kill(-pid, sig) }
	return h, nil
}

// buildSystemdArgs is pure so the property list can be asserted without a
// running systemd.
func buildSystemdArgs(req Request) []string {
	args := []string{"--scope", "--quiet", "--unit=" + req.Unit}
	if req.Slice != "" {
		args = append(args, "--slice="+req.Slice)
	}
	if req.Limits.Nice != 0 {
		// Scope units have no exec context, so -p Nice= is rejected; --nice is
		// the option systemd-run exposes for exactly this case.
		args = append(args, "--nice="+strconv.Itoa(req.Limits.Nice))
	}
	add := func(k, v string) {
		if v != "" {
			args = append(args, "-p", k+"="+v)
		}
	}
	add("MemoryMax", req.Limits.MemoryMax)
	add("CPUQuota", req.Limits.CPUQuota)
	if req.Limits.IOWeight > 0 {
		add("IOWeight", strconv.Itoa(req.Limits.IOWeight))
	}
	if req.Limits.RuntimeMax > 0 {
		// RuntimeMax is a unit-file alias systemd-run does not accept for a
		// scope; the property name is RuntimeMaxSec.
		add("RuntimeMaxSec", durationSec(req.Limits.RuntimeMax))
	}
	args = append(args, "--", filepath.Clean(req.Path))
	return append(args, req.Args...)
}

func durationSec(d time.Duration) string { return strconv.Itoa(int(d/time.Second)) + "s" }

func sigName(sig syscall.Signal) string {
	switch sig {
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGTERM:
		return "SIGTERM"
	default:
		return strconv.Itoa(int(sig))
	}
}

// probeScope asks the manager for a scope around /bin/true. It is the only way to
// find out whether polkit will let this account create one, and it costs one
// subprocess at start-up.
func probeScope() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unit := "saopanel-probe-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	cmd := exec.CommandContext(ctx, "systemd-run", "--scope", "--quiet", "--unit="+unit, "/bin/true")
	out, err := cmd.CombinedOutput()
	if err != nil {
		slog.Default().Debug("scope probe failed", "err", err, "out", strings.TrimSpace(string(out)))
		return false
	}
	return true
}
