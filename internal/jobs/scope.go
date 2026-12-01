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
	// starts, with no supplementary groups unless InitGroups is set. A root task
	// must be an explicit choice, and an unrelated group must not ride along.
	User string
	// InitGroups asks setpriv to initialise the target account's supplementary
	// groups instead of clearing them. Database socket jobs need this for the
	// shared saopanel-db group; ordinary jobs keep the cleared-group default.
	InitGroups bool
	Stdout     io.Writer
	Stderr     io.Writer
}

// ScopeProcess is a running job scope.
type ScopeProcess struct {
	cmd  *exec.Cmd
	Unit string
	PID  int
	// direct is true when no scope was created: the process is the job.
	direct bool
}

// Isolation is what the job actually got: a cgroup envelope, or a plain child
// with none. The panel records it with the job instead of claiming a ceiling.
func (p *ScopeProcess) Isolation() string {
	if p.direct {
		return "degraded"
	}
	return "systemd"
}

// systemdRun is a variable so a test can answer without a manager, and so the
// fallback below has one place to look.
var systemdRun = func() (string, bool) {
	path, err := exec.LookPath("systemd-run")
	return path, err == nil
}

// StartScope starts the process inside its own scope.
//
// On a host that is the scope and its envelope. A container has no systemd-run,
// and refusing every job there would mean a panel that can list apps and never
// install one, so the job starts as a plain child in its own session instead:
// same binary, same argv, same pipes, no cgroup. Isolation says so, and the
// caller relays it to the operator rather than pretending the ceiling exists.
func StartScope(req ScopeRequest) (*ScopeProcess, error) {
	if req.Path == "" {
		return nil, errors.New("jobs: scope needs a binary")
	}
	if _, ok := systemdRun(); !ok {
		// Containers have no systemd-run and often no setpriv. The direct path
		// drops privileges with syscall.Credential and GroupIds instead.
		return startDirectScope(req, req.Path, req.Args)
	}
	path, payload, err := scopePayloadWithGroups(req.Path, req.Args, req.User, req.InitGroups)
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

// startDirectScope is the no-systemd path: a child in its own session, dropped
// to the job's user when one was asked for. It carries no memory ceiling, which
// is exactly what Isolation reports.
func startDirectScope(req ScopeRequest, path string, payload []string) (*ScopeProcess, error) {
	cmd := exec.Command(path, payload...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdout, cmd.Stderr = req.Stdout, req.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if req.User != "" && req.User != RunAsRoot {
		u, err := user.Lookup(req.User)
		if err != nil {
			return nil, fmt.Errorf("jobs: run_as %q: %w", req.User, err)
		}
		uid, err1 := strconv.Atoi(u.Uid)
		gid, err2 := strconv.Atoi(u.Gid)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("jobs: run_as %q has no numeric id", req.User)
		}
		var groups []uint32
		if ids, err := u.GroupIds(); err == nil {
			for _, id := range ids {
				if g, err := strconv.Atoi(id); err == nil && g != gid {
					groups = append(groups, uint32(g))
				}
			}
		}
		cmd.SysProcAttr.Credential = &syscall.Credential{
			Uid: uint32(uid), Gid: uint32(gid), Groups: groups,
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("job %s: %w", req.Unit, err)
	}
	return &ScopeProcess{cmd: cmd, Unit: req.Unit, PID: cmd.Process.Pid, direct: true}, nil
}

// setprivPath is where util-linux keeps the helper. A full path is used because
// the agent's PATH is not the operator's.
const setprivPath = "/usr/bin/setpriv"

// scopePayload returns the binary and argv systemd-run should start. Dropping
// to a user goes through setpriv while the caller is still root: systemd-run's
// own --uid leaves the caller's supplementary groups in place, which on a root
// agent would hand a saopanel job group 0.
func scopePayload(path string, args []string, runAs string) (string, []string, error) {
	return scopePayloadWithGroups(path, args, runAs, false)
}

func scopePayloadWithGroups(path string, args []string, runAs string, initGroups bool) (string, []string, error) {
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
	groupFlag := "--clear-groups"
	if initGroups {
		groupFlag = "--init-groups"
	}
	head := []string{
		"--reuid=" + u.Uid, "--regid=" + u.Gid, groupFlag, "--", path,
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
	if p.direct {
		if p.cmd.Process == nil {
			return os.ErrProcessDone
		}
		// The child leads its own process group: signal the group so a shell
		// wrapper's children die with it.
		if err := syscall.Kill(-p.PID, sig); err == nil {
			return nil
		}
		return p.cmd.Process.Signal(sig)
	}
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
