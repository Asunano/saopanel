package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestHealthcheckExitCodes pins the probe contract: the container HEALTHCHECK
// and the installer both branch on the exit status, never on the text.
func TestHealthcheckExitCodes(t *testing.T) {
	t.Run("healthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/healthz" {
				t.Errorf("path = %q, want /healthz", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"version":"v0","commit":"abc","db":"ok"}`))
		}))
		defer srv.Close()

		if err := runHealthcheck([]string{"-addr", hostOf(srv.URL), "-quiet"}); err != nil {
			t.Fatalf("healthy panel reported: %v", err)
		}
	})

	t.Run("unhealthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"ok":false,"db":"error"}`))
		}))
		defer srv.Close()

		if err := runHealthcheck([]string{"-addr", hostOf(srv.URL), "-quiet"}); err == nil {
			t.Fatal("503 must fail the probe")
		}
	})

	t.Run("down", func(t *testing.T) {
		// Port 1 on loopback: nothing listens there, connection is refused.
		if err := runHealthcheck([]string{"-addr", "127.0.0.1:1", "-timeout", "500ms"}); err == nil {
			t.Fatal("a closed port must fail the probe")
		}
	})

	t.Run("bad timeout", func(t *testing.T) {
		if err := runHealthcheck([]string{"-timeout", "0s"}); err == nil {
			t.Fatal("a zero timeout must be rejected, not turned into no timeout")
		}
	})

	// A hung server must be cut off by the request timeout, not by luck.
	t.Run("timeout", func(t *testing.T) {
		block := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-block
		}))
		defer srv.Close()
		defer close(block)

		start := time.Now()
		err := runHealthcheck([]string{"-addr", hostOf(srv.URL), "-timeout", "200ms"})
		if err == nil {
			t.Fatal("a hung server must fail the probe")
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("probe waited %s, timeout was 200ms", elapsed)
		}
	})
}

func hostOf(rawURL string) string { return strings.TrimPrefix(rawURL, "http://") }
