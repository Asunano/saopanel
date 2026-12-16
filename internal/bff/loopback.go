package bff

// LoopbackTransport is the panel's single-host data plane: plain HTTP to an
// agent API bound to a loopback address, with the call's own budget, the 4 MiB
// response bound and the panel's credentials applied exactly as they were
// before the transport split. It is what New installs; P8-3 replaces it with a
// tunnel transport without changing a caller.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// LoopbackTransport calls one node agent over loopback HTTP. It is safe for
// concurrent use: the token file is read per request, so rotation needs no
// restart, and the address is validated per call, so a caller cannot smuggle a
// remote target in.
type LoopbackTransport struct {
	// creds is the panel-side credential state, shared with the Client.
	creds *credentials
	// logger records per-call detail at Debug: a refused or slow node is
	// expected traffic, not a panel error.
	logger *slog.Logger
	// http has no Timeout on purpose: the budget belongs to the call, not to
	// the client, so a 5s read and a 15min Redis backup share one client. Do
	// applies ProxyRequest.Timeout as a context deadline per request.
	http *http.Client
	// stream has no Timeout on purpose either: an SSE tail lives as long as
	// the browser connection, and only the caller's context may end it.
	stream *http.Client
}

func newLoopbackTransport(creds *credentials, logger *slog.Logger) *LoopbackTransport {
	if logger == nil {
		logger = slog.Default()
	}
	return &LoopbackTransport{
		creds:  creds,
		logger: logger,
		http:   &http.Client{},
		stream: &http.Client{},
	}
}

// Do proxies one agent API call and returns the agent's answer verbatim. A 304
// and a 4xx/5xx status are normal Responses; only transport faults are errors.
// The budget is pr.Timeout (zero means DefaultTimeout) for this call only.
func (t *LoopbackTransport) Do(ctx context.Context, nodeID, addr string, pr ProxyRequest) (Response, error) {
	ctx, cancel := requestContext(ctx, pr.Timeout)
	defer cancel()

	req, base, rid, err := t.proxyRequest(ctx, nodeID, addr, pr)
	if err != nil {
		return Response{}, err
	}

	resp, err := t.http.Do(req)
	if err != nil {
		t.logger.Debug("agent api request failed", "addr", base, "request_id", rid, "err", err)
		return Response{}, classifyTransportError(err)
	}
	defer resp.Body.Close()

	body, err := readLimitedBody(resp.Body)
	if err != nil {
		t.logger.Debug("agent api body read failed", "addr", base, "request_id", rid, "err", err)
		return Response{}, classifyTransportError(err)
	}
	if len(body) > MaxResponseBytes {
		t.logger.Warn("agent api response too large", "addr", base, "request_id", rid, "limit", MaxResponseBytes)
		return Response{}, fmt.Errorf("%w: limit %d bytes", ErrResponseTooLarge, MaxResponseBytes)
	}

	t.logger.Debug("agent api response", "addr", base, "request_id", rid, "status", resp.StatusCode)
	return Response{
		Status:      resp.StatusCode,
		Body:        body,
		ETag:        resp.Header.Get("ETag"),
		ContentType: resp.Header.Get("Content-Type"),
		RetryAfter:  resp.Header.Get("Retry-After"),
	}, nil
}

// Stream proxies one long-lived agent request and returns the response with its
// body unread: the caller copies and closes it. It has Do's target/header
// contract but no whole-request deadline, because a log tail lives as long as
// the caller's context does. A transport failure is ErrAgentAPIUnavailable.
func (t *LoopbackTransport) Stream(ctx context.Context, nodeID, addr string, pr ProxyRequest) (*http.Response, error) {
	req, base, rid, err := t.proxyRequest(ctx, nodeID, addr, pr)
	if err != nil {
		return nil, err
	}
	resp, err := t.stream.Do(req)
	if err != nil {
		t.logger.Debug("agent api stream failed", "addr", base, "request_id", rid, "err", err)
		return nil, classifyTransportError(err)
	}
	t.logger.Debug("agent api stream opened", "addr", base, "request_id", rid, "status", resp.StatusCode)
	return resp, nil
}

// proxyRequest validates the target, loads the credential and builds the
// outbound request, returning the base address and request id for logs. The
// context already carries the call's deadline (requestContext, applied by Do):
// this function never shortens or extends it.
func (t *LoopbackTransport) proxyRequest(ctx context.Context, nodeID, addr string, pr ProxyRequest) (
	*http.Request, string, string, error) {
	return buildAgentCall(ctx, t.creds, nodeID, addr, pr, APITransportLoopback)
}

// outboundRequest builds the request for one validated call. It parses the
// origin rather than concatenating, so url.URL escapes the path once and an
// encoded wildcard cannot become a traversal the agent decodes; the whitelisted
// headers are copied and the credential set here, so no caller-supplied header
// can replace them.
func outboundRequest(ctx context.Context, base, method, agentPath, credential string, pr ProxyRequest) (
	*http.Request, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, fmt.Errorf("%w: build target: %v", ErrAgentAPIUnavailable, err)
	}
	u.Path = agentPath
	u.RawQuery = strings.TrimPrefix(strings.TrimSpace(pr.RawQuery), "?")
	req, err := http.NewRequestWithContext(ctx, method, u.String(), pr.outboundBody())
	if err != nil {
		// validateAddr and validateProxyPath already rejected every shape that
		// reaches here; treat construction failure as an unusable target
		// rather than a 500.
		return nil, fmt.Errorf("%w: build request: %v", ErrAgentAPIUnavailable, err)
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	for _, name := range proxyForwardHeader {
		if v := pr.Header.Values(name); len(v) > 0 {
			req.Header[http.CanonicalHeaderKey(name)] = append([]string(nil), v...)
		}
	}
	return req, nil
}

// requestContext turns the call's budget into the request's deadline. Zero
// means DefaultTimeout; a deadline the caller already set wins when it is
// nearer, so a long agent budget cannot outlive the browser request behind it.
// The returned CancelFunc is a no-op when the parent's deadline already fits,
// which is also why a per-call budget needs no second timer.
func requestContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// outboundBody is the body the agent receives: BodyBytes wins over Body so a
// signed approval and the bytes on the wire are the same bytes.
func (pr ProxyRequest) outboundBody() io.Reader {
	if pr.BodyBytes != nil {
		return bytes.NewReader(pr.BodyBytes)
	}
	return pr.Body
}

// proxyForwardHeader is the complete set of browser headers an agent call may
// carry. It is positive, not a denylist: Cookie, Origin, Referer and the
// X-Forwarded-* family are never consulted, so they cannot sneak in.
var proxyForwardHeader = []string{
	"If-None-Match", "If-Modified-Since", "Range", "X-Request-Id", "Accept",
	"Content-Type", "If-Match", "X-Approval-Token", "Idempotency-Key",
}

// proxyRequestID prefers the panel's correlation id, then the browser's, then
// a fresh one, so every agent call carries exactly one.
func proxyRequestID(ctx context.Context, pr ProxyRequest) string {
	if rid := requestIDFrom(ctx); rid != "" {
		return rid
	}
	if rid := strings.TrimSpace(pr.Header.Get("X-Request-Id")); rid != "" {
		return rid
	}
	return newRequestID()
}

// readLimitedBody reads one byte past the bound so exactly-at-limit passes and
// a larger body is rejected before it is fully buffered.
func readLimitedBody(body io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(body, MaxResponseBytes+1))
}

// classifyTransportError separates "could not reach it" (503) from "too slow"
// (504); everything that is not a timeout is an availability problem.
func classifyTransportError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %v", ErrUpstreamTimeout, err)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return fmt.Errorf("%w: %v", ErrUpstreamTimeout, err)
	}
	return fmt.Errorf("%w: %v", ErrAgentAPIUnavailable, err)
}
