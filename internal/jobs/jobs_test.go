package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/jobs/process"
	"saopanel/internal/store/writer"
)

// script writes an executable stub standing in for `saopanel job`. The service
// only needs a process that lives long enough to be cancelled or counted.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-job.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTestService(t *testing.T, binary string) (*Service, context.CancelFunc) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "saopanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	off := false
	svc, err := New(Options{
		DB: db.SQL(), Writer: w, Runner: process.New(process.Options{Systemd: &off}),
		DataDir: dir, Binary: binary, DBPath: filepath.Join(dir, "saopanel.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.Start(ctx)
	t.Cleanup(func() {
		cancel()
		svc.Shutdown()
		w.Close()
		db.Close()
	})
	return svc, cancel
}

func waitStatus(t *testing.T, svc *Service, id string, want Status) Job {
	t.Helper()
	// 5s was tight once the suite got heavier (every test spawns a child); a
	// loaded machine made unrelated tests flake, which is worse than a slow one.
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, err := svc.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == want {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	j, _ := svc.Get(context.Background(), id)
	t.Fatalf("job %s stayed %s, want %s", id, j.Status, want)
	return Job{}
}

func submit(t *testing.T, svc *Service, spec Spec) Job {
	t.Helper()
	j, _, err := svc.Submit(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestIdempotentSubmitReturnsOneJob(t *testing.T) {
	svc, _ := newTestService(t, script(t, "sleep 0.2"))
	spec := Spec{Kind: KindProbe, Priority: PriorityManual, IdempotencyKey: "same-key", ProbeSec: 1}

	first, created, err := svc.Submit(context.Background(), spec)
	if err != nil || !created {
		t.Fatalf("first submit: created=%v err=%v", created, err)
	}
	second, created, err := svc.Submit(context.Background(), spec)
	if err != nil || created {
		t.Fatalf("second submit: created=%v err=%v", created, err)
	}
	if second.ID != first.ID {
		t.Fatalf("second job id %s, want %s", second.ID, first.ID)
	}
	n, err := svc.st.Count(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("rows=%d err=%v, want 1", n, err)
	}
}

func TestGlobalConcurrencyLimit(t *testing.T) {
	svc, _ := newTestService(t, script(t, "sleep 2"))
	for i := 0; i < 6; i++ {
		submit(t, svc, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	}
	time.Sleep(300 * time.Millisecond)
	active, err := svc.st.Active(context.Background(), func(k Kind) bool { return svc.heavy[k] })
	if err != nil {
		t.Fatal(err)
	}
	if active.Total != 4 {
		t.Fatalf("active = %d, want 4 (global limit)", active.Total)
	}
}

func TestCancelRunningJob(t *testing.T) {
	svc, _ := newTestService(t, script(t, "trap 'exit 143' TERM; sleep 30"))
	j := submit(t, svc, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	waitStatus(t, svc, j.ID, StatusRunning)

	got, err := svc.Cancel(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CancelRequested {
		t.Fatal("cancel_requested was not stored")
	}
	final := waitStatus(t, svc, j.ID, StatusCanceled)
	if final.FinishedAt.IsZero() {
		t.Fatal("canceled job has no finished_at")
	}
}

func TestRetryBumpsAttempt(t *testing.T) {
	svc, _ := newTestService(t, script(t, "exit 1"))
	j := submit(t, svc, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	failed := waitStatus(t, svc, j.ID, StatusFailed)
	if failed.ExitCode == nil || *failed.ExitCode != 1 {
		t.Fatalf("exit code = %v, want 1", failed.ExitCode)
	}

	retried, err := svc.Retry(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if retried.Attempt != 2 || retried.Status.Terminal() {
		t.Fatalf("retry = %s attempt %d, want a live attempt 2", retried.Status, retried.Attempt)
	}
	if _, err := svc.Retry(context.Background(), j.ID); err != ErrNotRetryable {
		t.Fatalf("retry of a queued job = %v, want ErrNotRetryable", err)
	}
}

func TestCancelQueuedJob(t *testing.T) {
	svc, _ := newTestService(t, script(t, "sleep 2"))
	// Fill the four slots so the fifth stays queued.
	for i := 0; i < 4; i++ {
		submit(t, svc, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	}
	time.Sleep(200 * time.Millisecond)
	queued := submit(t, svc, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	if queued.Status != StatusQueued {
		t.Fatalf("fifth job status = %s, want queued", queued.Status)
	}
	got, err := svc.Cancel(context.Background(), queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusCanceled {
		t.Fatalf("status = %s, want canceled", got.Status)
	}
}

func TestRejectsRelativePaths(t *testing.T) {
	svc, _ := newTestService(t, script(t, "true"))
	_, _, err := svc.Submit(context.Background(), Spec{Kind: KindBackup, Target: "x", Dest: "/tmp/y"})
	if err == nil {
		t.Fatal("relative target accepted")
	}
}

func TestVerdictMapsOutcomes(t *testing.T) {
	svc := &Service{limits: process.DefaultLimits(), now: time.Now}
	started := time.Now().Add(-time.Hour)
	cases := []struct {
		job  Job
		code int
		want Status
	}{
		{Job{CancelRequested: true}, 143, StatusCanceled},
		{Job{}, 0, StatusSucceeded},
		{Job{}, 1, StatusFailed},
		{Job{RuntimeMaxSec: 2, LogPath: ""}, 137, StatusTimeout},
	}
	for i, c := range cases {
		got, _ := svc.verdict(c.job, c.code, nil, started)
		if got != c.want {
			t.Fatalf("case %d: %s, want %s", i, got, c.want)
		}
	}
}

func TestSubmitDefaultsNode(t *testing.T) {
	svc, _ := newTestService(t, script(t, "true"))
	j := submit(t, svc, Spec{Kind: KindProbe, Priority: PriorityManual, ProbeSec: 1})
	if j.Node != "local" {
		t.Fatalf("node = %q, want local", j.Node)
	}
	if j.ID == "" || len(j.ID) < 8 {
		t.Fatalf("bad id %q", j.ID)
	}
}

// TestConcurrentSameKeyStartsOneProcess fires the same idempotency key from ten
// goroutines at once. The mutex around "look up + insert" is what makes this
// pass; without it two rows win the race and two processes start.
func TestConcurrentSameKeyStartsOneProcess(t *testing.T) {
	svc, _ := newTestService(t, script(t, "sleep 2"))
	spec := Spec{Kind: KindProbe, Priority: PriorityManual, IdempotencyKey: "race-key", ProbeSec: 2}

	var wg sync.WaitGroup
	ids := make([]string, 10)
	created := make([]bool, 10)
	errs := make([]error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			j, ok, err := svc.Submit(context.Background(), spec)
			ids[i], created[i], errs[i] = j.ID, ok, err
		}(i)
	}
	wg.Wait()

	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("submit %d: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("submit %d returned %s, want %s", i, ids[i], ids[0])
		}
	}
	winners := 0
	for _, ok := range created {
		if ok {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("created=true count = %d, want exactly 1", winners)
	}
	if n, err := svc.st.Count(context.Background()); err != nil || n != 1 {
		t.Fatalf("rows=%d err=%v, want 1", n, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		svc.mu.Lock()
		n := len(svc.runs)
		svc.mu.Unlock()
		if n == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no job process was recorded for the winning row")
}

// TestDegradedRejectsOversizedBackup is the second half of 05 §M1-A: without a
// cgroup there is no memory ceiling, so a backup over the cap must be refused
// with a clear message instead of being run unbounded.
func TestDegradedRejectsOversizedBackup(t *testing.T) {
	svc, _ := newTestService(t, script(t, "sleep 0.1"))
	big := filepath.Join(t.TempDir(), "big.bin")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(201 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()

	_, _, err = svc.Submit(context.Background(), Spec{Kind: KindBackup, Target: big, Dest: filepath.Join(t.TempDir(), "out")})
	if !errors.Is(err, ErrBadSpec) {
		t.Fatalf("err = %v, want ErrBadSpec", err)
	}
	if !strings.Contains(err.Error(), "degraded isolation") {
		t.Fatalf("message should name the degraded cap: %v", err)
	}
	if n, _ := svc.st.Count(context.Background()); n != 0 {
		t.Fatalf("rejected job left %d rows", n)
	}
}
