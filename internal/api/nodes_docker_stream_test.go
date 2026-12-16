package api

// BFF policy tests for the container log follow. The route is the one Docker
// response the panel must not buffer: these tests pin the administrator,
// enabled and allowlist gates and prove the body crosses unread.

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

// dockerStreamBFF answers the allowlist inspect through Do and the follow
// through Stream: production resolves a name the same way, so a denied id must
// be inspectable while its stream is never opened.
type dockerStreamBFF struct {
	streamBFF
	inspect bff.Response
	doCalls int
}

func (f *dockerStreamBFF) Do(context.Context, string, bff.ProxyRequest) (bff.Response, error) {
	f.doCalls++
	return f.inspect, nil
}

func TestAgentDockerLogStreamProxiesUnbuffered(t *testing.T) {
	const body = "event: log\ndata: {\"stream\":\"stdout\",\"line\":\"hello\"}\n\n"
	client := &dockerStreamBFF{streamBFF: streamBFF{resp: sseResponse(http.StatusOK, body)}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}, client)

	rec := doDockerRole(t, h, "admin", http.MethodGet,
		"/api/v1/containers/web/logs/stream?tail=0&timestamps=1&follow=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.doCalls != 0 {
		t.Fatalf("stream calls = %d, buffered calls = %d", client.calls, client.doCalls)
	}
	if client.req.Path != "/v1/containers/web/logs/stream" {
		t.Fatalf("agent path = %q", client.req.Path)
	}
	if client.req.RawQuery != "tail=0&timestamps=1&follow=1" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("content-type = %q", got)
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentDockerLogStreamPolicyDenied(t *testing.T) {
	client := &dockerStreamBFF{
		streamBFF: streamBFF{resp: sseResponse(http.StatusOK, "event: end\n\n")},
		inspect: bff.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"secret"}}`)},
	}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}, client)

	rec := doDockerRole(t, h, "admin", http.MethodGet,
		"/api/v1/containers/abc123/logs/stream?tail=10", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if code := dockerErrorCode(t, rec); code != protocol.CodeDockerNotAllowed {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("denied container opened %d stream(s)", client.calls)
	}
}

func TestAgentDockerLogStreamRequiresAdminAndEnabled(t *testing.T) {
	for _, role := range []string{"viewer", "operator"} {
		client := &dockerStreamBFF{streamBFF: streamBFF{resp: sseResponse(http.StatusOK, "")}}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
		rec := doDockerRole(t, h, role, http.MethodGet, "/api/v1/containers/web/logs/stream", "")
		if rec.Code != http.StatusForbidden || client.calls != 0 {
			t.Fatalf("%s: status=%d calls=%d", role, rec.Code, client.calls)
		}
	}
	client := &dockerStreamBFF{streamBFF: streamBFF{resp: sseResponse(http.StatusOK, "")}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client)
	rec := doDockerRole(t, h, "admin", http.MethodGet, "/api/v1/containers/web/logs/stream", "")
	if rec.Code != http.StatusServiceUnavailable || client.calls != 0 {
		t.Fatalf("disabled: status=%d calls=%d", rec.Code, client.calls)
	}
	if code := dockerErrorCode(t, rec); code != protocol.CodeDockerDisabled {
		t.Fatalf("disabled code = %q", code)
	}
}

// TestAgentDockerLogStreamNotCappedAtWriteBound sends more than the 4 MiB
// small-write bound through the stream: the panel must copy it, not reject it.
func TestAgentDockerLogStreamNotCappedAtWriteBound(t *testing.T) {
	large := strings.NewReader(strings.Repeat("x", agentWriteBodyMax+1024))
	client := &dockerStreamBFF{streamBFF: streamBFF{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type":      {"text/event-stream; charset=utf-8"},
			"Cache-Control":     {"no-cache"},
			"X-Accel-Buffering": {"no"},
		},
		Body: io.NopCloser(large),
	}}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}, client)
	rec := doDockerRole(t, h, "admin", http.MethodGet,
		"/api/v1/containers/web/logs/stream?follow=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != agentWriteBodyMax+1024 || client.calls != 1 {
		t.Fatalf("bytes=%d calls=%d", rec.Body.Len(), client.calls)
	}
}

func TestAgentDockerLogStreamNodeShape(t *testing.T) {
	client := &dockerStreamBFF{streamBFF: streamBFF{resp: sseResponse(http.StatusOK, "event: end\n\n")}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: true, AllowAll: true}, client)
	rec := doDockerRole(t, h, "admin", http.MethodGet,
		"/api/nodes/n1/v1/containers/web/logs/stream?tail=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.req.Path != "/v1/containers/web/logs/stream" || client.req.NodeID != "n1" {
		t.Fatalf("request = %s node=%s", client.req.Path, client.req.NodeID)
	}
}
