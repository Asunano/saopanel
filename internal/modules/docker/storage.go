package docker

// Volumes and networks. The panel checks nothing about the shape of a volume
// mount here — that belongs to create and to the appstore — but it does require
// the same typed confirmation for deletion that containers already use.

import (
	"context"

	"saopanel/pkg/protocol"
)

func (m *Module) volumes(ctx context.Context, q string, limit, offset int) (protocol.DockerVolumeList, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionVolumes, Query: q, Limit: limit, Offset: offset,
	})
	if err != nil {
		return protocol.DockerVolumeList{}, err
	}
	return decodeAgent[protocol.DockerVolumeList](raw, "存储卷列表")
}

func (m *Module) createVolume(ctx context.Context, name string) (protocol.DockerVolume, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionVolumeCreate, Name: name,
	})
	if err != nil {
		return protocol.DockerVolume{}, err
	}
	out, err := decodeAgent[protocol.DockerVolume](raw, "存储卷")
	if err == nil {
		dockerAudit(ctx, "docker.volume.create", map[string]any{"volume": out.Name})
	}
	return out, err
}

func (m *Module) removeVolume(ctx context.Context, name, confirm string, force bool) (protocol.DockerVolumeRemoveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionVolumeRemove, ID: name, Confirm: confirm, Force: force,
	})
	if err != nil {
		return protocol.DockerVolumeRemoveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerVolumeRemoveResult](raw, "存储卷删除结果")
	if err == nil {
		dockerAudit(ctx, "docker.volume.remove", map[string]any{"volume": out.Name, "force": force})
	}
	return out, err
}

func (m *Module) createNetwork(ctx context.Context, name, driver string) (protocol.DockerNetworkCreateResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionNetworkCreate, Name: name, Driver: driver,
	})
	if err != nil {
		return protocol.DockerNetworkCreateResult{}, err
	}
	out, err := decodeAgent[protocol.DockerNetworkCreateResult](raw, "网络")
	if err == nil {
		dockerAudit(ctx, "docker.network.create", map[string]any{"network": out.Name})
	}
	return out, err
}

func (m *Module) removeNetwork(ctx context.Context, id, confirm string) (protocol.DockerNetworkRemoveResult, error) {
	raw, err := m.callTyped(ctx, protocol.DockerManageRequest{
		Action: protocol.DockerActionNetworkRemove, ID: id, Confirm: confirm,
	})
	if err != nil {
		return protocol.DockerNetworkRemoveResult{}, err
	}
	out, err := decodeAgent[protocol.DockerNetworkRemoveResult](raw, "网络删除结果")
	if err == nil {
		dockerAudit(ctx, "docker.network.remove", map[string]any{"network": out.Name})
	}
	return out, err
}
