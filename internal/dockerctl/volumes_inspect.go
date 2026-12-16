package dockerctl

// One volume inspect. The backup bundle needs the local driver's Mountpoint,
// which the list projection also carries but the caller must not have to page
// through every volume on the host to find it.

import (
	"context"
	"net/http"
	"net/url"

	"saopanel/pkg/protocol"
)

// InspectVolume reads one named volume. A missing volume keeps
// docker_container_not_found, the only not-found code the protocol offers for an
// object that is neither a container image nor a network.
func (c *Client) InspectVolume(ctx context.Context, name string) (protocol.DockerVolume, error) {
	name, err := NormalizeStorageName(name, "存储卷名")
	if err != nil {
		return protocol.DockerVolume{}, err
	}
	resp, err := c.do(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name),
		nil, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerVolume{}, err
	}
	var raw dockerVolumeRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerVolume{}, err
	}
	if raw.Name == "" {
		return protocol.DockerVolume{}, Coded(protocol.CodeDockerContainerNotFound, "存储卷不存在")
	}
	return protocol.DockerVolume{
		Name: raw.Name, Driver: raw.Driver, Mountpoint: raw.Mountpoint,
		CreatedAt: raw.CreatedAt, Scope: raw.Scope, Labels: raw.Labels,
	}, nil
}
