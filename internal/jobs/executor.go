package jobs

// Where a job runs.
//
// Since M2-A2 the panel has no write access to /etc/systemd/system and no
// business talking to systemd at all. Since M2-C it has no second path either:
// every job — app work, cron runs, backups — goes to the agent, which starts it
// in a scope under saopanel-jobs.slice. When no agent is online the answer is
// executor_unavailable; there is no local fallback left to hide behind.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/jobs/process"
	"saopanel/pkg/protocol"
)

// AgentRunner is the panel → agent direction the job queue needs. nodehub.Hub
// satisfies it; tests pass a fake.
type AgentRunner interface {
	RunJob(ctx context.Context, run protocol.JobRun, onProgress func(protocol.JobProgress), onLog func(protocol.JobLog)) (protocol.JobResult, error)
	Online() bool
}

// NodeAgentRunner is the v1.x strict routing surface. A job with an explicit
// node must use this path; the fallback RunJob above is only for the "local"
// sentinel or a job that never named a node.
type NodeAgentRunner interface {
	RunJobNode(ctx context.Context, nodeID string, run protocol.JobRun,
		onProgress func(protocol.JobProgress), onLog func(protocol.JobLog)) (protocol.JobResult, error)
}

// CodeExecutorUnavailable is the job message when no agent can take the work.
const CodeExecutorUnavailable = "executor_unavailable"

// ErrNoAgent is returned when an agent was required and none is online.
var ErrNoAgent = errors.New("no agent is online and this deployment requires one")

// SetAgent replaces the agent runner. It is set after the hub exists, which is
// after the service is built.
func (s *Service) SetAgent(a AgentRunner, required bool) {
	s.mu.Lock()
	s.agent = a
	s.agentRequired = required
	s.mu.Unlock()
}

// privileged reports whether a kind runs on the agent. Since M2-C every kind
// does: cron, backup and scan included. The panel only schedules.
func privileged(k Kind) bool {
	switch k {
	case KindAppInstall, KindAppUninstall, KindAppStart, KindAppStop, KindAppReload,
		KindCronRun, KindBackup, KindScan, KindProbe,
		KindSiteBackup, KindSiteRestore, KindSiteClone,
		KindDatabaseDump, KindDatabaseImport:
		return true
	}
	return false
}

// onAgent reports whether this job goes to the agent, and why not when it does
// not.
func (s *Service) onAgent(k Kind) (use bool, unavailable bool) {
	s.mu.Lock()
	agent, required := s.agent, s.agentRequired
	s.mu.Unlock()
	if agent == nil {
		return false, required
	}
	if agent.Online() {
		return true, false
	}
	return false, required
}

// launchOnAgent runs one attempt through the agent: progress frames land in the
// job row, the result decides the status, and a cancel kills the run on the
// agent instead of a local process.
func (s *Service) launchOnAgent(ctx context.Context, j Job) {
	s.mu.Lock()
	agent := s.agent
	s.mu.Unlock()

	runCtx, cancel := context.WithCancel(context.Background())
	r := &run{cancel: cancel, done: make(chan struct{})}
	s.mu.Lock()
	s.runs[j.ID] = r
	s.mu.Unlock()
	if err := s.st.MarkRunning(ctx, j.ID, "", process.IsolationAgent, 0); err != nil {
		s.log.Warn("mark job running", "job", j.ID, "err", err)
	}
	if fresh, err := s.st.Get(ctx, j.ID); err == nil && fresh.CancelRequested {
		cancel()
	}

	started := s.now()
	rt.Go("jobs.agent."+j.ID, func(context.Context) {
		defer func() {
			s.mu.Lock()
			close(r.done)
			delete(s.runs, j.ID)
			s.mu.Unlock()
			cancel()
			s.signal()
		}()

		res, err := s.runAgentJob(runCtx, agent, j,
			func(p protocol.JobProgress) { s.setProgress(j.ID, p.Percent, p.Message) },
			func(l protocol.JobLog) { s.appendAgentLog(j.ID, l) })
		cancelRequested := false
		if cur, e := s.st.Get(context.Background(), j.ID); e == nil {
			cancelRequested = cur.CancelRequested
		}
		status, msg := agentVerdict(runCtx, res, err, cancelRequested, s.now().Sub(started), s.runtimeLimit(j))
		fin := context.Background()
		if s.logs != nil {
			// Flush the tail before the row goes terminal: a reader that sees
			// "succeeded" must be able to read the log that led there.
			s.logs.Forget(j.ID)
		}
		if e := s.st.Finish(fin, j.ID, status, res.ExitCode, msg, s.now()); e != nil {
			s.log.Warn("finish job", "job", j.ID, "status", status, "err", e)
		}
	})
}

// runAgentJob honors an explicit target. "local" remains the legacy sentinel
// for the single-node deployment, but any real node id is strict and must never
// be silently sent to the freshest agent.
func (s *Service) runAgentJob(ctx context.Context, agent AgentRunner, j Job,
	onProgress func(protocol.JobProgress), onLog func(protocol.JobLog)) (protocol.JobResult, error) {
	if j.Node == "" || j.Node == protocol.DefaultNodeID {
		return agent.RunJob(ctx, wireRun(j), onProgress, onLog)
	}
	nodeAgent, ok := agent.(NodeAgentRunner)
	if !ok {
		return protocol.JobResult{ID: j.ID, Code: CodeExecutorUnavailable,
			Msg: "this agent runner cannot address node " + j.Node}, ErrNoAgent
	}
	return nodeAgent.RunJobNode(ctx, j.Node, wireRun(j), onProgress, onLog)
}

// setProgress writes one progress frame into the row, the same way the child
// does its own: only while the job is still starting or running, so a frame that
// arrives after the result cannot resurrect a finished job.
func (s *Service) setProgress(id string, pct int, msg string) {
	if s.w == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.w.Exec(ctx,
		`UPDATE jobs SET progress=?, message=? WHERE id=? AND status IN ('starting','running')`,
		pct, msg, id); err != nil {
		s.log.Debug("job progress", "job", id, "err", err)
	}
}

// agentVerdict maps a run frame onto a job status. The agent's code is kept in
// the message so the UI can show executor_unavailable instead of "failed".
func agentVerdict(ctx context.Context, res protocol.JobResult, err error, cancelRequested bool, took, limit time.Duration) (Status, string) {
	// Three different things can end an agent run, and they must not be
	// confused in the row: the user pressed cancel, the agent went away, or the
	// work failed. Only the first is "canceled" - a link that drops is a failed
	// job with executor_unavailable, because nothing was cancelled and the
	// operator has to retry.
	switch {
	case res.Code == protocol.CodeNodeOffline || errors.Is(err, ErrNoAgent):
		return StatusFailed, CodeExecutorUnavailable
	case ctx.Err() != nil:
		if cancelRequested {
			return StatusCanceled, "canceled"
		}
		return StatusFailed, CodeExecutorUnavailable
	case err != nil:
		return StatusFailed, err.Error()
	case limit > 0 && took > limit:
		return StatusTimeout, "exceeded " + limit.String()
	case !res.OK:
		code := res.Code
		if code == "" {
			code = "internal"
		}
		if code == CodeExecutorUnavailable || code == protocol.CodeNodeOffline {
			return StatusFailed, CodeExecutorUnavailable
		}
		return StatusFailed, code + ": " + res.Msg
	default:
		return StatusSucceeded, ""
	}
}

// wireRun translates a row into the frame the agent needs. An app job names
// only the app: the agent resolves the manifest and the paths itself. Every
// other kind carries its own arguments, never a shell line.
func wireRun(j Job) protocol.JobRun {
	run := protocol.JobRun{ID: j.ID, Kind: string(j.Kind),
		NodeID: j.Node, RuntimeMaxSec: j.RuntimeMaxSec, ProbeSec: j.ProbeSec}
	if appKind(j.Kind) {
		run.App = j.Target
		return run
	}
	run.Target, run.Dest, run.Command = j.Target, j.Dest, j.Command
	run.RunAs = j.RunAs
	if j.SpecJSON != "" && j.SpecJSON != "{}" {
		switch j.Kind {
		case KindDatabaseDump, KindDatabaseImport:
			var d protocol.DatabaseRun
			if json.Unmarshal([]byte(j.SpecJSON), &d) == nil {
				run.Database = &d
			}
		case KindCronRun:
			var c protocol.CronTask
			if json.Unmarshal([]byte(j.SpecJSON), &c) == nil {
				run.Cron = &c
			}
		default:
			var b protocol.BackupRun
			if json.Unmarshal([]byte(j.SpecJSON), &b) == nil {
				run.Backup = &b
			}
		}
	}
	return run
}

// appKind reports whether the job names an app in Target.
func appKind(k Kind) bool {
	switch k {
	case KindAppInstall, KindAppUninstall, KindAppStart, KindAppStop, KindAppReload:
		return true
	}
	return false
}

// appendAgentLog feeds one line from the agent into the batcher. The level and
// stream come from the agent; the sequence number does not - the batcher owns it.
func (s *Service) appendAgentLog(jobID string, l protocol.JobLog) {
	if s.logs == nil {
		return
	}
	s.logs.Append(jobID, l.Level, l.Stream, l.Line)
}

// LogBatcher exposes the batcher so a caller that owns a job's terminal
// transition can flush its tail before the row is read.
func (s *Service) LogBatcher() *LogBatcher { return s.logs }
