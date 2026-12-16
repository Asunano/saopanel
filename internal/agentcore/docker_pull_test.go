package agentcore

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// fakePuller streams two progress snapshots and then finishes or fails.
type fakePuller struct {
	mu      sync.Mutex
	blocked chan struct{}
	err     error
	result  protocol.DockerPullResult
	calls   int
	auth    *dockerctl.RegistryAuth
}

// PullWithAuth records the credential the manager passes for one run. The pull
// itself follows the same test path.
func (f *fakePuller) PullWithAuth(ctx context.Context, ref string,
	auth *dockerctl.RegistryAuth, onProgress dockerctl.PullProgressFunc) (protocol.DockerPullResult, error) {
	f.auth = auth
	return f.PullWithProgress(ctx, ref, onProgress)
}

func (f *fakePuller) PullWithProgress(ctx context.Context, ref string,
	onProgress dockerctl.PullProgressFunc) (protocol.DockerPullResult, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	onProgress(protocol.DockerPullProgress{
		Reference: ref, Running: true, Phase: protocol.DockerPullPhaseDownloading,
		LayersTotal: 2, LayersDone: 1, BytesCurrent: 50, BytesTotal: 100, Percent: 50,
	})
	if f.blocked != nil {
		// Block until the manager cancels: this is the deterministic path the
		// cancel test needs.
		<-ctx.Done()
		return protocol.DockerPullResult{}, ctx.Err()
	}
	if f.err != nil {
		return protocol.DockerPullResult{}, f.err
	}
	return f.result, nil
}

func waitPull(t *testing.T, p *pullManager) protocol.DockerPullProgress {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if status := p.Status(); !status.Running {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("pull did not finish")
	return protocol.DockerPullProgress{}
}

func TestPullManagerRunsAndReportsResult(t *testing.T) {
	puller := &fakePuller{result: protocol.DockerPullResult{
		Reference: "alpine:3.20", Status: "Status: Downloaded newer image",
	}}
	p := newPullManager(puller)
	started, err := p.Start(context.Background(), "alpine:3.20")
	if err != nil || !started.Running || started.Reference != "alpine:3.20" {
		t.Fatalf("start = %+v err=%v", started, err)
	}
	status := waitPull(t, p)
	if !status.Done || status.Failed || status.Percent != 100 ||
		status.Result == nil || status.Result.Status != "Status: Downloaded newer image" {
		t.Fatalf("status = %+v", status)
	}
}

func TestPullManagerRecordsFailureAndCancel(t *testing.T) {
	puller := &fakePuller{err: dockerctl.Coded(protocol.CodeDockerError, "镜像拉取失败：unauthorized")}
	p := newPullManager(puller)
	if _, err := p.Start(context.Background(), "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	if status := waitPull(t, p); !status.Failed || !strings.Contains(status.Error, "unauthorized") {
		t.Fatalf("failed status = %+v", status)
	}

	blocked := &fakePuller{blocked: make(chan struct{})}
	p = newPullManager(blocked)
	if _, err := p.Start(context.Background(), "redis:7"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Cancel(); err != nil {
		t.Fatalf("cancel = %v", err)
	}
	if status := waitPull(t, p); !status.Canceled {
		t.Fatalf("canceled status = %+v", status)
	}
}

func TestPullManagerRefusesSecondPullAndCancelWhenIdle(t *testing.T) {
	blocked := &fakePuller{blocked: make(chan struct{})}
	p := newPullManager(blocked)
	if _, err := p.Start(context.Background(), "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Start(context.Background(), "redis:7"); err == nil ||
		!strings.Contains(err.Error(), "已经有一个") {
		t.Fatalf("second pull = %v", err)
	}
	_, _ = p.Cancel()
	waitPull(t, p)
	if _, err := p.Cancel(); err == nil || !strings.Contains(err.Error(), "没有正在进行的") {
		t.Fatalf("idle cancel = %v", err)
	}
}

func TestPullManagerPassesRegistryAuth(t *testing.T) {
	f := &fakePuller{result: protocol.DockerPullResult{Reference: "reg.example.com/app:1", Status: "pulled"}}
	p := newPullManager(f)
	auth := &dockerctl.RegistryAuth{Username: "u", Password: "p", Server: "reg.example.com"}
	if _, err := p.StartWithAuth(context.Background(), "reg.example.com/app:1", auth); err != nil {
		t.Fatal(err)
	}
	status := waitPull(t, p)
	if !status.Done || f.auth == nil || f.auth.Username != "u" || f.auth.Password != "p" {
		t.Fatalf("status = %+v auth = %+v", status, f.auth)
	}
	// The snapshot must never carry the credential.
	if strings.Contains(status.Error, "p") && status.Error != "" {
		t.Fatalf("snapshot error = %q", status.Error)
	}
}

// TestPullManagerTotalBudgetFreesSlot pins AG-7: a pull that outlives the
// total budget ends as a failure (not an operator cancel) and the single slot
// is usable again.
func TestPullManagerTotalBudgetFreesSlot(t *testing.T) {
	p := newPullManager(&fakePuller{blocked: make(chan struct{})})
	p.timeout = 50 * time.Millisecond
	if _, err := p.Start(context.Background(), "alpine:3.20"); err != nil {
		t.Fatal(err)
	}
	status := waitPull(t, p)
	if status.Running || !status.Failed || status.Canceled || status.Done ||
		!strings.Contains(status.Error, "总预算") {
		t.Fatalf("budget expiry = %+v", status)
	}
	if _, err := p.Start(context.Background(), "redis:7"); err != nil {
		t.Fatalf("slot was not released after the budget: %v", err)
	}
	_, _ = p.Cancel()
	waitPull(t, p)
}

// TestPullManagerDefaultBudgetIsBounded: the constructor installs the shared
// total budget, so a manager that was never tuned still cannot run forever.
func TestPullManagerDefaultBudgetIsBounded(t *testing.T) {
	p := newPullManager(&fakePuller{})
	if p.timeout != asyncTransferTimeout || p.timeout < 30*time.Minute || p.timeout > 60*time.Minute {
		t.Fatalf("timeout = %s, want the 30-60 minute budget", p.timeout)
	}
}
