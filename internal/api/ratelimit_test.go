package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRequestLimiterRefillsAndPrunes(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := newRequestLimiter()
	l.now = func() time.Time { return now }

	for i := 0; i < requestLimitPerMinute; i++ {
		if ok, _ := l.allow("1.2.3.4"); !ok {
			t.Fatalf("request %d rejected before the budget was spent", i)
		}
	}
	if ok, retry := l.allow("1.2.3.4"); ok || retry < 1 {
		t.Fatalf("over-budget request = %v retry=%d", ok, retry)
	}
	now = now.Add(time.Second)
	if ok, _ := l.allow("1.2.3.4"); !ok {
		t.Fatal("bucket did not refill")
	}

	if ok, _ := l.allow("5.6.7.8"); !ok {
		t.Fatal("second address was limited by the first")
	}
	now = now.Add(requestLimitIdle + time.Minute)
	if ok, _ := l.allow("9.9.9.9"); !ok {
		t.Fatal("new address rejected after the idle window")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.buckets["1.2.3.4"]; exists {
		t.Fatal("idle bucket was not pruned")
	}
}

func TestRequestRateLimitMiddlewareExemptsHealth(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := newRequestLimiter()
	l.now = func() time.Time { return now }
	for i := 0; i < requestLimitPerMinute; i++ {
		l.allow("198.51.100.9")
	}
	h := New(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		requestLimits: l,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/nodes", nil)
	req.RemoteAddr = "198.51.100.9:4321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec) != "rate_limited" {
		t.Fatalf("limited request = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 must carry Retry-After")
	}

	req = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "198.51.100.9:4321"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health probe = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequestRateLimitUsesTrustedProxyClient(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := newRequestLimiter()
	l.now = func() time.Time { return now }
	for i := 0; i < requestLimitPerMinute; i++ {
		l.allow("203.0.113.77")
	}
	h := New(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		requestLimits:  l,
		TrustedProxies: []string{"127.0.0.1/32"},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/nodes", nil)
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("X-Forwarded-For", "203.0.113.77")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("proxied request = %d, want 429", rec.Code)
	}
}
