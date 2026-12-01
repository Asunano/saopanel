package appstore

// Live container status is supplied by the Docker module through a narrow
// interface. The appstore module never imports the Docker module and never
// opens docker.sock itself.

import (
	"context"
	"errors"

	"saopanel/internal/appstore/manifest"
	"saopanel/pkg/protocol"
)

// ContainerStatus is the small live projection an app card needs.
type ContainerStatus struct {
	State  string
	Health string
	Image  string
	Ports  []int
}

// ContainerStatusReader is wired by the composition root.
type ContainerStatusReader interface {
	AppContainerStatus(ctx context.Context, appID, name string) (ContainerStatus, error)
}

// SetContainerStatus attaches the Docker module after both modules exist.
func (m *Module) SetContainerStatus(reader ContainerStatusReader) {
	m.mu.Lock()
	m.deps.ContainerStatus = reader
	m.mu.Unlock()
}

func (m *Module) liveContainer(ctx context.Context, mf manifest.Manifest) (ContainerStatus, error, bool) {
	if !mf.IsDocker() || mf.Docker == nil {
		return ContainerStatus{}, nil, false
	}
	m.mu.Lock()
	reader := m.deps.ContainerStatus
	m.mu.Unlock()
	if reader == nil {
		return ContainerStatus{}, nil, false
	}
	name := mf.Docker.EffectiveContainerName(mf.ID)
	status, err := reader.AppContainerStatus(ctx, mf.ID, name)
	return status, err, true
}

func containerIsRunning(status ContainerStatus) bool {
	return status.State == "running" || status.State == "restarting" || status.State == "paused"
}

func containerMissing(err error) bool {
	var coded interface{ Code() string }
	return errors.As(err, &coded) && coded.Code() == protocol.CodeDockerContainerNotFound
}
