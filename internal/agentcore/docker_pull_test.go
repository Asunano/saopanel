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
