package bff

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestStreamDoesNotBuffer pins the two properties the SSE proxy needs: the
// response arrives before the agent has finished writing, and the body is
// handed over unread. The second frame is only written after the test has read
// the first one, so a client that buffered the whole body would deadlock here.
func TestStreamDoesNotBuffer(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "id: 3\nevent: lines\ndata: {\"offset\":3,\"lines\":[\"a\"]}\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "id: 4\nevent: lines\ndata: {\"offset\":4,\"lines\":[\"b\"]}\n\n")
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()
	// Registered after srv.Close, so it runs first: the handler cannot return
	// until the release is closed, and Close waits for the handler.
	defer close(release)

	c := New(writeToken(t, "token-stream", 0o600), testLogger())
	if lt := loopbackOf(t, c); lt.stream.Timeout != 0 {
		t.Fatalf("stream timeout = %s, want none", lt.stream.Timeout)
	}
	ctx := WithRequestID(context.Background(), "req-stream-1")
	resp, err := c.Stream(ctx, srv.URL, ProxyRequest{
		Method: http.MethodGet, Path: "/v1/logs/tail/stream",
		RawQuery: "source=site%3Asite.log&offset=0",
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	for name, want := range map[string]string{
		"Content-Type":      "text/event-stream; charset=utf-8",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
	} {
		if got := resp.Header.Get(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil {
		t.Fatalf("read first frame: %v", err)
	}
	if !strings.HasPrefix(line, "id: 3") {
		t.Fatalf("first frame = %q", line)
	}
}

// TestStreamForwardsTokenAndWhitelist checks Stream reuses the Do contract: the
// node token, the /v1/ path and the query cross, while the browser's cookie and
// forwarding headers cannot.
func TestStreamForwardsTokenAndWhitelist(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var got doSeen
	srv := httptest.NewServer(captureDo(&got))
	defer srv.Close()

	h := http.Header{}
	h.Set("Accept", "text/event-stream")
	h.Set("X-Request-Id", "req-stream-2")
	for _, name := range []string{"Cookie", "Origin", "Referer", "X-Forwarded-For"} {
		h.Set(name, "leak")
	}
	c := New(writeToken(t, token, 0o600), testLogger())
	resp, err := c.Stream(context.Background(), srv.URL, ProxyRequest{
		Path: "/v1/logs/tail/stream", RawQuery: "source=site%3Asite.log", Header: h,
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer resp.Body.Close()

	if got.method != http.MethodGet || got.path != "/v1/logs/tail/stream" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if got.query != "source=site%3Asite.log" || got.auth != "Bearer "+token {
		t.Fatalf("forwarded = %+v", got)
	}
	if got.accept != "text/event-stream" || got.requestID != "req-stream-2" {
		t.Fatalf("whitelisted header lost: %+v", got)
	}
	for name, v := range map[string]string{
		"cookie": got.cookie, "origin": got.origin, "referer": got.referer, "x-forwarded-for": got.xff,
	} {
		if v != "" {
			t.Fatalf("%s leaked to the agent: %q", name, v)
		}
	}
}

func TestStreamRejectsBadTargets(t *testing.T) {
	c := New(writeToken(t, "token-stream-bad", 0o600), testLogger())
	addr := "http://127.0.0.1:7443"
	for _, tc := range []struct {
		name string
		addr string
		path string
	}{
		{"non-loopback", "http://10.1.2.3:7443", "/v1/logs/tail/stream"},
		{"https", "https://127.0.0.1:7443", "/v1/logs/tail/stream"},
		{"pathless", addr, ""},
		{"outside v1", addr, "/v0/logs/tail/stream"},
		{"traversal", addr, "/v1/logs/../etc"},
		{"query in path", addr, "/v1/logs/tail/stream?source=x"},
	} {
		_, err := c.Stream(context.Background(), tc.addr, ProxyRequest{Path: tc.path})
		if !errors.Is(err, ErrRequestInvalid) && !errors.Is(err, ErrAgentAPIUnavailable) {
			t.Fatalf("%s: err = %v, want ErrRequestInvalid or ErrAgentAPIUnavailable", tc.name, err)
		}
	}
}

func TestStreamRefusedConnectionIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	addr := srv.URL
	srv.Close()

	c := New(writeToken(t, "token-stream-refused", 0o600), testLogger())
	if _, err := c.Stream(context.Background(), addr, ProxyRequest{Path: "/v1/logs/tail/stream"}); !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
	}
}
