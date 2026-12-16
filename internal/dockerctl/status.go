package dockerctl

import (
	"context"

	"saopanel/pkg/protocol"
)

// Status probes the daemon and summarizes what the module page needs.
func (c *Client) Status(ctx context.Context) (protocol.DockerRuntimeStatus, error) {
	version, apiVersion, err := c.Probe(ctx)
	if err != nil {
		return protocol.DockerRuntimeStatus{}, err
	}
	containers, err := c.ListContainers(ctx, true)
	if err != nil {
		return protocol.DockerRuntimeStatus{}, err
	}
	images, err := c.ListImages(ctx)
	if err != nil {
		return protocol.DockerRuntimeStatus{}, err
	}
	compose := groupCompose(containers.Containers)
	out := protocol.DockerRuntimeStatus{
		Version: version, APIVersion: apiVersion,
		ContainersTotal: containers.Count, Images: images.Count,
		ComposeProjects: compose.Count, Socket: c.Socket(),
	}
	for _, ctr := range containers.Containers {
		if containerIsRunning(ctr.State) {
			out.ContainersRunning++
		}
	}
	return out, nil
}

// Close releases idle transport connections.
func (c *Client) Close() {
	c.http.CloseIdleConnections()
}
