package dockerctl

import (
	"context"
	"strings"

	"saopanel/pkg/protocol"
)

// ListContainersPage filters and pages the cached list projection. q is matched
// on the daemon's safe fields only; no inspect is performed per row.
func (c *Client) ListContainersPage(ctx context.Context, all bool, q string, limit, offset int) (protocol.DockerContainerList, error) {
	return c.ListContainersPageState(ctx, all, q, "", limit, offset)
}

// ListContainersPageState adds the coarse running/stopped filter before paging.
func (c *Client) ListContainersPageState(ctx context.Context, all bool, q, state string, limit, offset int) (protocol.DockerContainerList, error) {
	rows, err := c.cachedContainers(ctx, all)
	if err != nil {
		return protocol.DockerContainerList{}, err
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	filtered := make([]protocol.DockerContainer, 0, len(rows))
	for _, row := range rows {
		if (needle == "" || containerMatches(row, needle)) && containerMatchesState(row.State, state) {
			filtered = append(filtered, row)
		}
	}
	page, total, more := paginate(filtered, limit, offset)
	return protocol.DockerContainerList{
		Containers: page, Count: total, Total: total,
		Limit: limit, Offset: offset, HasMore: more,
	}, nil
}

// containerIsRunning is the one predicate the list filter and the overview
// counter share: a container that is restarting or paused is still up.
func containerIsRunning(state string) bool {
	return state == "running" || state == "restarting" || state == "paused"
}

func containerMatchesState(state, want string) bool {
	if want == "" || want == "all" {
		return true
	}
	running := containerIsRunning(state)
	if want == "running" {
		return running
	}
	return !running
}

// ListImagesPage is the paginated image list.
func (c *Client) ListImagesPage(ctx context.Context, q string, limit, offset int) (protocol.DockerImageList, error) {
	rows, err := c.cachedImages(ctx)
	if err != nil {
		return protocol.DockerImageList{}, err
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	filtered := make([]protocol.DockerImage, 0, len(rows))
	for _, row := range rows {
		if needle == "" || imageMatches(row, needle) {
			filtered = append(filtered, row)
		}
	}
	page, total, more := paginate(filtered, limit, offset)
	return protocol.DockerImageList{
		Images: page, Count: total, Total: total,
		Limit: limit, Offset: offset, HasMore: more,
	}, nil
}

// ListNetworksPage is the paginated network list.
func (c *Client) ListNetworksPage(ctx context.Context, q string, limit, offset int) (protocol.DockerNetworkList, error) {
	rows, err := c.cachedNetworks(ctx)
	if err != nil {
		return protocol.DockerNetworkList{}, err
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	filtered := make([]protocol.DockerNetwork, 0, len(rows))
	for _, row := range rows {
		if needle == "" || networkMatches(row, needle) {
			filtered = append(filtered, row)
		}
	}
	page, total, more := paginate(filtered, limit, offset)
	return protocol.DockerNetworkList{
		Networks: page, Count: total, Total: total,
		Limit: limit, Offset: offset, HasMore: more,
	}, nil
}

func containerMatches(row protocol.DockerContainer, needle string) bool {
	fields := []string{
		row.Name, row.ID, row.Image, row.ComposeProject, row.ComposeService,
		row.AppID, row.AppVersion,
	}
	for _, value := range fields {
		if strings.Contains(strings.ToLower(value), needle) {
			return true
		}
	}
	return false
}

func imageMatches(row protocol.DockerImage, needle string) bool {
	if strings.Contains(strings.ToLower(row.ID), needle) {
		return true
	}
	for _, value := range append(append([]string{}, row.RepoTags...), row.RepoDigests...) {
		if strings.Contains(strings.ToLower(value), needle) {
			return true
		}
	}
	return false
}

func networkMatches(row protocol.DockerNetwork, needle string) bool {
	if strings.Contains(strings.ToLower(row.Name), needle) ||
		strings.Contains(strings.ToLower(row.ID), needle) ||
		strings.Contains(strings.ToLower(row.Driver), needle) {
		return true
	}
	for _, value := range row.Containers {
		if strings.Contains(strings.ToLower(value), needle) {
			return true
		}
	}
	return false
}

func paginate[T any](rows []T, limit, offset int) ([]T, int, bool) {
	total := len(rows)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []T{}, total, false
	}
	end := total
	if limit > 0 && offset+limit < total {
		end = offset + limit
	}
	return rows[offset:end], total, end < total
}
