package bff

// The per-call idle override. A ProxyRequest with its own budget names a stream
// idle window of that budget plus one margin, capped at the protocol ceiling;
// a call without a budget leaves the receiver's default in place.

import (
	"context"
	"net/http"
	"testing"
	"time"

	"saopanel/internal/tunnel"
)

func TestTunnelTransportEncodesIdleOverride(t *testing.T) {
	cases := []struct {
		name    string
		timeout time.Duration
		want    int64
	}{
		{"no budget", 0, 0},
		{"two minutes", 2 * time.Minute, (2*time.Minute + 30*time.Second).Milliseconds()},
		{"export", 40*time.Minute + 30*time.Second, (41 * time.Minute).Milliseconds()},
		{"capped at the ceiling", 5 * time.Hour, tunnel.MaxIdleTimeoutMS},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := &fakeTunnelHub{live: map[string]bool{"node-1": true},
				stream: &fakeTunnelStream{respMeta: tunnel.ResponseMeta{Status: http.StatusOK}}}
			tt := newTunnelTransport(newCredentials(writeToken(t, "token-tunnel", 0o600)),
				testLogger(), hub, &fakeTransport{})
			if _, err := tt.Do(context.Background(), "node-1", "http://127.0.0.1:7443", ProxyRequest{
				Method: http.MethodGet, NodeID: "node-1", Path: "/v1/inventory", Timeout: tc.timeout,
			}); err != nil {
				t.Fatalf("Do: %v", err)
			}
			if hub.meta.IdleTimeoutMS != tc.want {
				t.Fatalf("idle_timeout_ms = %d, want %d", hub.meta.IdleTimeoutMS, tc.want)
			}
			// The agent validates the REQUEST metadata it receives.
			if _, err := tunnel.RequestFrame("check", hub.meta); err != nil {
				t.Fatalf("encoded REQUEST is invalid: %v", err)
			}
		})
	}
}
