package agentcore

// Registry push. One push at a time per node, polled by the page, cancellable,
// and the credential exists only for the length of the call.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// imagePusher is the seam: *dockerctl.Client in production, a fake in tests.
type imagePusher interface {
	PushWithProgress(ctx context.Context, reference string, auth *dockerctl.RegistryAuth,
		cb dockerctl.PushProgressFunc) error
}

type pushManager struct {
	client  imagePusher
	now     func() time.Time
	timeout time.Duration

	mu     sync.Mutex
	state  protocol.DockerPushProgress
	cancel context.CancelFunc
}

func newPushManager(client imagePusher) *pushManager {
	return &pushManager{client: client, now: time.Now, timeout: asyncTransferTimeout}
}

// Start refuses a second push while one runs: two progress bars with no order
// would be worse than an explicit "busy".
func (m *pushManager) Start(ctx context.Context, reference string, auth *dockerctl.RegistryAuth) (protocol.DockerPushProgress, error) {
	ref, err := dockerctl.NormalizeImageRef(reference)
	if err != nil {
		return protocol.DockerPushProgress{}, err
	}
	m.mu.Lock()
	if m.state.Running {
		current := m.state
		m.mu.Unlock()
		return current, dockerctl.Coded(protocol.CodeDockerConflict,
			"已经有一个镜像推送在进行："+current.Reference)
	}
	pushCtx, cancel := transferContext(m.timeout)
	m.state = protocol.DockerPushProgress{
		Reference: ref, Running: true, Phase: protocol.DockerPushPhasePreparing,
		StartedAt: m.now().Unix(),
	}
	m.cancel = cancel
	m.mu.Unlock()
	rt.Go("docker.push", func(context.Context) { m.run(pushCtx, ref, auth) })
	return m.Status(), nil
}

func (m *pushManager) Status() protocol.DockerPushProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *pushManager) Cancel() (protocol.DockerPushProgress, error) {
	m.mu.Lock()
	cancel, running := m.cancel, m.state.Running
	m.mu.Unlock()
	if !running || cancel == nil {
		return m.Status(), dockerctl.Coded(protocol.CodeDockerConflict, "当前没有正在进行的镜像推送")
	}
	cancel()
	return m.Status(), nil
}

func (m *pushManager) run(ctx context.Context, ref string, auth *dockerctl.RegistryAuth) {
	err := m.client.PushWithProgress(ctx, ref, auth, m.progress)
	switch {
	case err == nil:
		m.finish(func(state *protocol.DockerPushProgress) {
			state.Done = true
			state.Phase = protocol.DockerPushPhaseDone
			state.Percent = 100
			state.LayersDone = state.LayersTotal
			state.Status = "pushed"
		})
	case errors.Is(err, context.Canceled):
		m.finish(func(state *protocol.DockerPushProgress) { state.Canceled = true; state.Error = "镜像推送已取消" })
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		// The total budget expired: free the slot and report a failure, not a
		// cancel, so the page does not read it as an operator decision.
		m.finish(func(state *protocol.DockerPushProgress) {
			state.Failed = true
			state.Error = fmt.Sprintf("镜像推送超过 %s 总预算，已中止", m.timeout)
		})
	default:
		m.finish(func(state *protocol.DockerPushProgress) { state.Failed = true; state.Error = err.Error() })
	}
}

func (m *pushManager) progress(snapshot protocol.DockerPushProgress) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.state.Running {
		return
	}
	startedAt := m.state.StartedAt
	m.state = snapshot
	m.state.StartedAt = startedAt
}

func (m *pushManager) finish(mutate func(*protocol.DockerPushProgress)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mutate(&m.state)
	m.state.Running = false
	m.state.FinishedAt = m.now().Unix()
	m.cancel = nil
}
