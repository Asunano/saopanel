package jobs

// The one place a job process is created (M2-C).
//
// Every job — cron_run, app install, backup — runs as its own scope under
// saopanel-jobs.slice with a memory ceiling. The panel and the agent never run
// the work in their own processes: they schedule it and relay what it prints.
// A job that cannot get a scope is refused, not run unbounded in the caller's
// cgroup.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
	"time"
)

// The envelope every job gets (M2-C §1). These are constants, not settings: a
// deployment that could raise them per job is a deployment where the panel can
// ask for an unbounded process.
const (
	ScopeSlice     = "saopanel-jobs"
	ScopeMemoryMax = "256M"
	ScopeCPUQuota  = "50%"
	ScopeRuntime   = 2 * time.Hour
)

// ScopeRequest is one job process: the unit name, the binary, and where its
// output goes.
type ScopeRequest struct {
	Unit string // saopanel-job-<id>; systemd adds .scope
	Path string
	Args []string
	Env  []string
	Dir  string
	// User is the identity the job runs as. Empty or "root" keeps the agent's
	// own identity; anything else is dropped to that user before the payload
	// starts, with no supplementary groups (a root task must be an explicit
	// choice, and an unrelated group must not ride along).
	User   string
	Stdout io.Writer
	Stderr io.Writer
}

// ScopeProcess is a running job scope.
type ScopeProcess struct {
	cmd  *exec.Cmd
	Unit string
	PID  int
}

// StartScope starts the process inside its own scope. It returns an error
// instead of falling back to a direct exec: a job without a cgroup is a job
// with no envelope, and the caller has no way to tell the operator that.
func StartScope(req ScopeRequest) (*ScopeProcess, error) {
	if req.Path == "" {
		return nil, errors.New("jobs: scope needs a binary")
	}
	path, payload, err := scopePayload(req.Path, req.Args, req.User)
	if err != nil {
		return nil, err
	}
	args := append([]string{"--scope", "--quiet"}, scopeUnitArgs(req.Unit, path, payload)...)
	cmd := exec.Command("systemd-run", args...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdout, cmd.Stderr = req.Stdout, req.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("systemd-run %s: %w", req.Unit, err)
	}
	return &ScopeProcess{cmd: cmd, Unit: req.Unit + ".scope", PID: cmd.Process.Pid}, nil
}

// setprivPath is where util-linux keeps the helper. A full path is used because
// the agent's PATH is not the operator's.
const setprivPath = "/usr/bin/setpriv"

// scopePayload returns the binary and argv systemd-run should start. Dropping
// to a user goes through setpriv while the caller is still root: systemd-run's
// own --uid leaves the caller's supplementary groups in place, which on a root
// agent would hand a saopanel job group 0.
func scopePayload(path string, args []string, runAs string) (string, []string, error) {
	if runAs == "" || runAs == RunAsRoot {
		return path, args, nil
	}
	u, err := user.Lookup(runAs)
	if err != nil {
		return "", nil, fmt.Errorf("jobs: run_as %q: %w", runAs, err)
	}
	if u.Uid == "0" {
		return "", nil, fmt.Errorf("jobs: run_as %q resolved to root", runAs)
	}
	if _, err := os.Stat(setprivPath); err != nil {
		return "", nil, fmt.Errorf("jobs: run_as %q needs %s: %w", runAs, setprivPath, err)
	}
	head := []string{
		"--reuid=" + u.Uid, "--regid=" + u.Gid, "--clear-groups", "--", path,
	}
	return setprivPath, append(head, args...), nil
}

// scopeUnitArgs is pure so the property list can be asserted without a manager.
func scopeUnitArgs(unit, path string, extra []string) []string {
	args := []string{
		"--unit=" + unit,
		"--slice=" + ScopeSlice,
		"-p", "MemoryMax=" + ScopeMemoryMax,
		"-p", "CPUQuota=" + ScopeCPUQuota,
		"-p", "RuntimeMaxSec=" + strconv.Itoa(int(ScopeRuntime.Seconds())) + "s",
		"--", path,
	}
	return append(args, extra...)
}

// Wait waits for the scope's main process.
func (p *ScopeProcess) Wait() error { return p.cmd.Wait() }

// Signal sends a signal to the scope through the manager, which also reaches
// whatever the job spawned. A manager that has already dropped the scope is not
// an error: the job is gone either way.
func (p *ScopeProcess) Signal(sig syscall.Signal) error {
	name := "SIGTERM"
	if sig == syscall.SIGKILL {
		name = "SIGKILL"
	}
	if err := exec.Command("systemctl", "kill", "--signal="+name, p.Unit).Run(); err == nil {
		return nil
	}
	if p.cmd.Process == nil {
		return os.ErrProcessDone
	}
	return p.cmd.Process.Signal(sig)
}
