package dockerctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"saopanel/pkg/protocol"
)

const (
	maxResponseBytes = 8 << 20
	probeTimeout     = 5 * time.Second
)

// Options describe one local Docker Engine. BaseURL and HTTPClient exist for
// httptest; production leaves them empty and uses the Unix socket transport.
type Options struct {
	Socket     string
	BaseURL    string
	HTTPClient *http.Client
	Now        func() time.Time
}

// Client talks to one Docker Engine. It probes /version once and then pins the
// daemon's advertised API version for every later request.
type Client struct {
	socket  string
	baseURL string
	http    *http.Client
	now     func() time.Time
	sleep   func(context.Context, time.Duration) error

	mu         sync.Mutex
	version    string
	apiVersion string
	lists      listCache
}

// NewClient performs no I/O. A missing daemon is reported by Probe or by the
// first command as docker_unavailable.
func NewClient(o Options) *Client {
	socket := strings.TrimSpace(o.Socket)
	if socket == "" {
		socket = DefaultSocket
	}
	baseURL := strings.TrimRight(strings.TrimSpace(o.BaseURL), "/")
	if baseURL == "" {
		baseURL = "http://docker"
	}
	httpClient := o.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Transport: unixTransport(socket)}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Client{
		socket: socket, baseURL: baseURL, http: httpClient, now: o.Now,
		sleep: sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Socket is the endpoint this client was built for. It is reported to the UI,
// not used as an API input.
func (c *Client) Socket() string { return c.socket }

func unixTransport(socket string) *http.Transport {
	dialer := &net.Dialer{Timeout: probeTimeout}
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
	}
}

// Probe reads /version and records the API version. The result is cached: a
// daemon upgrade is picked up when the agent restarts, which is deliberate.
func (c *Client) Probe(ctx context.Context) (version, apiVersion string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.version != "" && c.apiVersion != "" {
		return c.version, c.apiVersion, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	resp, err := c.rawDo(probeCtx, http.MethodGet, c.baseURL+"/version", nil)
	if err != nil {
		return "", "", err
	}
	var body struct {
		Version    string `json:"Version"`
		APIVersion string `json:"ApiVersion"`
	}
	if err := decodeResponse(resp, &body); err != nil {
		return "", "", err
	}
	if body.Version == "" || body.APIVersion == "" {
		return "", "", Coded(protocol.CodeDockerUnavailable, "Docker daemon 没有返回版本信息")
	}
	if !validAPIVersion(body.APIVersion) {
		return "", "", Coded(protocol.CodeDockerUnavailable, "Docker daemon 返回了无效的 API 版本")
	}
	c.version, c.apiVersion = body.Version, body.APIVersion
	return c.version, c.apiVersion, nil
}

func validAPIVersion(version string) bool {
	if version == "" || len(version) > 16 || strings.Contains(version, "..") {
		return false
	}
	for _, r := range version {
		if r != '.' && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// apiVersionLocked returns the pinned version. The caller must hold c.mu.
func (c *Client) apiVersionLocked() string {
	return c.apiVersion
}

func (c *Client) rawDo(ctx context.Context, method, target string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, Coded(protocol.CodeDockerRequestInvalid, "无法构造 Docker 请求")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	return resp, nil
}

// do sends one versioned API request. notFound is the stable code the caller
// wants for an HTTP 404 (container vs image vs compose).
func (c *Client) do(ctx context.Context, method, apiPath string, query url.Values, body []byte, notFound string) (*http.Response, error) {
	return c.doKeepDetail(ctx, method, apiPath, query, body, notFound, false)
}

// doKeepDetail is do with a choice about the daemon's own message. Image pull
// opts in: the registry is the only source of "repository does not exist",
// "unauthorized" or "toomanyrequests", and every pull failure looks identical
// without it.
func (c *Client) doKeepDetail(ctx context.Context, method, apiPath string, query url.Values,
	body []byte, notFound string, keepDetail bool) (*http.Response, error) {
	return c.doWith(ctx, method, apiPath, query, body,
		func(string) string { return notFound }, keepDetail)
}

// doWith is doKeepDetail for an endpoint whose 404 code depends on the daemon's
// own message. /containers/create never 404s for a missing container: it 404s
// for a missing image or a missing network, and only the message tells which.
func (c *Client) doWith(ctx context.Context, method, apiPath string, query url.Values,
	body []byte, notFoundFor func(detail string) string, keepDetail bool) (*http.Response, error) {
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
	resp, err := c.rawDo(ctx, method, target, bodyReader(body))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 ||
		(resp.StatusCode == http.StatusNotModified && method != http.MethodGet) {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	detail := daemonMessage(raw)
	return nil, httpErrorFor(resp.StatusCode, notFoundFor(detail), detail, keepDetail)
}

func (c *Client) ensureVersion(ctx context.Context) error {
	if _, _, err := c.Probe(ctx); err != nil {
		return err
	}
	return nil
}

func bodyReader(body []byte) io.Reader {
	if body == nil {
		return nil
	}
	return strings.NewReader(string(body))
}

func decodeResponse(resp *http.Response, dst any) error {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return httpError(resp.StatusCode, "")
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes))
	if err := dec.Decode(dst); err != nil {
		return responseReadError(resp, err, "Docker daemon 返回了无法解析的数据")
	}
	return nil
}

func readCapped(resp *http.Response, limit int64) ([]byte, bool, error) {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, httpError(resp.StatusCode, "")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, false, responseReadError(resp, err, "读取 Docker 响应失败")
	}
	if int64(len(raw)) > limit {
		return raw[:limit], true, nil
	}
	return raw, false, nil
}

func httpError(status int, notFound string) error {
	return httpErrorDetail(status, notFound, "")
}

func httpErrorDetail(status int, notFound, detail string) error {
	return httpErrorFor(status, notFound, detail, false)
}

// httpErrorFor maps a daemon status onto a stable code. A 400/409 body is always
// appended because it explains a request that passed validation but is still
// impossible (port already in use, invalid mount). keepDetail appends the
// daemon message for every status; only image pull asks for that, because there
// the body is the registry's answer and not a host path.
func httpErrorFor(status int, notFound, detail string, keepDetail bool) error {
	// Docker answers 500 for a start-time port conflict, so the 400/409 rule
	// below would drop the one sentence that explains it. Recognize the
	// collision phrases and map them to the conflict code the panel shows as a
	// 409, with the daemon's own message kept.
	if status >= 500 && detail != "" && dockerConflictDetail(detail) {
		return Coded(protocol.CodeDockerConflict, "Docker 操作失败："+detail)
	}
	message := func(fallback string) string {
		if detail == "" {
			return fallback
		}
		if !keepDetail && status != http.StatusBadRequest && status != http.StatusConflict {
			return fallback
		}
		return fallback + "：" + detail
	}
	switch {
	case status == http.StatusNotFound && notFound != "":
		return Coded(notFound, message("Docker 对象不存在"))
	case status == http.StatusNotFound:
		return Coded(protocol.CodeDockerContainerNotFound, message("Docker 对象不存在"))
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return Coded(protocol.CodeDockerNotAllowed, message("没有访问 Docker daemon 的权限"))
	case status == http.StatusConflict:
		return Coded(protocol.CodeDockerConflict, message("Docker 对象当前状态不允许该操作"))
	case status == http.StatusBadRequest:
		return Coded(protocol.CodeDockerRequestInvalid, message("Docker daemon 拒绝了请求"))
	case status == http.StatusNotImplemented:
		return Coded(protocol.CodeDockerUnsupported, message("Docker daemon 不支持该操作"))
	case status == http.StatusServiceUnavailable:
		return Coded(protocol.CodeDockerUnavailable, message("Docker daemon 暂不可用"))
	default:
		return Coded(protocol.CodeDockerError, message("Docker 操作失败"))
	}
}

// dockerConflictDetail reports whether a daemon message means "the resource
// this call needs is already in use". The phrases are Docker's own; a start
// that collides on a host port fails with "port is already allocated" and a
// 500 status, which is not otherwise a conflict.
func dockerConflictDetail(detail string) bool {
	lower := strings.ToLower(detail)
	for _, phrase := range []string{
		"port is already allocated",
		"port is already in use",
		"address already in use",
		"is already in use by container",
		"driver failed programming external connectivity",
	} {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

func daemonMessage(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var body struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &body) == nil && strings.TrimSpace(body.Message) != "" {
		return cleanDaemonMessage(body.Message)
	}
	return cleanDaemonMessage(string(raw))
}

func cleanDaemonMessage(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 500 {
		message = message[:500] + "…"
	}
	return message
}

func responseReadError(resp *http.Response, err error, fallback string) error {
	reqCtx := context.Background()
	if resp.Request != nil {
		reqCtx = resp.Request.Context()
	}
	if errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
		return Coded(protocol.CodeDockerTimeout, "Docker 操作超时")
	}
	return Coded(protocol.CodeDockerError, fallback)
}

func transportError(ctx context.Context, err error) error {
	// A cancelled request is not an unavailable daemon: the pull manager has to
	// tell "the operator stopped it" apart from "the socket broke".
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("Docker 请求已取消：%w", context.Canceled)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) ||
		errors.Is(err, context.DeadlineExceeded) {
		return Coded(protocol.CodeDockerTimeout, "Docker 操作超时")
	}
	return Coded(protocol.CodeDockerUnavailable, "Docker daemon 不可用，请检查 socket 和权限")
}
