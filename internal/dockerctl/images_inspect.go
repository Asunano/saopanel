package dockerctl

// Image metadata for the project backup bundle. `docker save` only needs a
// reference, but the manifest records the immutable image ID and digest so a
// restored bundle can be matched even when a tag moved. This is additive: the
// existing list/export/load surface is unchanged.

import (
	"context"
	"net/http"
	"net/url"

	"saopanel/pkg/protocol"
)

// ImageInfo is the subset of `image inspect` a backup manifest needs.
type ImageInfo struct {
	ID           string
	RepoTags     []string
	RepoDigests  []string
	OS           string
	Architecture string
	Variant      string
	Size         int64
}

type dockerImageInspectRaw struct {
	ID           string   `json:"Id"`
	RepoTags     []string `json:"RepoTags"`
	RepoDigests  []string `json:"RepoDigests"`
	Size         int64    `json:"Size"`
	Os           string   `json:"Os"`
	Architecture string   `json:"Architecture"`
	Variant      string   `json:"Variant"`
}

// InspectImage reads one image's ID, repo digests and platform. A missing
// image keeps docker_image_not_found, so the exporter can fail before writing
// a bundle that cannot be restored.
func (c *Client) InspectImage(ctx context.Context, reference string) (ImageInfo, error) {
	ref, err := NormalizeImageRef(reference)
	if err != nil {
		return ImageInfo{}, err
	}
	resp, err := c.do(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/json",
		nil, nil, protocol.CodeDockerImageNotFound)
	if err != nil {
		return ImageInfo{}, err
	}
	var raw dockerImageInspectRaw
	if err := decodeResponse(resp, &raw); err != nil {
		return ImageInfo{}, err
	}
	if raw.ID == "" {
		return ImageInfo{}, Coded(protocol.CodeDockerImageInvalid, "镜像检查结果缺少 ID")
	}
	return ImageInfo{
		ID: raw.ID, RepoTags: append([]string{}, raw.RepoTags...),
		RepoDigests: append([]string{}, raw.RepoDigests...), OS: raw.Os,
		Architecture: raw.Architecture, Variant: raw.Variant, Size: raw.Size,
	}, nil
}
