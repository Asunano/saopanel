package dockerctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"saopanel/pkg/protocol"
)

type dockerImageRaw struct {
	ID          string   `json:"Id"`
	RepoTags    []string `json:"RepoTags"`
	RepoDigests []string `json:"RepoDigests"`
	Created     int64    `json:"Created"`
	Size        int64    `json:"Size"`
	SharedSize  int64    `json:"SharedSize"`
	Containers  int      `json:"Containers"`
}

// ListImages returns the unpaginated safe image projection.
func (c *Client) ListImages(ctx context.Context) (protocol.DockerImageList, error) {
	return c.ListImagesPage(ctx, "", 0, 0)
}

func (c *Client) fetchImages(ctx context.Context) ([]protocol.DockerImage, error) {
	resp, err := c.do(ctx, http.MethodGet, "/images/json", nil, nil, protocol.CodeDockerImageNotFound)
	if err != nil {
		return nil, err
	}
	var rows []dockerImageRaw
	if err := decodeResponse(resp, &rows); err != nil {
		return nil, err
	}
	out := make([]protocol.DockerImage, 0, len(rows))
	for _, row := range rows {
		out = append(out, protocol.DockerImage{
			ID: row.ID, RepoTags: row.RepoTags, RepoDigests: row.RepoDigests,
			Created: row.Created, Size: row.Size, SharedSize: row.SharedSize,
			Containers: row.Containers,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return imageName(out[i]) < imageName(out[j])
	})
	return out, nil
}

func imageName(img protocol.DockerImage) string {
	if len(img.RepoTags) > 0 {
		return img.RepoTags[0]
	}
	return img.ID
}

// PullProgressFunc receives one snapshot per daemon line while a pull runs.
type PullProgressFunc func(protocol.DockerPullProgress)

// Pull streams the daemon's JSON progress and returns only the final summary.
// Callers that want to watch it use PullWithProgress.
func (c *Client) Pull(ctx context.Context, reference string) (protocol.DockerPullResult, error) {
	return c.PullWithProgress(ctx, reference, nil)
}

// PullWithProgress is Pull with a callback. The stream is still consumed
// incrementally, so a large pull never accumulates in memory; only the layer
// totals are kept.
func (c *Client) PullWithProgress(ctx context.Context, reference string,
	onProgress PullProgressFunc) (protocol.DockerPullResult, error) {
	ref, err := NormalizeImageRef(reference)
	if err != nil {
		return protocol.DockerPullResult{}, err
	}
	image, tag := splitImageTag(ref)
	q := url.Values{"fromImage": {image}}
	if tag != "" {
		q.Set("tag", tag)
	}
	resp, err := c.doKeepDetail(ctx, http.MethodPost, "/images/create", q, nil,
		protocol.CodeDockerImageNotFound, true)
	if err != nil {
		return protocol.DockerPullResult{}, err
	}
	defer resp.Body.Close()
	tracker := newPullTracker(ref)
	result := protocol.DockerPullResult{Reference: ref}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 16<<20))
	for {
		var item pullItem
		decodeErr := dec.Decode(&item)
		if errors.Is(decodeErr, io.EOF) {
			break
		}
		if decodeErr != nil {
			return protocol.DockerPullResult{}, pullStreamError(ctx)
		}
		if strings.TrimSpace(item.Error) != "" {
			return protocol.DockerPullResult{}, Coded(protocol.CodeDockerError,
				"镜像拉取失败："+cleanDaemonMessage(item.Error))
		}
		tracker.apply(item)
		if onProgress != nil {
			onProgress(tracker.snapshot())
		}
		applyPullSummary(&result, item)
	}
	if result.Status == "" {
		result.Status = "pulled"
	}
	c.invalidateImageCache()
	return result, nil
}

// pullStreamError keeps cancellation distinguishable from a broken stream: the
// agent answers "canceled" for one and "failed" for the other.
func pullStreamError(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return fmt.Errorf("镜像拉取已取消：%w", context.Canceled)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Coded(protocol.CodeDockerTimeout, "Docker 镜像拉取超时")
	default:
		return Coded(protocol.CodeDockerError, "Docker 拉取响应无法解析")
	}
}

func applyPullSummary(result *protocol.DockerPullResult, item pullItem) {
	if item.Status != "" {
		result.Status = item.Status
		if digest := strings.TrimSpace(strings.TrimPrefix(item.Status, "Digest: ")); digest != item.Status {
			result.Digest = digest
		}
	}
	if item.Aux.ID != "" {
		result.ID = item.Aux.ID
	}
}

func splitImageTag(ref string) (image, tag string) {
	if strings.Contains(ref, "@") {
		return ref, ""
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, ""
}

// RemoveImage requires typed confirmation matching the reference or one of the
// image's tags. The daemon is not asked to delete anything before that check.
func (c *Client) RemoveImage(ctx context.Context, reference, confirm string, force bool) (protocol.DockerImageRemoveResult, error) {
	ref, err := NormalizeImageRef(reference)
	if err != nil {
		return protocol.DockerImageRemoveResult{}, err
	}
	confirm, err = NormalizeConfirm(confirm)
	if err != nil {
		return protocol.DockerImageRemoveResult{}, err
	}
	tags, id, err := c.imageRefs(ctx, ref)
	if err != nil {
		return protocol.DockerImageRemoveResult{}, err
	}
	if !confirmMatchesImage(confirm, ref, id, tags) {
		return protocol.DockerImageRemoveResult{}, Coded(protocol.CodeDockerConfirmInvalid,
			"请准确输入镜像引用确认删除")
	}
	q := url.Values{}
	if force {
		q.Set("force", "1")
	}
	resp, err := c.do(ctx, http.MethodDelete, "/images/"+url.PathEscape(ref),
		q, nil, protocol.CodeDockerImageNotFound)
	if err != nil {
		return protocol.DockerImageRemoveResult{}, err
	}
	var rows []struct {
		Deleted  string `json:"Deleted"`
		Untagged string `json:"Untagged"`
	}
	if err := decodeResponse(resp, &rows); err != nil {
		return protocol.DockerImageRemoveResult{}, err
	}
	out := protocol.DockerImageRemoveResult{Reference: ref}
	for _, row := range rows {
		if row.Deleted != "" {
			out.Deleted = append(out.Deleted, row.Deleted)
		} else if row.Untagged != "" {
			out.Deleted = append(out.Deleted, row.Untagged)
		}
	}
	c.invalidateImageCache()
	c.invalidateContainerCache()
	return out, nil
}

func (c *Client) imageRefs(ctx context.Context, ref string) ([]string, string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json",
		nil, nil, protocol.CodeDockerImageNotFound)
	if err != nil {
		return nil, "", err
	}
	var raw struct {
		ID       string   `json:"Id"`
		RepoTags []string `json:"RepoTags"`
	}
	if err := decodeResponse(resp, &raw); err != nil {
		return nil, "", err
	}
	return raw.RepoTags, raw.ID, nil
}

func confirmMatchesImage(confirm, ref, id string, tags []string) bool {
	if confirm == ref || confirm == id {
		return true
	}
	for _, tag := range tags {
		if confirm == tag {
			return true
		}
	}
	return false
}

// Prune deletes dangling images. The typed confirmation is exactly PRUNE.
func (c *Client) Prune(ctx context.Context, confirm string) (protocol.DockerPruneResult, error) {
	confirm, err := NormalizeConfirm(confirm)
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	if confirm != "PRUNE" {
		return protocol.DockerPruneResult{}, Coded(protocol.CodeDockerConfirmInvalid,
			"请输入 PRUNE 确认清理悬空镜像")
	}
	resp, err := c.do(ctx, http.MethodPost, "/images/prune", nil, nil, protocol.CodeDockerImageNotFound)
	if err != nil {
		return protocol.DockerPruneResult{}, err
	}
	var raw struct {
		ImagesDeleted []struct {
			Deleted  string `json:"Deleted"`
			Untagged string `json:"Untagged"`
		} `json:"ImagesDeleted"`
		SpaceReclaimed int64 `json:"SpaceReclaimed"`
	}
	if err := decodeResponse(resp, &raw); err != nil {
		return protocol.DockerPruneResult{}, err
	}
	out := protocol.DockerPruneResult{SpaceReclaimed: raw.SpaceReclaimed}
	for _, row := range raw.ImagesDeleted {
		if row.Deleted != "" {
			out.Deleted = append(out.Deleted, row.Deleted)
		} else if row.Untagged != "" {
			out.Deleted = append(out.Deleted, row.Untagged)
		}
	}
	c.invalidateImageCache()
	return out, nil
}
