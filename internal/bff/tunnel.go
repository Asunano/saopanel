package bff

// P8-3 data plane: a node with a live /agent/tunnel connection is called over
// that multiplexed WebSocket. A node that has never used the tunnel and is
// still api_transport=loopback keeps the loopback HTTP transport; a node whose
// transport is tunnel/mtls (or that has established a tunnel at least once)
// answers 503 when its tunnel is down, because its persisted api_addr is its
// own 127.0.0.1 and would resolve inside the panel container. Both paths live
// behind the same Transport interface, so no caller in internal/api changes
// when the wire does.
//
// This side owns the encoding of a ProxyRequest into tunnel.REQUEST metadata and
// the decoding of RESPONSE/BODY/END back into the Response the BFF has always
// returned. It never validates an address: the NodeID selects the tunnel, and the
// tunnel's target is fixed by the authenticated connection. Approval headers are
// minted exactly as the loopback path mints them. The tunnel request carries no
// Authorization: the agent's proxy replaces it with its own local-admin token,
// so a panel-only host needs no local agent token to use a tunnel.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"saopanel/internal/tunnel"
)

// TunnelHub is the panel's live-tunnel registry, narrowed to what the transport
// needs. nodehub.TunnelHub implements it behind a small adapter at the
// composition root, so this package does not import the control plane.
type TunnelHub interface {
	// TunnelLive reports whether nodeID has a live tunnel connection.
	TunnelLive(nodeID string) bool
	// TunnelRequired reports whether nodeID must be reached over the tunnel:
	// it has established one at least once, or its durable api_transport is
	// tunnel/mtls. Such a node must never fall back to loopback.
	TunnelRequired(nodeID string) bool
	// OpenTunnel opens one stream on that connection.
	OpenTunnel(ctx context.Context, nodeID string, meta tunnel.RequestMeta) (TunnelStream, error)
}

// TunnelStream is one open exchange. StartBody streams the request body (nil
// sends only END), AwaitResponse waits for the RESPONSE metadata, and Body
// returns the response body whose Close retires the stream.
type TunnelStream interface {
	StartBody(body io.Reader)
	AwaitResponse() (tunnel.ResponseMeta, error)
	Body() io.ReadCloser
	Close()
}

// TunnelTransport is the tunnel data plane with the loopback transport as its
// fallback for nodes that are still loopback-only. A node that requires the
// tunnel never reaches the fallback.
type TunnelTransport struct {
	creds    *credentials
	logger   *slog.Logger
	hub      TunnelHub
	fallback Transport
}

// newTunnelTransport builds the transport around the client's credential state,
// so SetSigner and SetReadOnly keep reaching whichever path performs the call.
func newTunnelTransport(creds *credentials, logger *slog.Logger, hub TunnelHub, fallback Transport) *TunnelTransport {
	if logger == nil {
		logger = slog.Default()
	}
	return &TunnelTransport{creds: creds, logger: logger, hub: hub, fallback: fallback}
}

// UseTunnel installs the tunnel transport. The loopback transport stays behind
// it as the fallback for nodes that never left loopback, so a panel whose nodes
// never open a tunnel keeps the single-host behaviour byte for byte. A nil hub
// is ignored rather than replacing a working data plane with a broken one.
func (c *Client) UseTunnel(hub TunnelHub) {
	if hub == nil {
		return
	}
	loopback := newLoopbackTransport(c.creds, c.log)
	c.installTransport(newTunnelTransport(c.creds, c.log, hub, loopback))
}

// tunnelFor reports whether this call must use the tunnel. A false answer is
// either the untouched loopback path or a refusal, decided by fallbackAllowed.
// A true answer never falls back, because a loopback address on a remote node
// would reach the wrong machine.
func (t *TunnelTransport) tunnelFor(nodeID string) bool {
	return t.hub != nil && t.hub.TunnelLive(nodeID)
}

// fallbackAllowed reports whether a node without a live tunnel may use the
// loopback transport. Only a node whose api_transport is still loopback and
// which has never established a tunnel qualifies: a tunnel/mtls node, or any
// node that has connected a tunnel before, must answer 503 instead. Otherwise
// its persisted api_addr (the node's own 127.0.0.1:7443) would be resolved
// inside the panel container and could reach the panel's own agent.
func (t *TunnelTransport) fallbackAllowed(nodeID string) bool {
	return t.hub == nil || !t.hub.TunnelRequired(nodeID)
}

// refuseFallback is the error a tunnel-required node gets when its tunnel is
// down. It is a transport fault (503), never a loopback retry.
func (t *TunnelTransport) refuseFallback(nodeID string) error {
	t.logger.Debug("agent tunnel required but not live; refusing loopback", "node", nodeID)
	return fmt.Errorf("%w: node %s requires the tunnel and has no live connection", ErrAgentAPIUnavailable, nodeID)
}

// Do proxies one agent API call over the tunnel and returns the agent's answer.
// A 4xx/5xx status is a normal Response; only transport faults are errors.
func (t *TunnelTransport) Do(ctx context.Context, nodeID, addr string, pr ProxyRequest) (Response, error) {
	nodeID = strings.TrimSpace(nodeID)
	if !t.tunnelFor(nodeID) {
		if !t.fallbackAllowed(nodeID) {
			return Response{}, t.refuseFallback(nodeID)
		}
		return t.fallback.Do(ctx, nodeID, addr, pr)
	}
	callCtx, cancel := requestContext(ctx, pr.Timeout)
	defer cancel()

	st, respMeta, err := t.open(callCtx, nodeID, pr)
	if err != nil {
		return Response{}, err
	}
	defer st.Close()
	if respMeta.BodyLen > MaxResponseBytes {
		return Response{}, fmt.Errorf("%w: declared %d bytes", ErrResponseTooLarge, respMeta.BodyLen)
	}

	body, err := readTunnelBody(st.Body())
	if err != nil {
		return Response{}, err
	}
	t.logger.Debug("agent tunnel response", "node", nodeID, "status", respMeta.Status)
	return Response{
		Status:      respMeta.Status,
		Body:        body,
		ETag:        tunnelHeaderGet(respMeta.Headers, "ETag"),
		ContentType: tunnelHeaderGet(respMeta.Headers, "Content-Type"),
		RetryAfter:  tunnelHeaderGet(respMeta.Headers, "Retry-After"),
	}, nil
}

// Stream opens one long-lived tunnel call and returns the response with its body
// unread. Its budget is the caller's context, as on the loopback path: an SSE
// tail lives as long as the browser connection does.
func (t *TunnelTransport) Stream(ctx context.Context, nodeID, addr string, pr ProxyRequest) (*http.Response, error) {
	nodeID = strings.TrimSpace(nodeID)
	if !t.tunnelFor(nodeID) {
		if !t.fallbackAllowed(nodeID) {
			return nil, t.refuseFallback(nodeID)
		}
		return t.fallback.Stream(ctx, nodeID, addr, pr)
	}
	st, respMeta, err := t.open(ctx, nodeID, pr)
	if err != nil {
		return nil, err
	}
	resp := &http.Response{
		StatusCode:    respMeta.Status,
		Status:        fmt.Sprintf("%d %s", respMeta.Status, http.StatusText(respMeta.Status)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        tunnelResponseHeader(respMeta.Headers),
		Body:          st.Body(),
		ContentLength: respMeta.BodyLen,
	}
	t.logger.Debug("agent tunnel stream opened", "node", nodeID, "status", respMeta.Status)
	return resp, nil
}

// open builds the REQUEST metadata, opens the stream and waits for its
// RESPONSE. Every failure is mapped to the transport's error classes.
func (t *TunnelTransport) open(ctx context.Context, nodeID string, pr ProxyRequest) (TunnelStream, tunnel.ResponseMeta, error) {
	method, agentPath, err := proxyCallTarget(t.creds, nodeID, pr)
	if err != nil {
		return nil, tunnel.ResponseMeta{}, err
	}
	meta, body, err := t.requestMeta(ctx, method, agentPath, pr)
	if err != nil {
		return nil, tunnel.ResponseMeta{}, err
	}
	st, err := t.hub.OpenTunnel(ctx, nodeID, meta)
	if err != nil {
		return nil, tunnel.ResponseMeta{}, classifyTunnelError(err)
	}
	st.StartBody(body)
	respMeta, err := st.AwaitResponse()
	if err != nil {
		st.Close()
		return nil, tunnel.ResponseMeta{}, classifyTunnelError(err)
	}
	return st, respMeta, nil
}

// requestMeta encodes the call. The body reader is streamed, never buffered; its
// declared length is exact for BodyBytes and unknown for a live reader.
//
// No Authorization header is sent: the agent's tunnel proxy replaces it with
// its own local-admin token, so the panel's token file is never read for a
// tunnel call and a panel-only host needs no local agent credential. Read-only
// enforcement still happens in proxyCallTarget, before this point. The approval
// header is the panel's own signature and is minted exactly as on loopback.
func (t *TunnelTransport) requestMeta(ctx context.Context, method, agentPath string, pr ProxyRequest) (
	tunnel.RequestMeta, io.Reader, error) {
	headers := t.forwardHeaders(ctx, pr)
	approval, err := t.approvalToken(method, agentPath, pr)
	if err != nil {
		return tunnel.RequestMeta{}, nil, err
	}
	if approval != "" {
		headers = append(headers, tunnel.Header{Name: "X-Approval-Token", Values: []string{approval}})
	}
	body, bodyLen := tunnelBody(pr)
	meta := tunnel.RequestMeta{
		Method:  method,
		Path:    agentPath,
		Query:   strings.TrimPrefix(strings.TrimSpace(pr.RawQuery), "?"),
		Headers: headers,
		BodyLen: bodyLen,
	}
	if pr.Timeout > 0 {
		// The tunnel's default stream idle window is 2 minutes, shorter than a
		// long export, restore or save. A call that carries its own budget tells
		// both ends to wait for that budget plus one margin.
		meta.IdleTimeoutMS = tunnelIdleOverride(pr.Timeout).Milliseconds()
	}
	return meta, body, nil
}

// tunnelIdleMargin is the slack a per-call idle window keeps over the call's
// own budget, so the stream outlives the daemon call it waits for.
const tunnelIdleMargin = 30 * time.Second

// tunnelIdleOverride is the per-stream idle window a call with its own budget
// asks for. It is capped at the protocol ceiling, which is also the total
// budget of one stream, so the agent never rejects the REQUEST metadata.
func tunnelIdleOverride(budget time.Duration) time.Duration {
	if idle := budget + tunnelIdleMargin; idle < tunnel.MaxIdleTimeout {
		return idle
	}
	return tunnel.MaxIdleTimeout
}

// forwardHeaders copies the same allow-list the loopback transport copies, plus
// the panel's correlation id. The browser's own X-Approval-Token never travels:
// only the token this side mints does.
func (t *TunnelTransport) forwardHeaders(ctx context.Context, pr ProxyRequest) []tunnel.Header {
	rid := proxyRequestID(ctx, pr)
	out := make([]tunnel.Header, 0, len(proxyForwardHeader)+1)
	out = append(out, tunnel.Header{Name: "X-Request-Id", Values: []string{rid}})
	for _, name := range proxyForwardHeader {
		if strings.EqualFold(name, "X-Request-Id") || strings.EqualFold(name, "X-Approval-Token") {
			continue
		}
		if v := pr.Header.Values(name); len(v) > 0 {
			out = append(out, tunnel.Header{Name: http.CanonicalHeaderKey(name), Values: append([]string(nil), v...)})
		}
	}
	return out
}

// approvalToken mints the approval header for this call. The signing target is
// the same method and request URI the loopback path signs, so an agent validates
// the token identically whichever transport carried it. No approval means no
// header at all.
func (t *TunnelTransport) approvalToken(method, agentPath string, pr ProxyRequest) (string, error) {
	if pr.Approval == nil {
		return "", nil
	}
	u := &url.URL{Path: agentPath, RawQuery: strings.TrimPrefix(strings.TrimSpace(pr.RawQuery), "?")}
	req := &http.Request{Method: method, URL: u, Header: http.Header{}}
	if err := t.creds.signApproval(req, pr.Approval, pr.BodyBytes); err != nil {
		return "", err
	}
	return req.Header.Get("X-Approval-Token"), nil
}

// tunnelBody returns the outbound reader and the length to declare. A nil reader
// is no body (0); a live reader streams and declares UnknownBodyLen.
func tunnelBody(pr ProxyRequest) (io.Reader, int64) {
	if pr.BodyBytes != nil {
		return bytes.NewReader(pr.BodyBytes), int64(len(pr.BodyBytes))
	}
	if pr.Body == nil || pr.Body == http.NoBody {
		return nil, 0
	}
	return pr.Body, tunnel.UnknownBodyLen
}

// readTunnelBody reads one response body up to the transport bound. It reads one
// byte past the limit so exactly-at-limit passes and a larger body is rejected
// before it is fully buffered.
func readTunnelBody(body io.Reader) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(body, MaxResponseBytes+1))
	if err != nil {
		return nil, classifyTunnelError(err)
	}
	if len(out) > MaxResponseBytes {
		return nil, fmt.Errorf("%w: limit %d bytes", ErrResponseTooLarge, MaxResponseBytes)
	}
	return out, nil
}

// tunnelHeaderGet returns the first value of name.
func tunnelHeaderGet(headers []tunnel.Header, name string) string {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) && len(h.Values) > 0 {
			return h.Values[0]
		}
	}
	return ""
}

// tunnelResponseHeader converts the ordered frame headers back into net/http's
// shape. Content-Length is a field on http.Response, not a header, exactly as
// net/http presents a loopback response.
func tunnelResponseHeader(headers []tunnel.Header) http.Header {
	out := make(http.Header, len(headers))
	for _, h := range headers {
		if strings.EqualFold(h.Name, "Content-Length") {
			continue
		}
		for _, v := range h.Values {
			out.Add(h.Name, v)
		}
	}
	return out
}

// classifyTunnelError maps a stream failure onto the transport's own classes.
// A protocol ERROR code keeps its meaning: oversize and timeout must not look
// like a dead node.
func classifyTunnelError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %v", ErrUpstreamTimeout, err)
	}
	var coded interface{ TunnelCode() string }
	if errors.As(err, &coded) {
		switch coded.TunnelCode() {
		case "body_too_large":
			return fmt.Errorf("%w: %v", ErrResponseTooLarge, err)
		case "idle_timeout", "total_timeout", "upstream_timeout":
			return fmt.Errorf("%w: %v", ErrUpstreamTimeout, err)
		}
	}
	return fmt.Errorf("%w: %v", ErrAgentAPIUnavailable, err)
}
