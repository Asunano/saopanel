package agentcore

// The push manager's single slot: the total budget (AG-7) ends a stalled
// upload as a failure and frees the slot, and a cancel still wins over it.

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// fakePusher reports one progress snapshot and then blocks until the manager
// ends the transfer, or fails outright.
type fakePusher struct {
	blocked chan struct{}
	err     error
	calls   int
}

func (f *fakePusher) PushWithProgress(ctx context.Context, ref string, _ *dockerctl.RegistryAuth,
	cb dockerctl.PushProgressFunc) error {
	f.calls++
	cb(protocol.DockerPushProgress{
		Reference: ref, Running: true, Phase: protocol.DockerPushPhasePushing,
		LayersTotal: 2, LayersDone: 1,
	})
	if f.blocked != nil {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.err
}

func waitPush(t *testing.T, m *pushManager) protocol.DockerPushProgress {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if status := m.Status(); !status.Running {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("push did not finish")
	return protocol.DockerPushProgress{}
}

func TestPushManagerTotalBudgetFreesSlot(t *testing.T) {
	m := newPushManager(&fakePusher{blocked: make(chan struct{})})
	m.timeout = 50 * time.Millisecond
	if _, err := m.Start(context.Background(), "reg.example.com/app:1", nil); err != nil {
		t.Fatal(err)
	}
	status := waitPush(t, m)
	if status.Running || !status.Failed || status.Canceled || status.Done ||
		!strings.Contains(status.Error, "总预算") {
		t.Fatalf("budget expiry = %+v", status)
	}
	if _, err := m.Start(context.Background(), "reg.example.com/app:2", nil); err != nil {
		t.Fatalf("slot was not released after the budget: %v", err)
	}
	if _, err := m.Cancel(); err != nil {
		t.Fatalf("cancel = %v", err)
	}
	if status := waitPush(t, m); !status.Canceled {
		t.Fatalf("canceled status = %+v", status)
	}
}

func TestPushManagerDefaultBudgetIsBounded(t *testing.T) {
	m := newPushManager(&fakePusher{})
	if m.timeout != asyncTransferTimeout || m.timeout < 30*time.Minute || m.timeout > 60*time.Minute {
		t.Fatalf("timeout = %s, want the 30-60 minute budget", m.timeout)
	}
}
