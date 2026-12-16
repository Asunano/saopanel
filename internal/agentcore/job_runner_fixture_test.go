package agentcore

// Shared fixtures for the P4a job runner tests. Every fixture is a real node
// database created by store.OpenNode plus real rows written through jobrepo: the
// runner's contract is the state it leaves in those tables, and a fake
// repository would pin a different contract than the one the API reads.

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/jobrepo"
	"saopanel/internal/core/store"
)

// syncBuffer is a log sink a test can read while Run writes to it from another
// goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

type runnerFixture struct {
	repo   *jobrepo.Repo
	db     *store.DB
	logs   *syncBuffer
	runner *JobRunner
}

func newRunnerFixture(t *testing.T) *runnerFixture {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatalf("open node db: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close node db: %v", err)
		}
	})
	fx := &runnerFixture{
		repo: jobrepo.New(db.SQL(), "n_runner", nil),
		db:   db,
		logs: &syncBuffer{},
	}
	fx.runner = fx.newRunner(JobRunnerOptions{})
	return fx
}

// newRunner builds a runner over the fixture's database and log sink. The
// default poll is short so loop tests finish quickly; a test that needs a
// different runtime limit replaces fx.runner with this.
func (fx *runnerFixture) newRunner(opts JobRunnerOptions) *JobRunner {
	opts.PollInterval = 5 * time.Millisecond
	if opts.DefaultRuntimeMax == 0 {
		opts.DefaultRuntimeMax = 2 * time.Second
	}
	logger := slog.New(slog.NewTextHandler(fx.logs, nil))
	return NewJobRunner(fx.repo, logger, opts)
}

func (fx *runnerFixture) create(t *testing.T, j jobrepo.Job) jobrepo.Job {
	t.Helper()
	if j.Kind == "" {
		j.Kind = "probe"
	}
	job, err := fx.repo.Create(context.Background(), j)
	if err != nil {
		t.Fatalf("create job %s: %v", j.ID, err)
	}
	return job
}

func (fx *runnerFixture) get(t *testing.T, id string) jobrepo.Job {
	t.Helper()
	job, err := fx.repo.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get job %s: %v", id, err)
	}
	return job
}

// logText is the job's retained log, one line per row. The runner's own lines
// are the evidence a crashed attempt leaves behind.
func (fx *runnerFixture) logText(t *testing.T, id string) string {
	t.Helper()
	lines, err := fx.repo.Logs(context.Background(), id, 0, 1000)
	if err != nil {
		t.Fatalf("logs of %s: %v", id, err)
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Line)
		b.WriteByte('\n')
	}
	return b.String()
}

func (fx *runnerFixture) runOnce(t *testing.T) bool {
	t.Helper()
	handled, err := fx.runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	return handled
}

// waitFor polls cond until it holds or two seconds pass. The loop tests observe
// a row another goroutine writes, so they cannot assert immediately.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func jobIntPtr(v int) *int { return &v }

func wantJobStatus(t *testing.T, job jobrepo.Job, want jobrepo.Status) {
	t.Helper()
	if job.Status != want {
		t.Fatalf("status = %q, want %q (message %q)", job.Status, want, job.Message)
	}
}

func wantJobLog(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Fatalf("job log %q does not contain %q", text, want)
		}
	}
}
