package dockerctl

// Engine information (P9-3). GET /info carries the version, storage driver,
// root directory and container/image counters; /volumes and /networks supply
// the two counts /info omits; /system/df is a best-effort disk sample, because
// on a big host it can walk the whole image store and must never make the host
// card fail.

import (
	"context"
	"net/http"
	"time"

	"saopanel/pkg/protocol"
)

const (
	engineInfoTimeout = 8 * time.Second
	systemDFTimeout   = 5 * time.Second
)

type engineInfoRaw struct {
	Containers        int    `json:"Containers"`
	ContainersRunning int    `json:"ContainersRunning"`
	ContainersPaused  int    `json:"ContainersPaused"`
	ContainersStopped int    `json:"ContainersStopped"`
	Images            int    `json:"Images"`
	Driver            string `json:"Driver"`
	DockerRootDir     string `json:"DockerRootDir"`
}

type systemDFRaw struct {
	LayersSize int64 `json:"LayersSize"`
	Images     []struct {
		Size       int64 `json:"Size"`
		SharedSize int64 `json:"SharedSize"`
		Containers int64 `json:"Containers"`
	} `json:"Images"`
	Containers []struct {
		SizeRw int64 `json:"SizeRw"`
	} `json:"Containers"`
	Volumes []struct {
		UsageData *struct {
			Size     int64 `json:"Size"`
			RefCount int   `json:"RefCount"`
		} `json:"UsageData"`
	} `json:"Volumes"`
	BuildCache []struct {
		Size  int64 `json:"Size"`
		InUse bool  `json:"InUse"`
	} `json:"BuildCache"`
}

// EngineInfo projects one daemon sample. /info is required; the volume/network
// counts and the df sample are optional and reported through their own fields
// instead of failing the whole answer.
func (c *Client) EngineInfo(ctx context.Context) (protocol.DockerEngineInfo, error) {
	version, apiVersion, err := c.Probe(ctx)
	if err != nil {
		return protocol.DockerEngineInfo{}, err
	}
	infoCtx, cancel := context.WithTimeout(ctx, engineInfoTimeout)
	defer cancel()
	resp, err := c.do(infoCtx, http.MethodGet, "/info", nil, nil, protocol.CodeDockerError)
	if err != nil {
		return protocol.DockerEngineInfo{}, err
	}
	var raw engineInfoRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerEngineInfo{}, err
	}
	out := protocol.DockerEngineInfo{
		Version: version, APIVersion: apiVersion,
		StorageDriver: raw.Driver, RootDir: raw.DockerRootDir,
		Containers: raw.Containers, ContainersRunning: raw.ContainersRunning,
		ContainersPaused: raw.ContainersPaused, ContainersStopped: raw.ContainersStopped,
		Images: raw.Images, ReadAt: c.now(),
	}
	out.Volumes = c.countVolumes(ctx)
	out.Networks = c.countNetworks(ctx)
	out.SystemDF, out.SystemDFError = c.systemDF(ctx)
	return out, nil
}

func (c *Client) countVolumes(ctx context.Context) int {
	resp, err := c.do(ctx, http.MethodGet, "/volumes", nil, nil, "")
	if err != nil {
		return 0
	}
	var body struct {
		Volumes []struct{} `json:"Volumes"`
	}
	if err := decodeResponse(resp, &body); err != nil {
		return 0
	}
	return len(body.Volumes)
}

func (c *Client) countNetworks(ctx context.Context) int {
	networks, err := c.cachedNetworks(ctx)
	if err != nil {
		return 0
	}
	return len(networks)
}

// systemDF answers /system/df on its own short budget. The error is returned as
// text rather than as a failure: a page that already has the engine card must
// not lose it because the disk walk timed out.
func (c *Client) systemDF(ctx context.Context) (*protocol.DockerSystemDF, string) {
	dfCtx, cancel := context.WithTimeout(ctx, systemDFTimeout)
	defer cancel()
	resp, err := c.do(dfCtx, http.MethodGet, "/system/df", nil, nil, "")
	if err != nil {
		return nil, err.Error()
	}
	var raw systemDFRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return nil, err.Error()
	}
	return projectSystemDF(raw), ""
}

func projectSystemDF(raw systemDFRaw) *protocol.DockerSystemDF {
	out := &protocol.DockerSystemDF{
		Images: len(raw.Images), Containers: len(raw.Containers),
		Volumes: len(raw.Volumes), BuildCache: len(raw.BuildCache),
		TotalSize: raw.LayersSize,
	}
	for _, image := range raw.Images {
		out.ImagesSize += image.Size
		if image.Containers == 0 {
			out.ImagesReclaimable += image.Size
		}
	}
	for _, container := range raw.Containers {
		out.ContainersSize += container.SizeRw
		out.TotalSize += container.SizeRw
	}
	for _, volume := range raw.Volumes {
		if volume.UsageData == nil {
			continue
		}
		out.VolumesSize += volume.UsageData.Size
		out.TotalSize += volume.UsageData.Size
		if volume.UsageData.RefCount == 0 {
			out.VolumesReclaimable += volume.UsageData.Size
		}
	}
	for _, cache := range raw.BuildCache {
		out.BuildCacheSize += cache.Size
		out.TotalSize += cache.Size
		if !cache.InUse {
			out.BuildCacheReclaim += cache.Size
		}
	}
	out.Reclaimable = out.ImagesReclaimable + out.VolumesReclaimable + out.BuildCacheReclaim
	return out
}
