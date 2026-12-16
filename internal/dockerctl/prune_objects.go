package dockerctl

// Bulk cleanup for the objects a container page accumulates: stopped
// containers, unused volumes, unused networks and the build cache. Each one is
// irreversible, so each takes the same typed confirmation as an image prune:
// the literal PRUNE. The daemon deletes only unused objects by default; a named
// volume is additionally protected behind the explicit all flag.

import (
	"context"
	"net/http"
	"net/url"

	"saopanel/pkg/protocol"
)

// normalizePruneLiteral accepts the one confirmation phrase every bulk cleanup
// uses, case-insensitively, and returns the canonical spelling.
func normalizePruneLiteral(confirm, message string) (string, error) {
	value, err := NormalizeConfirm(confirm)
	if err != nil {
		return "", err
	}
	if !equalFoldASCII(value, "prune") {
		return "", Coded(protocol.CodeDockerConfirmInvalid, message)
	}
	return "PRUNE", nil
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// PruneContainers removes every stopped container. Running containers are never
// touched: the daemon's own prune endpoint applies that rule, and the panel does
// not add a force switch.
func (c *Client) PruneContainers(ctx context.Context, confirm string) (protocol.DockerPruneResult, error) {
	if _, err := normalizePruneLiteral(confirm, "请输入 PRUNE 确认清理已停止的容器"); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/containers/prune", nil, nil, protocol.CodeDockerError)
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	var raw struct {
		ContainersDeleted []string `json:"ContainersDeleted"`
		SpaceReclaimed    int64    `json:"SpaceReclaimed"`
	}
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	c.invalidateContainerCache()
	return protocol.DockerPruneResult{
		Deleted: raw.ContainersDeleted, SpaceReclaimed: raw.SpaceReclaimed,
	}, nil
}

// PruneVolumes removes unused anonymous volumes. all also removes unused named
// volumes, which is the one case where this panel deletes data an operator
// explicitly created, so it needs its own flag from the caller.
func (c *Client) PruneVolumes(ctx context.Context, confirm string, all bool) (protocol.DockerPruneResult, error) {
	if _, err := normalizePruneLiteral(confirm, "请输入 PRUNE 确认清理未使用的存储卷"); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	q := url.Values{}
	if all {
		// The Engine API filters are a JSON map of string lists, exactly what
		// the CLI sends for `docker volume prune --all`.
		q.Set("filters", `{"all":["true"]}`)
	}
	resp, err := c.do(ctx, http.MethodPost, "/volumes/prune", q, nil, protocol.CodeDockerError)
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	var raw struct {
		VolumesDeleted []string `json:"VolumesDeleted"`
		SpaceReclaimed int64    `json:"SpaceReclaimed"`
	}
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	return protocol.DockerPruneResult{
		Deleted: raw.VolumesDeleted, SpaceReclaimed: raw.SpaceReclaimed,
	}, nil
}

// PruneNetworks removes unused networks. The daemon refuses to remove the
// built-in bridge, host and none networks through this endpoint.
func (c *Client) PruneNetworks(ctx context.Context, confirm string) (protocol.DockerPruneResult, error) {
	if _, err := normalizePruneLiteral(confirm, "请输入 PRUNE 确认清理未使用的网络"); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/networks/prune", nil, nil, protocol.CodeDockerError)
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	var raw struct {
		NetworksDeleted []string `json:"NetworksDeleted"`
		SpaceReclaimed  int64    `json:"SpaceReclaimed"`
	}
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	c.invalidateNetworkCache()
	return protocol.DockerPruneResult{
		Deleted: raw.NetworksDeleted, SpaceReclaimed: raw.SpaceReclaimed,
	}, nil
}

// PruneBuildCache removes the build cache. The daemon reports cache record ids
// rather than names; a caller that only shows space reclaimed ignores them.
func (c *Client) PruneBuildCache(ctx context.Context, confirm string) (protocol.DockerPruneResult, error) {
	if _, err := normalizePruneLiteral(confirm, "请输入 PRUNE 确认清理构建缓存"); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/build/prune", nil, nil, protocol.CodeDockerError)
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	var raw struct {
		CachesDeleted  []string `json:"CachesDeleted"`
		SpaceReclaimed int64    `json:"SpaceReclaimed"`
	}
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	out := protocol.DockerPruneResult{SpaceReclaimed: raw.SpaceReclaimed}
	out.Deleted = raw.CachesDeleted
	return out, nil
}
