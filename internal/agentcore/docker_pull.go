package agentcore

// Async image pull. The panel starts a pull and polls it: a 2GB image takes far
// longer than one HTTP request should live, and the operator needs to see which
// phase it is in. One pull at a time per node keeps the memory profile honest
// and makes "cancel" mean something specific.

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

// asyncTransferTimeout bounds one async pull or push from start to finish. It
// is 60 minutes: the synchronous pull's 2-minute budget only fits a small
// image, while a multi-gigabyte image on a slow link needs far longer, and a
// registry that stalls must not hold the single slot until the agent restarts.
// Reaching it releases the slot and marks the transfer failed; an operator
// cancel still wins over it.
const asyncTransferTimeout = 60 * time.Minute

// transferContext is the context one async transfer runs under: independent of
// the HTTP request that started it, cancelled by the operator and bounded by
// the total budget when one is configured.
func transferContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), timeout)
}

// imagePuller is the seam: *dockerctl.Client in production, a fake in tests.
type imagePuller interface {
	PullWithProgress(ctx context.Context, reference string,
		onProgress dockerctl.PullProgressFunc) (protocol.DockerPullResult, error)
}

// authPuller is the optional credential-aware half. A test fake that only knows
// the public path keeps working; the real client implements both.
type authPuller interface {
	PullWithAuth(ctx context.Context, reference string, auth *dockerctl.RegistryAuth,
		onProgress dockerctl.PullProgressFunc) (protocol.DockerPullResult, error)
}

// pullManager owns the single pull slot.
type pullManager struct {
	puller  imagePuller
	now     func() time.Time
	timeout time.Duration

	mu     sync.Mutex
	state  protocol.DockerPullProgress
	cancel context.CancelFunc
}

func newPullManager(puller imagePuller) *pullManager {
	return &pullManager{puller: puller, now: time.Now, timeout: asyncTransferTimeout}
}

// Start kicks off one pull. A second pull while one is running is refused
// instead of queued: the page would otherwise have two progress bars and no
// order.
func (p *pullManager) Start(ctx context.Context, reference string) (protocol.DockerPullProgress, error) {
	return p.StartWithAuth(ctx, reference, nil)
}

// StartWithAuth is Start with a panel-resolved registry credential. The
// credential lives only in the run closure: it is passed to one daemon request
// and never stored in the progress snapshot.
func (p *pullManager) StartWithAuth(ctx context.Context, reference string,
	auth *dockerctl.RegistryAuth) (protocol.DockerPullProgress, error) {
	ref, err := dockerctl.NormalizeImageRef(reference)
	if err != nil {
		return protocol.DockerPullProgress{}, err
	}
	p.mu.Lock()
	if p.state.Running {
		current := p.state
		p.mu.Unlock()
		return current, dockerctl.Coded(protocol.CodeDockerConflict,
			"已经有一个镜像拉取在进行："+current.Reference)
	}
	pullCtx, cancel := transferContext(p.timeout)
	p.state = protocol.DockerPullProgress{
		Reference: ref, Running: true, StartedAt: p.now().Unix(),
		Phase: protocol.DockerPullPhaseResolving,
	}
	p.cancel = cancel
	p.mu.Unlock()

	rt.Go("docker.pull", func(context.Context) { p.run(pullCtx, ref, auth) })
	return p.Status(), nil
}

// Status returns the last snapshot. An idle manager answers a zero value, which
// the page reads as "no pull in this session".
func (p *pullManager) Status() protocol.DockerPullProgress {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// Cancel stops the stream. The daemon keeps whatever layers it already wrote;
// nothing is deleted.
func (p *pullManager) Cancel() (protocol.DockerPullProgress, error) {
	p.mu.Lock()
	cancel, running := p.cancel, p.state.Running
	p.mu.Unlock()
	if !running || cancel == nil {
		return p.Status(), dockerctl.Coded(protocol.CodeDockerConflict, "当前没有正在进行的镜像拉取")
	}
	cancel()
	return p.Status(), nil
}

func (p *pullManager) run(ctx context.Context, ref string, auth *dockerctl.RegistryAuth) {
	var result protocol.DockerPullResult
	var err error
	if ap, ok := p.puller.(authPuller); ok && auth != nil {
		result, err = ap.PullWithAuth(ctx, ref, auth, p.progress)
	} else {
		result, err = p.puller.PullWithProgress(ctx, ref, p.progress)
	}
	switch {
	case err == nil:
		p.finish(func(state *protocol.DockerPullProgress) {
			state.Done = true
			state.Phase = protocol.DockerPullPhaseDone
			state.Percent = 100
			// A successful stream means every layer landed; the daemon may omit
			// the last "Pull complete" for a layer it already had.
			state.LayersDone = state.LayersTotal
			state.Status = result.Status
			state.Result = &result
		})
	case errors.Is(err, context.Canceled):
		p.finish(func(state *protocol.DockerPullProgress) {
			state.Canceled = true
			state.Error = "镜像拉取已取消"
		})
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		// The total budget expired: free the slot and report a failure, not a
		// cancel, so the page does not read it as an operator decision.
		p.finish(func(state *protocol.DockerPullProgress) {
			state.Failed = true
			state.Error = fmt.Sprintf("镜像拉取超过 %s 总预算，已中止", p.timeout)
		})
	default:
		p.finish(func(state *protocol.DockerPullProgress) {
			state.Failed = true
			state.Error = err.Error()
		})
	}
}

func (p *pullManager) progress(snapshot protocol.DockerPullProgress) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.state.Running {
		return
	}
	startedAt := p.state.StartedAt
	p.state = snapshot
	p.state.StartedAt = startedAt
}

func (p *pullManager) finish(mutate func(*protocol.DockerPullProgress)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mutate(&p.state)
	p.state.Running = false
	p.state.FinishedAt = p.now().Unix()
	p.cancel = nil
}
