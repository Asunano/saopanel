package agentcore

// Async image pull. The panel starts a pull and polls it: a 2GB image takes far
// longer than one HTTP request should live, and the operator needs to see which
// phase it is in. One pull at a time per node keeps the memory profile honest
// and makes "cancel" mean something specific.

import (
	"context"
	"errors"
	"sync"
	"time"

	"saopanel/internal/core/rt"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// imagePuller is the seam: *dockerctl.Client in production, a fake in tests.
type imagePuller interface {
	PullWithProgress(ctx context.Context, reference string,
		onProgress dockerctl.PullProgressFunc) (protocol.DockerPullResult, error)
}

// pullManager owns the single pull slot.
type pullManager struct {
	puller imagePuller
	now    func() time.Time

	mu     sync.Mutex
	state  protocol.DockerPullProgress
	cancel context.CancelFunc
}

func newPullManager(puller imagePuller) *pullManager {
	return &pullManager{puller: puller, now: time.Now}
}

// Start kicks off one pull. A second pull while one is running is refused
// instead of queued: the page would otherwise have two progress bars and no
// order.
func (p *pullManager) Start(ctx context.Context, reference string) (protocol.DockerPullProgress, error) {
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
	pullCtx, cancel := context.WithCancel(context.Background())
	p.state = protocol.DockerPullProgress{
		Reference: ref, Running: true, StartedAt: p.now().Unix(),
		Phase: protocol.DockerPullPhaseResolving,
	}
	p.cancel = cancel
	p.mu.Unlock()

	rt.Go("docker.pull", func(context.Context) { p.run(pullCtx, ref) })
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

func (p *pullManager) run(ctx context.Context, ref string) {
	result, err := p.puller.PullWithProgress(ctx, ref, p.progress)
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
