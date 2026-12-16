package bff

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// writeSeen is what the agent double saw for a proxied mutation.
type writeSeen struct {
	method, path, query, body string
	contentType, ifMatch      string
	approval, auth, requestID string
	contentLength             int64
	cookie, origin, referer   string
}

func captureWrite(seen *writeSeen) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*seen = writeSeen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, body: string(body),
			contentType: r.Header.Get("Content-Type"), ifMatch: r.Header.Get("If-Match"),
			approval: r.Header.Get("X-Approval-Token"), auth: r.Header.Get("Authorization"),
			requestID: r.Header.Get("X-Request-Id"), contentLength: r.ContentLength,
			cookie: r.Header.Get("Cookie"), origin: r.Header.Get("Origin"),
			referer: r.Header.Get("Referer"),
		}
		w.Header().Set("ETag", `"file:abc"`)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Retry-After", "2")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}

func TestDoPutForwardsBodyAndWriteHeaders(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var got writeSeen
	srv := httptest.NewServer(captureWrite(&got))
	defer srv.Close()

	h := http.Header{}
	for k, v := range map[string]string{
		"Content-Type": "text/plain; charset=utf-8", "If-Match": `"file:abc"`,
		"Cookie": "saopanel_session=secret",
		"Origin": "https://panel.example", "Referer": "https://panel.example/files",
	} {
		h.Set(k, v)
	}

	c := New(writeToken(t, token, 0o600), testLogger())
	ctx := WithRequestID(context.Background(), "req-write-1")
	resp, err := c.Do(ctx, srv.URL, ProxyRequest{
		Method: http.MethodPut, Path: "/v1/files/content",
		RawQuery: "path=%2Fsrv%2Fapp.txt", Header: h, Body: strings.NewReader("hello"),
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}

	if got.method != http.MethodPut || got.path != "/v1/files/content" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if got.query != "path=%2Fsrv%2Fapp.txt" {
		t.Fatalf("raw query = %q", got.query)
	}
	if got.body != "hello" || got.contentLength != int64(len("hello")) {
		t.Fatalf("body = %q, content-length = %d", got.body, got.contentLength)
	}
	if got.contentType != "text/plain; charset=utf-8" || got.ifMatch != `"file:abc"` {
		t.Fatalf("content-type = %q, if-match = %q", got.contentType, got.ifMatch)
	}
	// An approval header is minted, never forwarded: this call carries none.
	if got.approval != "" {
		t.Fatalf("approval token = %q", got.approval)
	}
	if got.auth != "Bearer "+token || got.requestID != "req-write-1" {
		t.Fatalf("auth = %q, request id = %q", got.auth, got.requestID)
	}
	for name, v := range map[string]string{
		"cookie": got.cookie, "origin": got.origin, "referer": got.referer,
	} {
		if v != "" {
			t.Fatalf("%s leaked to the agent: %q", name, v)
		}
	}

	if resp.Status != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("response = %d %q", resp.Status, resp.Body)
	}
	if resp.ETag != `"file:abc"` || resp.ContentType != "application/json; charset=utf-8" ||
		resp.RetryAfter != "2" {
		t.Fatalf("response headers = %+v", resp)
	}
}

func TestDoWriteMethodsReachTheAgent(t *testing.T) {
	cases := []struct{ name, method, path, body string }{
		{"post directory", http.MethodPost, "/v1/files/directories", `{"path":"/srv/app"}`},
		{"delete file", http.MethodDelete, "/v1/files", ""},
		{"patch", http.MethodPatch, "/v1/files/chmod", `{"mode":"0644"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got writeSeen
			srv := httptest.NewServer(captureWrite(&got))
			defer srv.Close()

			c := New(writeToken(t, "token-write-"+tc.method, 0o600), testLogger())
			if _, err := c.Do(context.Background(), srv.URL, ProxyRequest{
				Method: tc.method, Path: tc.path, Body: strings.NewReader(tc.body),
			}); err != nil {
				t.Fatalf("Do: %v", err)
			}
			if got.method != tc.method || got.path != tc.path {
				t.Fatalf("request = %s %s, want %s %s", got.method, got.path, tc.method, tc.path)
			}
			if got.body != tc.body {
				t.Fatalf("body = %q, want %q", got.body, tc.body)
			}
		})
	}
}

func TestDoRejectsUnsupportedMethodBeforeTheWire(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
	}))
	defer srv.Close()

	c := New(writeToken(t, "token-unsupported", 0o600), testLogger())
	for _, method := range []string{http.MethodOptions, http.MethodTrace, "CONNECT"} {
		_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
			Method: method, Path: "/v1/files/content",
		})
		if !errors.Is(err, ErrRequestInvalid) {
			t.Fatalf("%s: err = %v, want ErrRequestInvalid", method, err)
		}
	}
	if calls != 0 {
		t.Fatalf("agent calls = %d, want 0", calls)
	}
}
