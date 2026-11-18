package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

type fakeNodes struct{ list []nodehub.NodeView }

func (f fakeNodes) List() []nodehub.NodeView    { return f.list }
func (f fakeNodes) OfflineAfter() time.Duration { return 30 * time.Second }

func TestNodesEndpoint(t *testing.T) {
	nodes := []nodehub.NodeView{
		{ID: "n1", Name: "web-1", Status: "online", LastSeenSec: 1.5},
		{ID: "n2", Name: "web-2", Status: "offline", LastSeenSec: 42},
	}
	// DevMode keeps these tests about the nodes endpoint, not about auth.
	srv := httptest.NewServer(New(Options{Nodes: fakeNodes{list: nodes}, DevMode: true}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/nodes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var body nodesResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Count != 2 || len(body.Nodes) != 2 {
		t.Fatalf("count = %d, nodes = %d, want 2", body.Count, len(body.Nodes))
	}
	if body.Nodes[0].Status != "online" || body.Nodes[1].Status != "offline" {
		t.Fatalf("statuses = %q/%q", body.Nodes[0].Status, body.Nodes[1].Status)
	}
	if body.OfflineAfterSec != 30 {
		t.Fatalf("offline_after_sec = %d, want 30", body.OfflineAfterSec)
	}
}

// TestAgentRouteUpgrades proves the WebSocket survives the middleware chain:
// the access-log recorder must implement http.Hijacker or the upgrade dies with
// "response does not implement http.Hijacker".
func TestAgentRouteUpgrades(t *testing.T) {
	hub := nodehub.New(nodehub.Options{Token: "tok"})
	srv := httptest.NewServer(New(Options{Agent: http.HandlerFunc(hub.HandleWS)}))
	defer srv.Close()

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent"
	conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("upgrade through middleware: %v", err)
	}
	defer conn.Close()

	if err := conn.WriteJSON(protocol.Frame{Type: protocol.TypeHello, Hello: &protocol.Hello{
		Protocol: protocol.Version, NodeID: "n1", Name: "web-1",
	}}); err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var f protocol.Frame
	if err := conn.ReadJSON(&f); err != nil {
		t.Fatalf("read welcome: %v", err)
	}
	if f.Type != protocol.TypeWelcome {
		t.Fatalf("frame = %q, want welcome", f.Type)
	}
}
