package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIsPublicIPv4(t *testing.T) {
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "203.0.113.7"} {
		if !isPublicIPv4(raw) {
			t.Fatalf("%s should be accepted", raw)
		}
	}
	for _, raw := range []string{"10.0.0.1", "127.0.0.1", "172.16.0.1", "192.168.1.2", "100.64.0.1", "169.254.1.1", "224.0.0.1", "not-an-ip", "", "2001:db8::1"} {
		if isPublicIPv4(raw) {
			t.Fatalf("%s should be rejected", raw)
		}
	}
}

func TestDetectPublicIPSkipsBadAnswers(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("10.0.0.5\n"))
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("8.8.4.4\n"))
	}))
	defer good.Close()
	got := detectPublicIP(context.Background(), &http.Client{Timeout: time.Second}, []string{bad.URL, "http://127.0.0.1:1/unreachable", good.URL})
	if got != "8.8.4.4" {
		t.Fatalf("got %q, want 8.8.4.4", got)
	}
}

func TestHostForURL(t *testing.T) {
	if got := hostForURL("1.2.3.4"); got != "1.2.3.4" {
		t.Fatalf("v4 = %q", got)
	}
	if got := hostForURL("2001:db8::1"); got != "[2001:db8::1]" {
		t.Fatalf("v6 = %q", got)
	}
	if got := hostForURL("[2001:db8::1]"); got != "[2001:db8::1]" {
		t.Fatalf("bracketed = %q", got)
	}
}
