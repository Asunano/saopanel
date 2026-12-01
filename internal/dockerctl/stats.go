package dockerctl

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

type dockerStatsRaw struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Read   string            `json:"read"`
	CPU    dockerCPUStats    `json:"cpu_stats"`
	PreCPU dockerCPUStats    `json:"precpu_stats"`
	Memory dockerMemoryStats `json:"memory_stats"`
	Pids   struct {
		Current int `json:"current"`
	} `json:"pids_stats"`
	Blkio struct {
		IoServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value int64  `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
	Networks map[string]struct {
		RXBytes int64 `json:"rx_bytes"`
		TXBytes int64 `json:"tx_bytes"`
	} `json:"networks"`
}

type dockerCPUStats struct {
	CPUUsage struct {
		TotalUsage  uint64   `json:"total_usage"`
		PercpuUsage []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	SystemUsage uint64 `json:"system_cpu_usage"`
	OnlineCPUs  int    `json:"online_cpus"`
}

type dockerMemoryStats struct {
	Usage uint64            `json:"usage"`
	Limit uint64            `json:"limit"`
	Stats map[string]uint64 `json:"stats"`
}

// Stats asks for one non-streaming sample. The CPU percentage is the Docker
// formula over the delta between this sample and its embedded pre-sample.
func (c *Client) Stats(ctx context.Context, id string) (protocol.DockerStats, error) {
	ref, err := NormalizeContainerRef(id)
	if err != nil {
		return protocol.DockerStats{}, err
	}
	q := url.Values{"stream": {"false"}}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/stats",
		q, nil, protocol.CodeDockerContainerNotFound)
	if err != nil {
		return protocol.DockerStats{}, err
	}
	var raw dockerStatsRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerStats{}, err
	}
	return projectStats(raw, c.now()), nil
}

func projectStats(raw dockerStatsRaw, now time.Time) protocol.DockerStats {
	out := protocol.DockerStats{
		ContainerID: raw.ID, Name: cleanName(raw.Name),
		PIDs: raw.Pids.Current, ReadAt: now.UTC(),
	}
	if out.ContainerID == "" {
		out.ContainerID = raw.ID
	}
	out.CPUPercent = cpuPercent(raw.CPU, raw.PreCPU)
	out.MemoryUsage = int64(raw.Memory.Usage)
	out.MemoryLimit = int64(raw.Memory.Limit)
	if raw.Memory.Limit > 0 {
		out.MemoryPercent = float64(raw.Memory.Usage) / float64(raw.Memory.Limit) * 100
	}
	for _, n := range raw.Networks {
		out.NetworkRX += n.RXBytes
		out.NetworkTX += n.TXBytes
	}
	for _, b := range raw.Blkio.IoServiceBytesRecursive {
		switch strings.ToLower(b.Op) {
		case "read":
			out.BlockRead += b.Value
		case "write":
			out.BlockWrite += b.Value
		}
	}
	return out
}

func cpuPercent(cur, pre dockerCPUStats) float64 {
	cpuDelta := cur.CPUUsage.TotalUsage - pre.CPUUsage.TotalUsage
	systemDelta := cur.SystemUsage - pre.SystemUsage
	if cpuDelta == 0 || systemDelta == 0 || cur.CPUUsage.TotalUsage < pre.CPUUsage.TotalUsage ||
		cur.SystemUsage < pre.SystemUsage {
		return 0
	}
	cpus := cur.OnlineCPUs
	if cpus == 0 {
		cpus = len(cur.CPUUsage.PercpuUsage)
	}
	if cpus == 0 {
		cpus = 1
	}
	return float64(cpuDelta) / float64(systemDelta) * float64(cpus) * 100
}
