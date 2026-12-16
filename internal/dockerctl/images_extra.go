package dockerctl

// Image lifecycle: tag, export, import and push. Push streams like pull, so it
// shares the "one operation at a time, poll for progress" shape the agent uses.

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"saopanel/pkg/protocol"
)

// TagImage points a new reference at an existing image.
func (c *Client) TagImage(ctx context.Context, source, target string) (protocol.DockerImageTagResult, error) {
	src, err := NormalizeImageRef(source)
	if err != nil {
		return protocol.DockerImageTagResult{}, err
	}
	repo, tag := splitImageTag(target)
	if err := checkRepoTag(repo, tag); err != nil {
		return protocol.DockerImageTagResult{}, err
	}
	q := url.Values{"repo": {repo}}
	if tag != "" {
		q.Set("tag", tag)
	}
	resp, err := c.do(ctx, http.MethodPost, "/images/"+url.PathEscape(src)+"/tag", q, nil,
		protocol.CodeDockerImageNotFound)
	if err != nil {
		return protocol.DockerImageTagResult{}, err
	}
	defer resp.Body.Close()
	if _, err := readAndDiscard(resp); err != nil {
		return protocol.DockerImageTagResult{}, err
	}
	c.invalidateImageCache()
	detail, _ := c.fetchImages(ctx)
	out := protocol.DockerImageTagResult{Source: src, Target: target}
	for _, img := range detail {
		for _, ref := range img.RepoTags {
			if ref == target {
				out.ID = img.ID
			}
		}
	}
	return out, nil
}

func checkRepoTag(repo, tag string) error {
	if _, err := NormalizeImageRef(repo); err != nil {
		return err
	}
	if strings.ContainsAny(repo, " \t\r\n") || strings.HasPrefix(repo, "-") {
		return imageInvalid("目标仓库名无效")
	}
	// A colon is legal before the first slash (registry:port) and illegal after
	// the last one: there it belongs to the tag, not the repository.
	if last := strings.LastIndex(repo, "/"); strings.Contains(repo[last+1:], ":") {
		return imageInvalid("目标仓库名含多余的冒号")
	}
	if tag != "" {
		if _, err := NormalizeImageRef(repo + ":" + tag); err != nil {
			return err
		}
	}
	return nil
}

// PushProgressFunc receives one snapshot per daemon line.
type PushProgressFunc func(protocol.DockerPushProgress)

// RegistryAuth is one push credential. It exists only for the duration of a
// push: the panel sends it on the link, the agent builds the header and drops it.
type RegistryAuth struct {
	Username string
	Password string
	Server   string
}

func (a *RegistryAuth) header() (string, error) {
	if a == nil || (a.Username == "" && a.Password == "") {
		return "", nil
	}
	payload, err := json.Marshal(map[string]string{
		"username": a.Username, "password": a.Password, "serveraddress": a.Server,
	})
	if err != nil {
		return "", Coded(protocol.CodeDockerError, "无法编码仓库凭据")
	}
	return base64.URLEncoding.EncodeToString(payload), nil
}

// PushWithProgress uploads every layer. The reference must carry a registry
// host; pushing a bare name would target Docker Hub with whatever credential
// the daemon has cached, which is never what the page meant.
func (c *Client) PushWithProgress(ctx context.Context, reference string, auth *RegistryAuth,
	cb PushProgressFunc) error {
	ref, err := NormalizeImageRef(reference)
	if err != nil {
		return err
	}
	image, tag := splitImageTag(ref)
	host, _ := splitRegistry(image)
	if host == "" || host == "docker.io" {
		return imageInvalid("推送地址必须包含仓库主机，例如 registry.example.com/team/app:1.0")
	}
	q := url.Values{"tag": {tag}}
	header, err := auth.header()
	if err != nil {
		return err
	}
	resp, err := c.rawDoWithAuth(ctx, http.MethodPost, "/images/"+url.PathEscape(image)+"/push", q, header)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return httpErrorFor(resp.StatusCode, protocol.CodeDockerImageNotFound, daemonMessage(raw), true)
	}
	tracker := newPushTracker(ref, host)
	// The progress stream is read message by message, so it needs no byte cap:
	// a cap would cut a large push before its final "Pushed" line.
	dec := json.NewDecoder(resp.Body)
	for {
		var item pushItem
		err := dec.Decode(&item)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return pullStreamError(ctx)
		}
		if item.ErrorDetail.Message != "" || item.Error != "" {
			msg := item.ErrorDetail.Message
			if msg == "" {
				msg = item.Error
			}
			return Coded(protocol.CodeDockerError, "镜像推送失败："+cleanDaemonMessage(msg))
		}
		tracker.apply(item)
		if cb != nil {
			cb(tracker.snapshot())
		}
	}
	c.invalidateImageCache()
	return nil
}

func splitRegistry(image string) (host, rest string) {
	parts := strings.SplitN(image, "/", 2)
	if len(parts) == 2 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		return parts[0], parts[1]
	}
	return "", image
}

// rawDoWithAuth is one versioned request with an optional X-Registry-Auth and a
// streamed response body.
func (c *Client) rawDoWithAuth(ctx context.Context, method, apiPath string,
	query url.Values, auth string) (*http.Response, error) {
	if err := c.ensureVersion(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	apiVersion := c.apiVersionLocked()
	c.mu.Unlock()
	target := c.baseURL + "/v" + apiVersion + apiPath
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return nil, Coded(protocol.CodeDockerRequestInvalid, "无法构造 Docker 请求")
	}
	if auth != "" {
		req.Header.Set("X-Registry-Auth", auth)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	return resp, nil
}

// ExportImage writes `image save` output to dest and returns the byte count.
func (c *Client) ExportImage(ctx context.Context, reference, dest string) (int64, error) {
	ref, err := NormalizeImageRef(reference)
	if err != nil {
		return 0, err
	}
	resp, err := c.do(ctx, http.MethodGet, "/images/"+url.PathEscape(ref)+"/get", nil, nil,
		protocol.CodeDockerImageNotFound)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, Coded(protocol.CodeDockerError, "无法创建导出文件")
	}
	n, copyErr := io.Copy(file, io.LimitReader(resp.Body, maxExportBytes+1))
	closeErr := file.Close()
	switch {
	case copyErr != nil:
		return n, responseReadError(resp, copyErr, "导出镜像失败")
	case closeErr != nil:
		return n, Coded(protocol.CodeDockerError, "写入导出文件失败")
	case n > maxExportBytes:
		return n, Coded(protocol.CodeDockerError, "镜像超过 4 GiB，拒绝导出")
	}
	return n, nil
}

// maxExportBytes bounds one exported tar.
const maxExportBytes = 4 << 30

// LoadImage imports a tar (or tar.gz) from disk.
func (c *Client) LoadImage(ctx context.Context, path string) (protocol.DockerImageLoadResult, error) {
	file, err := os.Open(path)
	if err != nil {
		return protocol.DockerImageLoadResult{}, Coded(protocol.CodeDockerError, "无法读取镜像归档")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return protocol.DockerImageLoadResult{}, Coded(protocol.CodeDockerError, "无法读取镜像归档")
	}
	body := io.Reader(file)
	contentType := "application/x-tar"
	magic := make([]byte, 2)
	if n, _ := file.ReadAt(magic, 0); n == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return protocol.DockerImageLoadResult{}, Coded(protocol.CodeDockerError, "无法读取镜像归档")
		}
		gz, err := gzip.NewReader(file)
		if err != nil {
			return protocol.DockerImageLoadResult{}, Coded(protocol.CodeDockerError, "归档不是有效的 gzip")
		}
		defer gz.Close()
		body = gz
		contentType = "application/x-tar"
	}
	resp, err := c.rawDoStream(ctx, http.MethodPost, "/images/load", nil, body, contentType)
	if err != nil {
		return protocol.DockerImageLoadResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return protocol.DockerImageLoadResult{}, httpErrorFor(resp.StatusCode,
			protocol.CodeDockerError, daemonMessage(raw), true)
	}
	out := protocol.DockerImageLoadResult{Bytes: info.Size()}
	loaded, stream, err := parseLoadStream(ctx, resp.Body)
	if err != nil {
		return protocol.DockerImageLoadResult{}, err
	}
	out.Loaded = loaded
	out.Output = stream
	if len(out.Output) > 4096 {
		out.Output = "…" + out.Output[len(out.Output)-4096:]
		out.Truncated = true
	}
	c.invalidateImageCache()
	return out, nil
}

// parseLoadStream reads the daemon's line-per-image answer. Only a clean io.EOF
// ends it: a cut stream, a cancelled context or an expired budget is a failure
// and must not be reported as a finished import.
func parseLoadStream(ctx context.Context, body io.Reader) ([]string, string, error) {
	var loaded []string
	var stream strings.Builder
	dec := json.NewDecoder(body)
	for {
		var item struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if err := dec.Decode(&item); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, "", loadStreamError(ctx)
		}
		if strings.TrimSpace(item.Error) != "" {
			return nil, "", Coded(protocol.CodeDockerError,
				"镜像导入失败："+cleanDaemonMessage(item.Error))
		}
		stream.WriteString(item.Stream)
		if idx := strings.Index(item.Stream, "Loaded image: "); idx >= 0 {
			line := strings.TrimSpace(item.Stream[idx+len("Loaded image: "):])
			if line != "" {
				loaded = append(loaded, line)
			}
		}
	}
	return loaded, strings.TrimSpace(stream.String()), nil
}

// loadStreamError keeps a cancelled or timed-out import distinguishable from a
// broken daemon stream, the same way a pull does.
func loadStreamError(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return fmt.Errorf("镜像导入已取消：%w", context.Canceled)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Coded(protocol.CodeDockerTimeout, "Docker 镜像导入超时")
	default:
		return Coded(protocol.CodeDockerError, "Docker 导入响应无法解析")
	}
}

// rawDoStream is rawDoWithAuth for a request with a body.
func (c *Client) rawDoStream(ctx context.Context, method, apiPath string, query url.Values,
	body io.Reader, contentType string) (*http.Response, error) {
	if err := c.ensureVersion(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	apiVersion := c.apiVersionLocked()
	c.mu.Unlock()
	target := c.baseURL + "/v" + apiVersion + apiPath
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, Coded(protocol.CodeDockerRequestInvalid, "无法构造 Docker 请求")
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	return resp, nil
}
