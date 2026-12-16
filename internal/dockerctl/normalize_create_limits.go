package dockerctl

// Create-time network and resource limits (P10 T9). The closed create vocabulary
// gains one existing user network and two ceilings. A limit pair is all-or-none
// so the page cannot produce a container with memory capped but CPU unlimited
// by accident; zero still means "not limited".

import (
	"context"
	"strings"

	"saopanel/pkg/protocol"
)

const (
	// minMemoryBytes is the smallest ceiling the page offers. A lower value
	// OOM-kills most daemons before they start.
	minMemoryBytes = 6 << 20
	maxMemoryBytes = 1 << 40 // 1 TiB
	// 0.01 CPU to 64 CPUs, expressed as NanoCPUs (1e-9 CPU).
	minNanoCPUs = 10_000_000
	maxNanoCPUs = 64_000_000_000
)

// normalizeCreateLimits validates the network name and the two ceilings. Called
// from NormalizeCreateSpec so both the panel and the agent check the same shape.
func normalizeCreateLimits(spec *protocol.DockerCreateSpec) error {
	network := strings.TrimSpace(spec.Network)
	if network != "" {
		name, err := NormalizeStorageName(network, "网络名")
		if err != nil {
			return err
		}
		switch strings.ToLower(name) {
		case "host", "none":
			return Coded(protocol.CodeDockerRequestInvalid, "不能使用 host 或 none 网络")
		}
		spec.Network = name
	}
	if spec.MemoryBytes < 0 || spec.NanoCPUs < 0 {
		return Coded(protocol.CodeDockerRequestInvalid, "内存/CPU 限额不能为负")
	}
	if (spec.MemoryBytes == 0) != (spec.NanoCPUs == 0) {
		return Coded(protocol.CodeDockerRequestInvalid, "内存和 CPU 限额必须同时设置或同时留空")
	}
	if spec.MemoryBytes > 0 && (spec.MemoryBytes < minMemoryBytes || spec.MemoryBytes > maxMemoryBytes) {
		return Coded(protocol.CodeDockerRequestInvalid, "内存限额必须在 6 MiB 到 1 TiB 之间")
	}
	if spec.NanoCPUs > 0 && (spec.NanoCPUs < minNanoCPUs || spec.NanoCPUs > maxNanoCPUs) {
		return Coded(protocol.CodeDockerRequestInvalid, "CPU 限额必须在 0.01 到 64 核之间")
	}
	return nil
}

// requireNetwork resolves the requested network through the daemon so a create
// cannot name a network that vanished after the form loaded. An empty name keeps
// Docker's default bridge and skips the extra list.
func (c *Client) requireNetwork(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	networks, err := c.fetchNetworks(ctx)
	if err != nil {
		return err
	}
	for _, network := range networks {
		if network.Name != name {
			continue
		}
		if network.Driver != "bridge" && network.Driver != "overlay" {
			return Coded(protocol.CodeDockerNetworkNotFound,
				"网络 "+name+" 的驱动 "+network.Driver+" 不能用于创建容器")
		}
		return nil
	}
	return Coded(protocol.CodeDockerNetworkNotFound, "网络 "+name+" 不存在")
}
