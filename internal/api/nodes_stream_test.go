package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

// streamBFF is the streaming double. Its buffered half is never reached: the
// panel must not fall back to a 5s JSON read for a stream.
type streamBFF struct {
	resp *http.Response
	err  error

	calls int
	addr  string
	req   bff.ProxyRequest
}

func (f *streamBFF) Inventory(context.Context, string, string, string, string) (bff.Response, error) {
	return bff.Response{}, errNotImplemented
}

func (f *streamBFF) Do(context.Context, string, bff.ProxyRequest) (bff.Response, error) {
	return bff.Response{}, errNotImplemented
}

func (f *streamBFF) Stream(_ context.Context, addr string, pr bff.ProxyRequest) (*http.Response, error) {
	f.calls++
	f.addr = addr
	f.req = pr
	return f.resp, f.err
}

// sseResponse is an agent answer with the headers a real stream carries, plus
// the two the panel must never forward.
func sseResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header: http.Header{
			"Content-Type":      {"text/event-stream; charset=utf-8"},
			"Cache-Control":     {"no-cache"},
			"X-Accel-Buffering": {"no"},
			"Set-Cookie":        {"agent_session=secret"},
			"Location":          {"/elsewhere"},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestAgentLogStreamProxies(t *testing.T) {
	const frame = "id: 14\nevent: lines\ndata: {\"offset\":14,\"lines\":[\"one\"]}\n\n"
	client := &streamBFF{resp: sseResponse(http.StatusOK, frame)}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/logs/tail/stream?source=site%3Asite.log&offset=0",
		map[string]string{"Accept": "text/event-stream", "Cookie": "saopanel_session=secret"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.addr != "http://127.0.0.1:7443" {
		t.Fatalf("bff calls = %d addr = %q", client.calls, client.addr)
	}
	if client.req.Method != http.MethodGet || client.req.Path != "/v1/logs/tail/stream" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.RawQuery != "source=site%3Asite.log&offset=0" {
		t.Fatalf("raw query = %q", client.req.RawQuery)
	}
	if got := client.req.Header.Get("Accept"); got != "text/event-stream" {
		t.Fatalf("accept = %q", got)
	}
	if got := client.req.Header.Get("Cookie"); got != "" {
		t.Fatalf("panel cookie forwarded to the agent: %q", got)
	}
	for name, want := range map[string]string{
		"Content-Type":      "text/event-stream; charset=utf-8",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Set-Cookie", "Location"} {
		if v := rec.Header().Get(name); v != "" {
			t.Fatalf("%s leaked from the agent: %q", name, v)
		}
	}
	if rec.Body.String() != frame {
		t.Fatalf("body = %q, want %q", rec.Body.String(), frame)
	}
}

func TestAgentLogStreamAgent401IsUnavailable(t *testing.T) {
	client := &streamBFF{resp: sseResponse(http.StatusUnauthorized, "")}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/logs/tail/stream?source=site%3Asite.log", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}

func TestAgentLogStreamNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &streamBFF{}
	h := newInventoryHandler(nodes, client)

	rec := doProxy(t, h, http.MethodGet, "/api/v1/logs/tail/stream?source=site%3Asite.log", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

func TestAgentLogStreamUnknownNode(t *testing.T) {
	client := &streamBFF{}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doProxy(t, h, http.MethodGet, "/api/nodes/missing/v1/logs/tail/stream", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_not_found" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

// TestAgentLogStreamEndToEnd wires the real BFF client to an agent double: the
// panel must carry the node token (never the browser cookie) and copy the SSE
// body through untouched.
func TestAgentLogStreamEndToEnd(t *testing.T) {
	const token = "agent-stream-token"
	var gotAuth, gotCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "id: 5\nevent: lines\ndata: {\"offset\":5,\"lines\":[\"a\"]}\n\n")
	}))
	defer srv.Close()

	tokenPath := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := newInventoryHandler(nodes, bff.New(tokenPath, slog.New(slog.NewTextHandler(io.Discard, nil))))

	rec := doProxy(t, h, http.MethodGet, "/api/v1/logs/tail/stream?source=site%3Asite.log",
		map[string]string{"Cookie": "saopanel_session=secret"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotCookie != "" {
		t.Fatalf("panel cookie leaked to the agent: %q", gotCookie)
	}
	if !strings.Contains(rec.Body.String(), "event: lines") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

// TestAgentLogStreamRejectsWriteMethods pins that the stream route answers 405
// itself instead of falling through to the buffering read proxy.
func TestAgentLogStreamRejectsWriteMethods(t *testing.T) {
	for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		client := &streamBFF{}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, method, "/api/nodes/n1/v1/logs/tail/stream?source=site%3Asite.log", nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: status = %d, want 405: %s", method, rec.Code, rec.Body.String())
		}
		if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
			t.Fatalf("%s: code = %q", method, code)
		}
		if client.calls != 0 {
			t.Fatalf("%s: bff calls = %d, want 0", method, client.calls)
		}
	}
}
