package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/jobs/process"
)

// launch writes the spec, starts the child and hands the wait to a watcher.
// startChild writes the spec and starts the local child process. It is the
// degraded path: only reached when the deployment has no agent at all.
func (s *Service) startChild(ctx context.Context, j Job) (*os.File, *process.Handle, bool) {
	dir := filepath.Join(s.data, "jobs", j.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.fail(ctx, j, "prepare job dir: "+err.Error())
		return nil, nil, false
	}
	logRel := filepath.Join("jobs", j.ID, fmt.Sprintf("attempt-%d.log", j.Attempt))
	specPath, err := s.writeSpec(dir, j, logRel)
	if err != nil {
		s.fail(ctx, j, "write spec: "+err.Error())
		return nil, nil, false
	}
	if err := s.st.SetLogPath(ctx, j.ID, logRel); err != nil {
		s.log.Warn("store job log path", "job", j.ID, "err", err)
	}
	out, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("attempt-%d.runner.log", j.Attempt)),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.fail(ctx, j, "open runner log: "+err.Error())
		return nil, nil, false
	}
	// The spec carries isolation=degraded; the argv stays two words plus a
	// path, so there is nothing to quote and nothing to inject.
	limits := s.limits
	if j.RuntimeMaxSec > 0 {
		limits.RuntimeMax = time.Duration(j.RuntimeMaxSec) * time.Second
	}
	argv := []string{"job", "--spec", specPath}
	if err := validChildArgv(s.binary, s.binary, argv); err != nil {
		out.Close()
		s.fail(ctx, j, "refusing to start: "+err.Error())
		return nil, nil, false
	}
	h, err := s.runner.Start(ctx, process.Request{
		Unit: "saopanel-job-" + j.ID, Slice: "saopanel-jobs",
		Path: s.binary, Args: argv, Dir: dir, Env: os.Environ(),
		Stdout: out, Stderr: out, Limits: limits,
	})
	if err != nil {
		out.Close()
		s.fail(ctx, j, "start job: "+err.Error())
		return nil, nil, false
	}
	return out, h, true
}

// route sends privileged work to the agent. It returns true when the job has
// been dealt with (started remotely or failed as unavailable).
func (s *Service) route(ctx context.Context, j Job) bool {
	if !privileged(j.Kind) {
		return false
	}
	use, unavailable := s.onAgent(j.Kind)
	switch {
	case use:
		s.launchOnAgent(ctx, j)
		return true
	case unavailable:
		// An agent was expected and none is online. Running the install here
		// would mean doing privileged work without the permission to do it.
		s.fail(ctx, j, CodeExecutorUnavailable)
		return true
	default:
		// No agent in this deployment (--no-agent, a container, a test): the
		// local degraded path runs it. Returning true here left the job
		// "starting" forever, with nothing running and nothing to notice.
		return false
	}
}

func (s *Service) launch(ctx context.Context, j Job) {
	if s.route(ctx, j) {
		return
	}
	out, h, ok := s.startChild(ctx, j)
	if !ok {
		return
	}
	defer out.Close()
	if err := s.st.MarkRunning(ctx, j.ID, h.Scope, h.Isolation, h.PID); err != nil {
		s.log.Warn("mark job running", "job", j.ID, "err", err)
	}
	r := &run{handle: h, done: make(chan struct{})}
	s.mu.Lock()
	s.runs[j.ID] = r
	s.mu.Unlock()
	// A cancel that arrived between the claim and this registration saw no
	// handle; honour it now instead of letting the process run to completion.
	if fresh, err := s.st.Get(ctx, j.ID); err == nil && fresh.CancelRequested {
		s.terminate(j.ID)
	}

	started := s.now()
	rt.Go("jobs.watch."+j.ID, func(context.Context) { s.watch(j, h, r, started) })
	// Watchdog: systemd's RuntimeMax only works when systemd started the
	// process; degraded mode and a wedged scope both need a parent-side timer.
	if limit := s.runtimeLimit(j); limit > 0 {
		rt.Go("jobs.deadline."+j.ID, func(context.Context) { s.deadline(r, j.ID, limit) })
	}
}

func (s *Service) writeSpec(dir string, j Job, logRel string) (string, error) {
	spec := childSpec{
		Spec: Spec{
			Kind: j.Kind, Target: j.Target, Dest: j.Dest, Node: j.Node,
			Priority: j.Priority, IdempotencyKey: j.IdempotencyKey,
			// Resolved, not raw: in degraded mode this number is the child's
			// only runtime bound (RLIMIT_CPU), so a zero must not leak out.
			RuntimeMaxSec: effectiveRuntime(j.RuntimeMaxSec, s.limits),
			ProbeSec:      j.ProbeSec,
			// The argv travels with the row, so the child runs what was scheduled
			// even if this process is a later one that never saw the submission.
			Command: j.Command,
		},
		JobID: j.ID, Attempt: j.Attempt, DBPath: s.dbPath,
		LogPath:  filepath.Join("jobs", j.ID, fmt.Sprintf("attempt-%d.log", j.Attempt)),
		Degraded: !s.runner.Systemd(),
	}
	body, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "spec.json")
	return path, os.WriteFile(path, body, 0o600)
}

// watch finalises one job. It always runs, even when the panel is shutting
// down, so a killed process never leaves a row in running forever.
func (s *Service) deadline(r *run, id string, limit time.Duration) {
	timer := time.NewTimer(limit + 5*time.Second)
	defer timer.Stop()
	select {
	case <-r.done:
		return
	case <-timer.C:
		s.log.Warn("job exceeded its runtime limit", "job", id, "limit", limit)
		r.once.Do(func() {
			rt.Go("jobs.timeout."+id, func(context.Context) { r.handle.Terminate(cancelGrace) })
		})
	}
}

func (s *Service) watch(j Job, h *process.Handle, r *run, started time.Time) {
	code, waitErr := h.Wait()
	now := s.now()
	cur, err := s.st.Get(context.Background(), j.ID)
	if err != nil {
		cur = j
	}
	status, msg := s.verdict(cur, code, waitErr, started)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.st.Finish(ctx, j.ID, status, &code, msg, now); err != nil {
		s.log.Warn("finish job", "job", j.ID, "status", status, "err", err)
	}
	s.mu.Lock()
	close(r.done)
	delete(s.runs, j.ID)
	s.mu.Unlock()
	s.signal()
}

func (s *Service) verdict(cur Job, code int, waitErr error, started time.Time) (Status, string) {
	switch {
	case cur.CancelRequested:
		return StatusCanceled, "canceled by user"
	case s.closed.Load():
		return StatusFailed, "panel shutting down"
	case waitErr != nil:
		return StatusFailed, "wait: " + waitErr.Error()
	case code == 0:
		return StatusSucceeded, ""
	case s.now().Sub(started) >= s.runtimeLimit(cur):
		return StatusTimeout, fmt.Sprintf("runtime limit reached (exit %d)", code)
	default:
		return StatusFailed, fmt.Sprintf("exit code %d%s", code, s.tailNote(cur.LogPath))
	}
}

func (s *Service) fail(ctx context.Context, j Job, msg string) {
	code := -1
	if err := s.st.Finish(ctx, j.ID, StatusFailed, &code, msg, s.now()); err != nil {
		s.log.Warn("mark job failed", "job", j.ID, "err", err)
	}
	s.signal()
}

// effectiveRuntime fills a zero per-job limit with the service default so the
// child can size RLIMIT_CPU even in degraded mode.
func effectiveRuntime(specSec int, limits process.Limits) int {
	if specSec > 0 {
		return specSec
	}
	return int(limits.RuntimeMax / time.Second)
}

func (s *Service) runtimeLimit(j Job) time.Duration {
	if j.RuntimeMaxSec > 0 {
		return time.Duration(j.RuntimeMaxSec) * time.Second
	}
	return s.limits.RuntimeMax
}

// autoKey is hash(kind+target+dest+day) from 01 §2.8. It applies to scheduled
// and automatic jobs only: a manual "run backup now" must not be swallowed by
// yesterday's identical run.
func autoKey(spec Spec, now time.Time) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d",
		spec.Kind, spec.Target, spec.Dest, now.Unix()/86400)))
	return "auto:" + hex.EncodeToString(sum[:12])
}

// tailNote returns the last non-empty log line, resolved inside the data dir.
// The path is stored relative so the database never leaks an absolute prefix.
func (s *Service) tailNote(rel string) string {
	if rel == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(s.data, rel))
	if err != nil {
		return ""
	}
	defer f.Close()
	const window = 2048
	if info, err := f.Stat(); err == nil && info.Size() > window {
		_, _ = f.Seek(-window, io.SeekEnd)
	}
	buf, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimSpace(string(buf)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if len(last) > 160 {
		last = last[:160]
	}
	lower := strings.ToLower(last)
	if last == "" || (!strings.Contains(lower, "fail") && !strings.Contains(lower, "error")) {
		return ""
	}
	return ": " + last
}

// childSpec is the file a job process reads. It is separate from Spec because
// a client must never be able to choose the child's database or log path.
type childSpec struct {
	Spec
	JobID    string `json:"job_id"`
	Attempt  int    `json:"attempt"`
	DBPath   string `json:"db_path"`
	LogPath  string `json:"log_path"`
	Degraded bool   `json:"degraded"`
}

// validChildArgv is the last gate before a process is started.
//
// The binary is not validated by name: it is a deployment constant
// ($BIN_DIR/saopanel in production, a fixture script in tests), never something
// a request can influence. What a request can influence is the spec path, so the
// shape of the argv is fixed here: exactly "job --spec <absolute …/spec.json>",
// with no metacharacter anywhere. That means there is nothing to quote, no
// second command, and no way to point a job at /etc/passwd.
func validChildArgv(binary, configured string, args []string) error {
	// The child is the panel binary and nothing else: not a shell, not apt, not
	// whatever a config file says this week. A test passes a fixture script as
	// the configured binary, which is the only way that is allowed to differ.
	if binary != configured {
		return fmt.Errorf("job binary %q is not the configured %q", binary, configured)
	}
	if !filepath.IsAbs(binary) {
		return fmt.Errorf("job binary %q is not absolute", binary)
	}
	if len(args) != 3 || args[0] != "job" || args[1] != "--spec" {
		return fmt.Errorf("job argv %q is not \"job --spec <path>\"", args)
	}
	spec := args[2]
	if !filepath.IsAbs(spec) || filepath.Base(spec) != "spec.json" {
		return fmt.Errorf("job spec %q is not an absolute spec.json", spec)
	}
	if strings.ContainsAny(spec, " \t\n\"'`$;&|<>()") {
		return fmt.Errorf("job spec %q contains a metacharacter", spec)
	}
	return nil
}
