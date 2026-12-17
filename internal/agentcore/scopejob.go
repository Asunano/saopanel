package agentcore

// Every job the panel asks for runs here as a scope child (M2-C §1/§2). The
// agent never runs an installer or a command in its own process: it writes the
// spec, starts `saopanel-agent run-job` under saopanel-jobs.slice, and relays
// the child's JSONL frames onto the websocket.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/jobs"
	"saopanel/pkg/protocol"
)

const jobScopePrefix = "saopanel-job-"

// jobRoot is where the per-run directories live: the installation root, not the
// agent's private state dir. DataDir is etc/agent, which the layout gives
// 1770 root:saopanel so the panel can publish its public key there; widening it
// to 0711 for a job would take that away. Root is where node-level shared data
// belongs (agentRoot falls back to DataDir on a bare agent install).
func (a *Agent) jobRoot() string { return filepath.Join(agentRoot(a.opts), "jobs") }

// jobDir is the per-run directory for one job id. The id is base-cleaned: a
// frame must not be able to step outside the jobs root with ".." in its id.
func (a *Agent) jobDir(id string) string {
	return filepath.Join(a.jobRoot(), filepath.Base(id))
}

// runScopedJob is the whole body of one run: spec file → scope → frames.
func (a *Agent) runScopedJob(ctx context.Context, out chan<- protocol.Frame, run protocol.JobRun) protocol.JobResult {
	dir := a.jobDir(run.ID)
	specPath := filepath.Join(dir, "spec.json")
	owner, err := a.prepareJobDir(a.jobRoot(), dir, run.RunAs)
	if err != nil {
		return failed(run.ID, "scope_failed", err.Error())
	}
	defer os.RemoveAll(dir)
	if err := jobs.WriteDetachedSpec(specPath, a.detachedSpec(run)); err != nil {
		return failed(run.ID, "scope_failed", "cannot write spec: "+err.Error())
	}
	if owner != nil {
		if err := os.Chown(specPath, owner.uid, owner.gid); err != nil {
			return failed(run.ID, "scope_failed", "cannot hand the spec to "+run.RunAs+": "+err.Error())
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return failed(run.ID, "scope_failed", "cannot find agent binary: "+err.Error())
	}
	proc, reader, err := startJobScopeWithGroups(exe, specPath, dir, run.ID, run.RunAs,
		run.RunAs == jobs.RunAsService && run.Database != nil && run.Database.Socket != "")
	if err != nil {
		return failed(run.ID, "scope_failed", err.Error())
	}
	defer reader.close()
	relay := &scopeRelay{id: run.ID, out: out, ctx: ctx}
	// Say which isolation the job actually got: a container has no systemd and
	// the job runs as a plain child, which is the difference between "capped at
	// 256M" and "not capped at all".
	relay.log("info", "job isolation="+proc.Isolation()+" unit="+proc.Unit)
	stop := make(chan struct{})
	defer close(stop)
	w := newScopeWait(ctx, proc, stop)
	reader.pump(relay)
	w.wait()
	// Wait returns when systemd-run exits, but the frames it wrote may still be
	// in the pipe. Drain before deciding the result.
	reader.wait(2 * time.Second)
	return relay.finish(ctx, w.err)
}

// startJobScope wires the pipes: stdout carries frames, stderr carries the
// child's own complaints (one line each).
func startJobScope(exe, specPath, dir, id, runAs string) (*jobs.ScopeProcess, *scopeReader, error) {
	return startJobScopeWithGroups(exe, specPath, dir, id, runAs, false)
}

func startJobScopeWithGroups(exe, specPath, dir, id, runAs string, initGroups bool) (*jobs.ScopeProcess, *scopeReader, error) {
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return nil, nil, err
	}
	proc, err := jobs.StartScope(jobs.ScopeRequest{
		Unit: jobScopePrefix + id, Path: exe,
		Args: []string{"run-job", "--spec", specPath},
		Env:  os.Environ(), Dir: dir, User: runAs, InitGroups: initGroups,
		Stdout: outW, Stderr: errW,
	})
	outW.Close()
	errW.Close()
	if err != nil {
		outR.Close()
		errR.Close()
		return nil, nil, err
	}
	return proc, &scopeReader{stdout: outR, stderr: errR}, nil
}

// jobOwner is the user a job directory was handed to.
type jobOwner struct{ uid, gid int }

// prepareJobDir creates the per-run directory and, for a run as another user,
// makes the jobs root traversable and gives that user the per-run directory.
// Only the jobs root itself is touched (0711: enter, not list); its parents —
// in particular etc/agent, which is 1770 root:saopanel for the panel's public
// key — keep the mode the installer gave them.
func (a *Agent) prepareJobDir(jobsDir, dir, runAs string) (*jobOwner, error) {
	if err := os.MkdirAll(jobsDir, 0o711); err != nil {
		return nil, errors.New("cannot create job root: " + err.Error())
	}
	// MkdirAll honours the umask and leaves an existing directory alone, so the
	// mode is set explicitly: 0711 is what lets a job user walk to its own dir.
	if err := os.Chmod(jobsDir, 0o711); err != nil {
		return nil, fmt.Errorf("cannot open job path %s: %w", jobsDir, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errors.New("cannot create job dir: " + err.Error())
	}
	if runAs == "" || runAs == jobs.RunAsRoot {
		return nil, nil
	}
	u, err := user.Lookup(runAs)
	if err != nil {
		return nil, fmt.Errorf("run_as %q: %w", runAs, err)
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return nil, fmt.Errorf("run_as %q: bad uid %q", runAs, u.Uid)
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil {
		return nil, fmt.Errorf("run_as %q: bad gid %q", runAs, u.Gid)
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		return nil, fmt.Errorf("cannot hand the job dir to %s: %w", runAs, err)
	}
	return &jobOwner{uid: uid, gid: gid}, nil
}

// scopeWait kills the scope when the link is cancelled.
type scopeWait struct {
	proc *jobs.ScopeProcess
	err  error
}

func newScopeWait(ctx context.Context, proc *jobs.ScopeProcess, stop <-chan struct{}) *scopeWait {
	w := &scopeWait{proc: proc}
	rt.Go("agent.scope.kill."+proc.Unit, func(context.Context) {
		select {
		case <-ctx.Done():
			_ = proc.Signal(syscall.SIGKILL)
		case <-stop:
		}
	})
	return w
}

func (w *scopeWait) wait() { w.err = w.proc.Wait() }

// scopeReader drains both pipes. Frames are read before Wait returns because the
// pipes close when the child exits.
type scopeReader struct {
	stdout, stderr *os.File
	wg             sync.WaitGroup
}

func (r *scopeReader) pump(relay *scopeRelay) {
	r.wg.Add(2)
	rt.Go("agent.scope.stdout", func(context.Context) { defer r.wg.Done(); scanLines(r.stdout, relay.frame) })
	rt.Go("agent.scope.stderr", func(context.Context) { defer r.wg.Done(); scanLines(r.stderr, relay.stderr) })
}

// wait bounds the drain: a grandchild holding the write end must not block the
// result forever.
func (r *scopeReader) wait(budget time.Duration) {
	done := make(chan struct{})
	rt.Go("agent.scope.drain", func(context.Context) { r.wg.Wait(); close(done) })
	select {
	case <-done:
	case <-time.After(budget):
		_ = r.stdout.Close()
		_ = r.stderr.Close()
		<-done
	}
}

func (r *scopeReader) close() {
	_ = r.stdout.Close()
	_ = r.stderr.Close()
	r.wg.Wait()
}

func scanLines(f *os.File, fn func(string)) {
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
}

// scopeRelay translates the child's frames and remembers the one result.
type scopeRelay struct {
	id  string
	ctx context.Context
	out chan<- protocol.Frame
	seq atomic.Int64
	mu  sync.Mutex
	res *protocol.JobResult
}

func (r *scopeRelay) stderr(line string) {
	if line != "" {
		r.log("error", line)
	}
}

func (r *scopeRelay) frame(line string) {
	var f jobs.DetachedFrame
	if err := json.Unmarshal([]byte(line), &f); err != nil {
		r.log("warn", "unparsable child frame: "+line)
		return
	}
	switch f.Type {
	case jobs.FrameProgress:
		r.progress(f.Percent, f.Message)
	case jobs.FrameLog:
		r.log(f.Level, f.Line)
	case jobs.FrameResult:
		r.mu.Lock()
		r.res = &protocol.JobResult{ID: r.id, OK: f.OK, Code: f.Code, Msg: f.Msg}
		r.mu.Unlock()
	default:
		r.log("warn", "unknown child frame type "+f.Type)
	}
}

func (r *scopeRelay) progress(pct int, msg string) {
	r.send(protocol.Frame{Type: protocol.TypeJobProgress,
		JobProgress: &protocol.JobProgress{ID: r.id, Percent: pct, Message: msg}})
}

func (r *scopeRelay) log(level, line string) {
	if line == "" {
		return
	}
	r.send(protocol.Frame{Type: protocol.TypeJobLog,
		JobLog: &protocol.JobLog{ID: r.id, Seq: r.seq.Add(1), Level: level, Stream: "stdout", Line: line}})
}

// send blocks instead of dropping: a job's log is the record the operator
// checks after the fact, and the queue in front of the socket is eight frames
// deep. Waiting on the writer is backpressure on the job, not lost evidence.
func (r *scopeRelay) send(f protocol.Frame) {
	select {
	case r.out <- f:
	case <-r.ctx.Done():
	}
}

// finish picks the terminal result: the child's own frame first, else what the
// process did, else the reason the caller cancelled.
func (r *scopeRelay) finish(ctx context.Context, waitErr error) protocol.JobResult {
	r.mu.Lock()
	res := r.res
	r.mu.Unlock()
	if ctx.Err() != nil {
		return protocol.JobResult{ID: r.id, Code: "canceled", Msg: "job canceled"}
	}
	if res == nil {
		msg := "job process exited without a result"
		if waitErr != nil {
			msg = fmt.Sprintf("%s: %v", msg, waitErr)
		}
		return failed(r.id, "job_failed", msg)
	}
	if res.OK && waitErr != nil {
		return failed(r.id, "job_failed", "child reported success but exited: "+waitErr.Error())
	}
	res.ExitCode = exitCodeOf(waitErr)
	return *res
}

// exitCodeOf keeps the status the scope child exited with, for the UI.
func exitCodeOf(err error) *int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := exit.ExitCode()
		return &code
	}
	return nil
}

func failed(id, code, msg string) protocol.JobResult {
	return protocol.JobResult{ID: id, Code: code, Msg: msg}
}

// detachedSpec is everything the child needs, from this machine's own paths.
func (a *Agent) detachedSpec(run protocol.JobRun) jobs.DetachedSpec {
	return jobs.DetachedSpec{
		JobID: run.ID, Kind: run.Kind, App: run.App,
		Target: run.Target, Dest: run.Dest, Command: run.Command,
		ManifestDir: a.appPaths.ManifestDir, AppsRoot: a.appPaths.AppsRoot, UnitDir: a.appPaths.UnitDir,
		DockerSocket:  a.opts.DockerSocket,
		RuntimeMaxSec: run.RuntimeMaxSec, ProbeSec: run.ProbeSec, RunAs: run.RunAs,
		MirrorMode: a.currentMirrorMode(),
		Backup:     run.Backup,
		Database:   run.Database,
		Cron:       run.Cron,
		KeepData:   run.KeepData,
		DeleteData: run.DeleteData,
	}
}
