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
	Unit   string // saopanel-job-<id>; systemd adds .scope
	Path   string
	Args   []string
	Env    []string
	Dir    string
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
	args := append([]string{"--scope", "--quiet"}, scopeUnitArgs(req.Unit, req.Path, req.Args)...)
	cmd := exec.Command("systemd-run", args...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdout, cmd.Stderr = req.Stdout, req.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("systemd-run %s: %w", req.Unit, err)
	}
	return &ScopeProcess{cmd: cmd, Unit: req.Unit + ".scope", PID: cmd.Process.Pid}, nil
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
