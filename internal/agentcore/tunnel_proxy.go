package agentcore

// The tunnel proxy: one tunnel.REQUEST becomes one loopback HTTP call against
// this agent's own API. The panel already authenticated the user and minted any
// approval token, so this side preserves method, path, query, headers and the
// approval header verbatim and adds only what the API itself requires: the
// local-admin bearer token. It makes no authorization decision.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"

	"saopanel/internal/tunnel"
)

// tunnelAPIPathOK keeps a REQUEST inside the versioned API. The panel validates
// the same shape before it sends; repeating it here means a compromised panel
// cannot make the tunnel reach a non-API route on the loopback listener.
func tunnelAPIPathOK(path string) bool {
	if !strings.HasPrefix(path, tunnelAPIPrefix) {
		return false
	}
	return !strings.Contains(path, "..") && !strings.ContainsAny(path, "?#\\")
}

// proxyStream serves one admitted stream end to end.
func (c *TunnelClient) proxyStream(st *tunnelStream) {
	defer st.bodyR.Close()
	token, err := c.apiToken()
	if err != nil {
		st.fail("api_token_unavailable", "agent api token is unavailable")
		return
	}
	req, err := c.tunnelRequest(st, token)
	if err != nil {
		st.fail("request_invalid", err.Error())
		return
	}
	resp, err := c.http.Do(req)
	if err != nil {
		st.fail(tunnelFailureCode(st.ctx, err), tunnelErrorMessage(err))
		return
	}
	defer resp.Body.Close()

	bodyLen := tunnelResponseBodyLen(resp)
	if st.max > 0 && bodyLen > st.max {
		st.fail("body_too_large", "agent response exceeds the tunnel stream limit")
		return
	}
	if !st.response(resp.StatusCode, tunnelHeadersFromHTTP(resp.Header), bodyLen) {
		return
	}
	if err := st.copyResponse(resp.Body); err != nil {
		st.failStream(err)
		return
	}
	st.endResponse()
}

// tunnelRequest rebuilds the panel's request against the loopback base. BodyLen
// zero means no body; a streaming body keeps ContentLength unknown so net/http
// chunks it instead of buffering.
func (c *TunnelClient) tunnelRequest(st *tunnelStream, token string) (*http.Request, error) {
	meta := st.meta
	target := c.base + meta.Path
	if meta.Query != "" {
		target += "?" + meta.Query
	}
	var body io.Reader
	if meta.BodyLen != 0 {
		body = st.bodyR
	}
	req, err := http.NewRequestWithContext(st.ctx, meta.Method, target, body)
	if err != nil {
		return nil, err
	}
	if meta.BodyLen >= 0 {
		req.ContentLength = meta.BodyLen
	}
	for _, h := range meta.Headers {
		for _, v := range h.Values {
			req.Header.Add(h.Name, v)
		}
	}
	stripHopHeaders(req.Header)
	// The length and the credential are decided here, not by the panel.
	req.Header.Del("Content-Length")
	req.Header.Set("Authorization", "Bearer "+token)
	return req, nil
}

// tunnelResponseBodyLen reports what the response side will actually send.
// HEAD, 204 and 304 carry no body even when the origin declares a length, and
// the RESPONSE frame's BodyLen must match the BODY bytes that follow.
func tunnelResponseBodyLen(resp *http.Response) int64 {
	if resp.Request != nil && resp.Request.Method == http.MethodHead {
		return 0
	}
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusNotModified:
		return 0
	}
	if resp.ContentLength >= 0 {
		return resp.ContentLength
	}
	return tunnel.UnknownBodyLen
}

// tunnelHeadersFromHTTP converts a response header map into the ordered
// name/values shape the frame metadata uses, preserving repeated values.
func tunnelHeadersFromHTTP(h http.Header) []tunnel.Header {
	names := make([]string, 0, len(h))
	for name := range h {
		if tunnelHopHeader(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]tunnel.Header, 0, len(names))
	for _, name := range names {
		values := append([]string(nil), h[name]...)
		out = append(out, tunnel.Header{Name: name, Values: values})
	}
	return out
}

// stripHopHeaders removes the connection-scoped headers RFC 9110 says a proxy
// must not forward. Everything else is preserved byte for byte.
func stripHopHeaders(h http.Header) {
	for name := range h {
		if tunnelHopHeader(name) || strings.EqualFold(name, "Content-Length") {
			delete(h, name)
		}
	}
}

// tunnelHopHeader is the fixed hop-by-hop set plus the Proxy-* family.
func tunnelHopHeader(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "proxy-connection", "keep-alive", "proxy-authenticate",
		"proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	}
	return false
}

// tunnelFailureCode names the failure the panel sees. Timeouts keep their own
// codes so the panel can retry a slow node differently from a broken one.
func tunnelFailureCode(ctx context.Context, err error) string {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errTunnelIdleTimeout):
		return "idle_timeout"
	case errors.Is(cause, errTunnelTotalTimeout):
		return "total_timeout"
	case errors.Is(cause, errTunnelPeerCanceled), errors.Is(cause, errTunnelAborted):
		return "canceled"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "upstream_timeout"
	}
	return "upstream_unavailable"
}

// tunnelErrorMessage summarizes an I/O error for the ERROR frame. It never
// includes headers, so the local-admin token cannot leak into diagnostics.
func tunnelErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "agent api call canceled"
	}
	return fmt.Sprintf("agent api call failed: %v", err)
}
