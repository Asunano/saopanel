package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// TestTunnelRouteUpgrades proves /agent/tunnel survives the middleware chain:
// the access-log recorder must implement http.Hijacker, exactly as it must for
// /agent, and an unwired endpoint must answer 503 instead of panicking.
func TestTunnelRouteUpgrades(t *testing.T) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(New(Options{
		DevMode: true,
		Tunnel: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			conn.Close()
		}),
	}))
	defer srv.Close()

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent/tunnel"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil {
		conn.Close()
		return
	}
	t.Fatalf("upgrade through middleware: %v", err)
}

// TestTunnelRouteWithoutHub: a panel built without the endpoint refuses the
// route instead of upgrading a socket nothing can serve.
func TestTunnelRouteWithoutHub(t *testing.T) {
	srv := httptest.NewServer(New(Options{DevMode: true}))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/agent/tunnel")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}
