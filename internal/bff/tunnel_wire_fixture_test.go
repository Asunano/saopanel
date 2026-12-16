package bff

// Fixtures and frame helpers for the tunnel wire test: a real nodehub endpoint,
// a fake agent that speaks the tunnel framing, and the small adapters that let
// this package drive it through TunnelTransport.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
	"saopanel/internal/tunnel"
)

const wirePanelToken = "api-token"

// wireHub adapts nodehub.TunnelHub to the interface this package declares.
type wireHub struct{ hub *nodehub.TunnelHub }

func (h wireHub) TunnelLive(nodeID string) bool { return h.hub.TunnelLive(nodeID) }

func (h wireHub) TunnelRequired(nodeID string) bool { return h.hub.TunnelRequired(nodeID) }

func (h wireHub) OpenTunnel(ctx context.Context, nodeID string, meta tunnel.RequestMeta) (TunnelStream, error) {
	st, err := h.hub.OpenTunnel(ctx, nodeID, meta)
	if err != nil {
		return nil, err
	}
	return st, nil
}

type tunnelWire struct {
	client *Client
	hub    *nodehub.TunnelHub
	srv    *httptest.Server
	agent  *websocket.Conn
	nct    string
}

func newTunnelWire(t *testing.T) *tunnelWire {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := nodehub.NewRegistry(nodehub.RegistryOptions{DB: db, Logger: testLogger()})
	if err := reg.Load(ctx); err != nil {
		t.Fatalf("load registry: %v", err)
	}
	if _, err := reg.Create(ctx, nodehub.CreateInput{NodeID: "node-1", Name: "web-1"}); err != nil {
		t.Fatalf("create node: %v", err)
	}
	nct, _, err := reg.IssueCredential(ctx, "node-1")
	if err != nil {
		t.Fatalf("issue credential: %v", err)
	}
	hub := nodehub.NewTunnelHub(nodehub.TunnelOptions{Logger: testLogger(), Registry: reg})
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleTunnel))
	t.Cleanup(srv.Close)

	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent/tunnel"
	agent, resp, err := websocket.DefaultDialer.Dial(url, http.Header{"Authorization": {"Bearer " + nct}})
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("dial tunnel: %v (status %d)", err, code)
	}
	t.Cleanup(func() { agent.Close() })
	waitWireLive(t, hub, "node-1")

	client := New(writeToken(t, wirePanelToken, 0o600), testLogger())
	client.UseTunnel(wireHub{hub: hub})
	return &tunnelWire{client: client, hub: hub, srv: srv, agent: agent, nct: nct}
}

func waitWireLive(t *testing.T, hub *nodehub.TunnelHub, nodeID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if hub.TunnelLive(nodeID) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("tunnel for %s never became live", nodeID)
}

func readAgentFrame(t *testing.T, conn *websocket.Conn) tunnel.Frame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read tunnel frame: %v", err)
	}
	f, err := tunnel.NewDecoder(bytes.NewReader(data)).ReadFrame()
	if err != nil {
		t.Fatalf("decode tunnel frame: %v", err)
	}
	return f
}

func writeAgentFrame(t *testing.T, conn *websocket.Conn, f tunnel.Frame) {
	t.Helper()
	var buf bytes.Buffer
	if err := tunnel.NewEncoder(&buf).WriteFrame(f); err != nil {
		t.Fatalf("encode tunnel frame: %v", err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := conn.WriteMessage(websocket.BinaryMessage, buf.Bytes()); err != nil {
		t.Fatalf("write tunnel frame: %v", err)
	}
}

func responseFrame(t *testing.T, id tunnel.StreamID, meta tunnel.ResponseMeta) tunnel.Frame {
	t.Helper()
	f, err := tunnel.ResponseFrame(id, meta)
	if err != nil {
		t.Fatalf("build RESPONSE: %v", err)
	}
	return f
}

func bodyFrame(t *testing.T, id tunnel.StreamID, phase tunnel.BodyPhase, chunk []byte) tunnel.Frame {
	t.Helper()
	f, err := tunnel.BodyFrame(id, phase, chunk)
	if err != nil {
		t.Fatalf("build BODY: %v", err)
	}
	return f
}

func endFrame(t *testing.T, id tunnel.StreamID, phase tunnel.BodyPhase) tunnel.Frame {
	t.Helper()
	f, err := tunnel.EndFrame(id, phase)
	if err != nil {
		t.Fatalf("build END: %v", err)
	}
	return f
}

type wireResult struct {
	resp Response
	err  error
}

func serveStreamingAgent(conn *websocket.Conn, release <-chan struct{}) error {
	req, err := readFrameErr(conn)
	if err != nil {
		return err
	}
	if _, err := req.ParseRequest(); err != nil {
		return err
	}
	if _, err := readFrameErr(conn); err != nil {
		return err
	}
	resp, err := tunnel.ResponseFrame(req.StreamID, tunnel.ResponseMeta{
		Status: 200, BodyLen: tunnel.UnknownBodyLen,
		Headers: []tunnel.Header{{Name: "Content-Type", Values: []string{"text/event-stream"}}},
	})
	if err != nil {
		return err
	}
	if err := writeFrameErr(conn, resp); err != nil {
		return err
	}
	if err := writeBodyErr(conn, req.StreamID, "id: 1\ndata: {}\n\n"); err != nil {
		return err
	}
	<-release
	if err := writeBodyErr(conn, req.StreamID, "id: 2\ndata: {}\n\n"); err != nil {
		return err
	}
	end, err := tunnel.EndFrame(req.StreamID, tunnel.PhaseResponse)
	if err != nil {
		return err
	}
	return writeFrameErr(conn, end)
}

func writeBodyErr(conn *websocket.Conn, id tunnel.StreamID, chunk string) error {
	f, err := tunnel.BodyFrame(id, tunnel.PhaseResponse, []byte(chunk))
	if err != nil {
		return err
	}
	return writeFrameErr(conn, f)
}

func readFrameErr(conn *websocket.Conn) (tunnel.Frame, error) {
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		return tunnel.Frame{}, err
	}
	return tunnel.NewDecoder(bytes.NewReader(data)).ReadFrame()
}

func writeFrameErr(conn *websocket.Conn, f tunnel.Frame) error {
	var buf bytes.Buffer
	if err := tunnel.NewEncoder(&buf).WriteFrame(f); err != nil {
		return err
	}
	if err := conn.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	return conn.WriteMessage(websocket.BinaryMessage, buf.Bytes())
}
