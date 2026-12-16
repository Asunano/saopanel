package agentcore

// The per-stream idle override on the agent side. A REQUEST that names a longer
// idle window keeps a silent handler alive past the connection default; a
// REQUEST without one still ends at the default with idle_timeout.

import (
	"net/http"
	"testing"
	"time"

	"saopanel/internal/tunnel"
)

func TestTunnelIdleTimeoutOverride(t *testing.T) {
	const connIdle = 50 * time.Millisecond

	// An override of 2s: the handler answers after four times the default.
	release := make(chan struct{})
	f := newTunnelFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}), func(o *TunnelOptions) { o.IdleTimeout = connIdle })
	frame, err := tunnel.RequestFrame("idle-over", tunnel.RequestMeta{
		Method: http.MethodGet, Path: "/v1/slow", BodyLen: 0, IdleTimeoutMS: 2000,
	})
	if err != nil {
		t.Fatalf("build REQUEST: %v", err)
	}
	f.send(frame)
	f.send(endFrame(t, "idle-over", tunnel.PhaseRequest))
	time.Sleep(4 * connIdle)
	close(release)
	if meta, _ := f.expectFullResponse("idle-over"); meta.Status != http.StatusOK {
		t.Fatalf("override stream status = %d, want 200", meta.Status)
	}

	// No override: a handler that never answers still ends at the default.
	f = newTunnelFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}), func(o *TunnelOptions) { o.IdleTimeout = connIdle })
	f.openRequest("idle-default", http.MethodGet, "/v1/slow", "", nil)
	if meta := f.expectError("idle-default", 5*time.Second); meta.Code != "idle_timeout" {
		t.Fatalf("ERROR code = %q, want idle_timeout", meta.Code)
	}
}
