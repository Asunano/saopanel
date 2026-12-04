package docker

// The async image pull. The panel starts it, then polls; the agent owns the
// only progress state, so a closed browser tab leaves the pull running and a
// reopened page picks the progress back up.

import (
	"context"

	"saopanel/pkg/protocol"
)

func (m *Module) startPull(ctx context.Context, reference string) (protocol.DockerPullProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionPullStart, Reference: reference,
	})
	if err != nil {
		return protocol.DockerPullProgress{}, err
	}
	out, err := decodeAgent[protocol.DockerPullProgress](raw, "镜像拉取进度")
	if err == nil {
		dockerAudit(ctx, "docker.image.pull.start", map[string]any{
			"reference": out.Reference,
		})
	}
	return out, err
}

// pullStatus answers the poll. It is a read, so it stays out of the audit log:
// one line per second per open page would drown the record.
func (m *Module) pullStatus(ctx context.Context) (protocol.DockerPullProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionPullStatus,
	})
	if err != nil {
		return protocol.DockerPullProgress{}, err
	}
	return decodeAgent[protocol.DockerPullProgress](raw, "镜像拉取进度")
}

func (m *Module) cancelPull(ctx context.Context) (protocol.DockerPullProgress, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionPullCancel,
	})
	if err != nil {
		return protocol.DockerPullProgress{}, err
	}
	out, err := decodeAgent[protocol.DockerPullProgress](raw, "镜像拉取进度")
	if err == nil {
		dockerAudit(ctx, "docker.image.pull.cancel", map[string]any{
			"reference": out.Reference,
		})
	}
	return out, err
}
