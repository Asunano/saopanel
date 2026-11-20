package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/jobs/process"
)

// route sends the job to the agent. There is no second home any more (M2-C):
// a deployment without an agent has jobs disabled, and saying so is better than
// running an installer in the panel's cgroup.
func (s *Service) route(ctx context.Context, j Job) bool {
	if !privileged(j.Kind) {
		return true
	}
	use, _ := s.onAgent(j.Kind)
	if use {
		s.launchOnAgent(ctx, j)
		return true
	}
	s.fail(ctx, j, CodeExecutorUnavailable)
	return true
}

// launch hands the job to its one executor, or fails it. Nothing runs here.
func (s *Service) launch(ctx context.Context, j Job) {
	if s.route(ctx, j) {
		return
	}
	s.fail(ctx, j, CodeExecutorUnavailable)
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
