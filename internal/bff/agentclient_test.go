package bff

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// writeToken creates the per-node credential with the production mode. Tests
// that want a bad mode chmod afterwards; WriteFile's mode is filtered by umask
// and ignored for an existing file.
func writeToken(t *testing.T, token string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(path, []byte(token+"\n"), mode); err != nil {
		t.Fatalf("write token: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod token: %v", err)
	}
	return path
}

type inventorySeen struct {
	method, path, query          string
	auth, requestID, ifNoneMatch string
	cookie, origin, referer, xff string
}

func captureInventory(seen *inventorySeen) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = inventorySeen{
			method:      r.Method,
			path:        r.URL.Path,
			query:       r.URL.RawQuery,
			auth:        r.Header.Get("Authorization"),
			requestID:   r.Header.Get("X-Request-Id"),
			ifNoneMatch: r.Header.Get("If-None-Match"),
			cookie:      r.Header.Get("Cookie"),
			origin:      r.Header.Get("Origin"),
			referer:     r.Header.Get("Referer"),
			xff:         r.Header.Get("X-Forwarded-For"),
		}
		w.Header().Set("ETag", `"inv:n_1:7"`)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Retry-After", "3")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"node_id":"n_1"}}`))
	})
}

func TestInventoryForwardsOneRequest(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var got inventorySeen
	srv := httptest.NewServer(captureInventory(&got))
	defer srv.Close()

	c := New(writeToken(t, token, 0o600), testLogger())
	ctx := WithRequestID(context.Background(), "req-panel-1")
	resp, err := c.Inventory(ctx, "n_1", srv.URL, "include=sites,apps&fresh=1", `"inv:n_1:6"`)
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}

	if got.method != http.MethodGet || got.path != "/v1/inventory" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if got.query != "include=sites,apps&fresh=1" {
		t.Fatalf("raw query = %q", got.query)
	}
	if got.auth != "Bearer "+token {
		t.Fatalf("authorization = %q", got.auth)
	}
	if got.requestID != "req-panel-1" {
		t.Fatalf("request id = %q", got.requestID)
	}
	if got.ifNoneMatch != `"inv:n_1:6"` {
		t.Fatalf("if-none-match = %q", got.ifNoneMatch)
	}
	for name, v := range map[string]string{
		"cookie": got.cookie, "origin": got.origin, "referer": got.referer, "x-forwarded-for": got.xff,
	} {
		if v != "" {
			t.Fatalf("%s leaked to the agent: %q", name, v)
		}
	}

	if resp.Status != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.Status)
	}
	if string(resp.Body) != `{"ok":true,"data":{"node_id":"n_1"}}` {
		t.Fatalf("body = %q", resp.Body)
	}
	if resp.ETag != `"inv:n_1:7"` {
		t.Fatalf("etag = %q", resp.ETag)
	}
	if resp.ContentType != "application/json; charset=utf-8" {
		t.Fatalf("content-type = %q", resp.ContentType)
	}
	if resp.RetryAfter != "3" {
		t.Fatalf("retry-after = %q", resp.RetryAfter)
	}
}

func TestInventoryPasses304Through(t *testing.T) {
	const token = "token-for-304"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != `"inv:n_1:7"` {
			t.Errorf("if-none-match = %q", r.Header.Get("If-None-Match"))
		}
		w.Header().Set("ETag", `"inv:n_1:7"`)
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	c := New(writeToken(t, token, 0o600), testLogger())
	resp, err := c.Inventory(context.Background(), "n_1", srv.URL, "", `"inv:n_1:7"`)
	if err != nil {
		t.Fatalf("Inventory: %v", err)
	}
	if resp.Status != http.StatusNotModified {
		t.Fatalf("status = %d, want 304", resp.Status)
	}
	if len(resp.Body) != 0 {
		t.Fatalf("304 body = %q", resp.Body)
	}
	if resp.ETag != `"inv:n_1:7"` {
		t.Fatalf("etag = %q", resp.ETag)
	}
}

func TestInventoryRejectsOversizeBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(make([]byte, MaxResponseBytes+1))
	}))
	defer srv.Close()

	c := New(writeToken(t, "token-oversize", 0o600), testLogger())
	_, err := c.Inventory(context.Background(), "n_1", srv.URL, "", "")
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
}

func TestInventoryRefusedConnectionIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	addr := srv.URL
	srv.Close()

	c := New(writeToken(t, "token-refused", 0o600), testLogger())
	_, err := c.Inventory(context.Background(), "n_1", addr, "", "")
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
	}
}

func TestInventoryRejectsBadAddresses(t *testing.T) {
	c := New(writeToken(t, "token-addr", 0o600), testLogger())
	for _, addr := range []string{
		"",
		"https://127.0.0.1:7443",
		"http://example.com:7443",
		"http://10.1.2.3:7443",
		"http://127.0.0.1:7443/v1",
		"http://127.0.0.1:7443/",
		"http://127.0.0.1:7443?include=sites",
		"http://user:pass@127.0.0.1:7443",
		"http:127.0.0.1:7443",
	} {
		if _, err := c.Inventory(context.Background(), "n_1", addr, "", ""); !errors.Is(err, ErrAgentAPIUnavailable) {
			t.Fatalf("Inventory(%q) err = %v, want ErrAgentAPIUnavailable", addr, err)
		}
	}
}

func TestValidateAddrAcceptsOnlyLoopbackHTTP(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:7443": "http://127.0.0.1:7443",
		"http://localhost:7443": "http://localhost:7443",
		"http://LOCALHOST:7443": "http://LOCALHOST:7443",
		"http://[::1]:7443":     "http://[::1]:7443",
		"http://127.0.0.2:7443": "http://127.0.0.2:7443",
	}
	for in, want := range cases {
		got, err := validateAddr(in, APITransportLoopback)
		if err != nil {
			t.Fatalf("validateAddr(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("validateAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInventoryTokenFileModes(t *testing.T) {
	cases := []struct {
		name  string
		token string
		mode  os.FileMode
	}{
		{name: "group writable", token: "secret-token", mode: 0o660},
		{name: "world readable", token: "secret-token", mode: 0o644},
		{name: "empty", token: "   ", mode: 0o600},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := New(writeToken(t, tc.token, tc.mode), testLogger())
			_, err := c.Inventory(context.Background(), "n_1", "http://127.0.0.1:7443", "", "")
			if !errors.Is(err, ErrAgentAPIUnavailable) {
				t.Fatalf("err = %v, want ErrAgentAPIUnavailable", err)
			}
		})
	}

	// 0640 root:saopanel is the documented mode (path-model §4): group read is
	// the grant the panel uses, so it must be accepted.
	c := New(writeToken(t, "panel-group-token", 0o640), testLogger())
	if tok, err := c.creds.readToken(); err != nil || tok != "panel-group-token" {
		t.Fatalf("readToken(0640) = %q, %v", tok, err)
	}

	c = New(filepath.Join(t.TempDir(), "missing.token"), testLogger())
	if _, err := c.Inventory(context.Background(), "n_1", "http://127.0.0.1:7443", "", ""); !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("missing token err = %v, want ErrAgentAPIUnavailable", err)
	}
}

// doSeen is what the agent double saw for a proxied read.
type doSeen struct {
	method, path, query          string
	auth, requestID              string
	imm, ims, rng, accept        string
	cookie, origin, referer, xff string
}

func captureDo(seen *doSeen) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = doSeen{
			method: r.Method, path: r.URL.Path, query: r.URL.RawQuery,
			auth: r.Header.Get("Authorization"), requestID: r.Header.Get("X-Request-Id"),
			imm: r.Header.Get("If-None-Match"), ims: r.Header.Get("If-Modified-Since"),
			rng: r.Header.Get("Range"), accept: r.Header.Get("Accept"),
			cookie: r.Header.Get("Cookie"), origin: r.Header.Get("Origin"),
			referer: r.Header.Get("Referer"), xff: r.Header.Get("X-Forwarded-For"),
		}
		w.Header().Set("ETag", `"file:abc"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Retry-After", "9")
		_, _ = w.Write([]byte("\x00binary"))
	})
}

func TestDoForwardsOnlyWhitelistedHeaders(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var got doSeen
	srv := httptest.NewServer(captureDo(&got))
	defer srv.Close()

	h := http.Header{}
	for k, v := range map[string]string{
		"If-None-Match": `"file:abc"`, "Accept": "application/octet-stream",
		"If-Modified-Since": "Wed, 21 Oct 2015 07:28:00 GMT", "Range": "bytes=0-99",
		"Cookie": "saopanel_session=secret", "Origin": "https://panel.example",
		"Referer": "https://panel.example/files", "X-Forwarded-For": "203.0.113.5",
	} {
		h.Set(k, v)
	}

	c := New(writeToken(t, token, 0o600), testLogger())
	ctx := WithRequestID(context.Background(), "req-do-1")
	resp, err := c.Do(ctx, srv.URL, ProxyRequest{
		Method: http.MethodGet, Path: "/v1/files/content",
		RawQuery: "path=%2Fsrv%2Fapp.txt&max_bytes=4096", Header: h,
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}

	if got.method != http.MethodGet || got.path != "/v1/files/content" {
		t.Fatalf("request = %s %s", got.method, got.path)
	}
	if got.query != "path=%2Fsrv%2Fapp.txt&max_bytes=4096" || got.auth != "Bearer "+token ||
		got.requestID != "req-do-1" {
		t.Fatalf("forwarded = %+v", got)
	}
	if got.imm != `"file:abc"` || got.ims == "" || got.rng != "bytes=0-99" || got.accept == "" {
		t.Fatalf("whitelisted header lost: %+v", got)
	}
	for name, v := range map[string]string{
		"cookie": got.cookie, "origin": got.origin, "referer": got.referer, "x-forwarded-for": got.xff,
	} {
		if v != "" {
			t.Fatalf("%s leaked to the agent: %q", name, v)
		}
	}
	if resp.Status != http.StatusOK || string(resp.Body) != "\x00binary" {
		t.Fatalf("response = %d %q", resp.Status, resp.Body)
	}
	if resp.ETag != `"file:abc"` || resp.ContentType != "application/octet-stream" ||
		resp.RetryAfter != "9" {
		t.Fatalf("response headers = %+v", resp)
	}
}

func TestDoKeeps304AndMethod(t *testing.T) {
	const token = "token-for-do-304"
	var method string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.Header().Set("ETag", `"file:abc"`)
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	c := New(writeToken(t, token, 0o600), testLogger())
	h := http.Header{}
	h.Set("If-None-Match", `"file:abc"`)
	resp, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodHead, Path: "/v1/files/roots", Header: h,
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if method != http.MethodHead {
		t.Fatalf("method = %q", method)
	}
	if resp.Status != http.StatusNotModified || len(resp.Body) != 0 || resp.ETag != `"file:abc"` {
		t.Fatalf("response = %d %q %q", resp.Status, resp.Body, resp.ETag)
	}
}

func TestDoRejectsOversizeBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, MaxResponseBytes+1))
	}))
	defer srv.Close()

	c := New(writeToken(t, "token-do-oversize", 0o600), testLogger())
	_, err := c.Do(context.Background(), srv.URL, ProxyRequest{Path: "/v1/files/content"})
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
}

func TestDoRejectsBadTargets(t *testing.T) {
	c := New(writeToken(t, "token-do-bad", 0o600), testLogger())
	addr := "http://127.0.0.1:7443"
	for _, tc := range []struct {
		name string
		addr string
		pr   ProxyRequest
	}{
		{"non-loopback", "http://10.1.2.3:7443", ProxyRequest{Path: "/v1/files/roots"}},
		{"https", "https://127.0.0.1:7443", ProxyRequest{Path: "/v1/files/roots"}},
		{"pathless", addr, ProxyRequest{Path: ""}},
		{"outside v1", addr, ProxyRequest{Path: "/v0/files/roots"}},
		{"traversal", addr, ProxyRequest{Path: "/v1/files/../../etc"}},
		{"empty segment", addr, ProxyRequest{Path: "/v1//files"}},
		{"backslash", addr, ProxyRequest{Path: `/v1/files/a\b`}},
		{"query in path", addr, ProxyRequest{Path: "/v1/files?path=/"}},
		{"unsupported method", addr, ProxyRequest{Method: http.MethodTrace, Path: "/v1/files"}},
	} {
		_, err := c.Do(context.Background(), tc.addr, tc.pr)
		if err == nil {
			t.Fatalf("%s: Do accepted the request", tc.name)
		}
		if !errors.Is(err, ErrRequestInvalid) && !errors.Is(err, ErrAgentAPIUnavailable) {
			t.Fatalf("%s: err = %v, want ErrRequestInvalid or ErrAgentAPIUnavailable", tc.name, err)
		}
	}
}
