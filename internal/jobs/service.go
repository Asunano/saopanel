package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/jobs/process"
	"saopanel/internal/store/writer"
)

// Retention is the history budget: a finished job and its log survive this long,
// or the newest DefaultRetentionKeep of them, whichever is more.
const (
	DefaultRetention     = 7 * 24 * time.Hour
	DefaultRetentionKeep = 100
)

const (
	globalLimit   = 4
	cancelGrace   = 10 * time.Second
	shutdownGrace = 2 * time.Second
)

// Options wires a Service.
type Options struct {
	DB      *sql.DB
	Writer  *writer.Writer
	Runner  *process.Runner
	Logger  *slog.Logger
	DataDir string
	// Binary is the executable a job process runs. Empty means os.Executable.
	Binary string
	// DBPath is the SQLite file the child opens to report progress.
	DBPath string
	Now    func() time.Time
	Limits process.Limits
}

type run struct {
	handle *process.Handle
	// cancel stops a run that is on the agent instead of in a local process.
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
}

// Service owns the queue and the running processes.
type Service struct {
	st     *Store
	runner *process.Runner
	log    *slog.Logger
	data   string
	binary string
	dbPath string
	now    func() time.Time
	limits process.Limits

	perKind map[Kind]int
	heavy   map[Kind]bool

	subMu sync.Mutex // serialises idempotency check + insert

	// agent is nil when the deployment has no agent at all; agentRequired is
	// true when one is expected, in which case an offline agent is a failure and
	// never a reason to run the work here.
	agent         AgentRunner
	agentRequired bool
	// logs batches the job log; nil until StartLogs, because a service built in a
	// test has no reason to own a goroutine.
	logs *LogBatcher
	// retentionKeep overrides how many finished jobs survive the purge.
	retentionKeep int
	// w is the single writer, used to land progress frames from the agent.
	w *writer.Writer

	mu     sync.Mutex
	runs   map[string]*run
	wake   chan struct{}
	closed atomic.Bool
}

// New builds a service. It does not start the dispatcher.
func New(o Options) (*Service, error) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.DB == nil || o.Writer == nil || o.Runner == nil {
		return nil, errors.New("jobs: DB, Writer and Runner are required")
	}
	if o.DataDir == "" {
		return nil, errors.New("jobs: DataDir is required")
	}
	if o.Binary == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("jobs: locate executable: %w", err)
		}
		o.Binary = exe
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Limits.MemoryMax == "" {
		o.Limits = process.DefaultLimits()
	}
	return &Service{
		st:     NewStore(o.DB, o.Writer),
		runner: o.Runner,
		log:    o.Logger,
		data:   o.DataDir,
		binary: o.Binary,
		dbPath: o.DBPath,
		w:      o.Writer,
		now:    o.Now,
		limits: o.Limits,
		perKind: map[Kind]int{KindBackup: 1, KindScan: 1, KindProbe: 4, KindAppInstall: 1,
			KindSiteBackup: 1, KindSiteRestore: 1, KindSiteClone: 1,
			KindDatabaseDump: 1, KindDatabaseImport: 1},
		heavy: map[Kind]bool{KindBackup: true, KindScan: true, KindAppInstall: true,
			KindSiteBackup: true, KindSiteRestore: true, KindSiteClone: true,
			KindDatabaseDump: true, KindDatabaseImport: true},
		runs: make(map[string]*run),
		wake: make(chan struct{}, 1),
	}, nil
}

// Start recovers orphans and launches the dispatcher.
func (s *Service) Start(ctx context.Context) {
	if n, err := s.st.RecoverOrphans(ctx, s.now()); err != nil {
		s.log.Warn("recover orphan jobs", "err", err)
	} else if n > 0 {
		s.log.Warn("jobs left running by a previous process were marked failed", "count", n)
	}
	rt.Go("jobs.dispatch", func(context.Context) { s.loop(ctx) })
}

// Isolation reports where new jobs run. Since M2-C that is always the node's
// scope: the panel has no second path.
func (s *Service) Isolation() string { return process.IsolationAgent }

// Get returns one job.
func (s *Service) Get(ctx context.Context, id string) (Job, error) { return s.st.Get(ctx, id) }

// List returns the newest jobs.
func (s *Service) List(ctx context.Context, limit int) ([]Job, error) {
	return s.st.List(ctx, limit)
}

// Cancel asks the process to stop; a queued job is finished immediately.
func (s *Service) Cancel(ctx context.Context, id string) (Job, error) {
	j, err := s.st.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if j.Status.Terminal() {
		return j, ErrNotCancelable
	}
	if j.Status == StatusQueued {
		if _, err := s.st.CancelQueued(ctx, id, s.now()); err != nil {
			return Job{}, err
		}
		return s.st.Get(ctx, id)
	}
	if err := s.st.RequestCancel(ctx, id, s.now()); err != nil {
		return Job{}, err
	}
	s.terminate(id)
	return s.st.Get(ctx, id)
}

// Retry requeues a finished job as a new attempt.
func (s *Service) Retry(ctx context.Context, id string) (Job, error) {
	j, err := s.st.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if !j.Status.Terminal() {
		return j, ErrNotRetryable
	}
	ok, err := s.st.Requeue(ctx, id, s.now())
	if err != nil {
		return Job{}, err
	}
	if !ok {
		return Job{}, ErrNotRetryable
	}
	s.signal()
	return s.st.Get(ctx, id)
}

// Shutdown terminates running jobs and waits briefly for their watchers to
// write the terminal state.
func (s *Service) Shutdown() {
	s.closed.Store(true)
	s.mu.Lock()
	ids := make([]string, 0, len(s.runs))
	for id := range s.runs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.terminate(id)
	}
	deadline := time.Now().Add(shutdownGrace + time.Second)
	for time.Now().Before(deadline) {
		if s.running() == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Service) running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runs)
}

func (s *Service) terminate(id string) {
	s.mu.Lock()
	r := s.runs[id]
	s.mu.Unlock()
	if r == nil {
		return
	}
	r.once.Do(func() {
		// An agent run has no local handle: cancelling its context makes the
		// agent stop and clean up, which is the same outcome as a kill here.
		if r.cancel != nil {
			r.cancel()
			return
		}
		rt.Go("jobs.terminate."+id, func(context.Context) { r.handle.Terminate(cancelGrace) })
	})
}

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) loop(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		s.dispatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// dispatch starts as many queued jobs as the limits allow, one pass.
func (s *Service) dispatch(ctx context.Context) {
	for {
		if s.closed.Load() {
			return
		}
		active, err := s.st.Active(ctx, func(k Kind) bool { return s.heavy[k] })
		if err != nil {
			s.log.Warn("job capacity query", "err", err)
			return
		}
		if active.Total >= globalLimit {
			return
		}
		job, ok, err := s.st.NextQueued(ctx, s.now(), func(j Job) bool { return s.canRun(j, active) })
		if err != nil {
			s.log.Warn("claim job", "err", err)
			return
		}
		if !ok {
			return
		}
		s.launch(ctx, job)
		active.Total++
		active.ByKind[job.Kind]++
		active.ByNode[job.Node]++
	}
}

func (s *Service) canRun(j Job, a Active) bool {
	if n := s.perKind[j.Kind]; n > 0 && a.ByKind[j.Kind] >= n {
		return false
	}
	return !s.heavy[j.Kind] || a.HeavyByNode[j.Node] < 1
}

// PurgeLoop trims the job history once an hour.
func (s *Service) PurgeLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	s.purgeOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.purgeOnce(ctx)
		}
	}
}

func (s *Service) purgeOnce(ctx context.Context) {
	keep := s.retentionKeep
	if keep <= 0 {
		keep = DefaultRetentionKeep
	}
	cutoff := s.now().Add(-DefaultRetention)
	n, err := s.st.PurgeFinished(ctx, cutoff, keep)
	if err != nil {
		s.log.Warn("purge job history", "err", err)
		return
	}
	if n > 0 {
		s.log.Info("purged job history", "jobs", n, "older_than", cutoff.Format(time.RFC3339))
	}
}

// ExecutorReady reports whether a job submitted now has somewhere to run.
// The cron scheduler asks before it treats a @reboot task as done: a panel
// restart returns before the agent has reconnected, and submitting into that
// gap used to burn the one run this boot had.
func (s *Service) ExecutorReady() bool {
	s.mu.Lock()
	agent := s.agent
	s.mu.Unlock()
	return agent != nil && agent.Online()
}
