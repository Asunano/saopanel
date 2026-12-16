package api

// P4a-10 WebSocket reverse-proxy tests. A real httptest agent upgrades the
// browser's headers and echoes bytes; the panel must relay the handshake and
// every frame without understanding it.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// terminalAgentRecorder records one handshake and can answer with a fixed
// non-101 status instead of upgrading.
type terminalAgentRecorder struct {
	mu     sync.Mutex
	path   string
	query  string
	header http.Header
	status int
	body   string
}

func (r *terminalAgentRecorder) record(req *http.Request) (int, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.path, r.query, r.header = req.URL.Path, req.URL.RawQuery, req.Header.Clone()
	return r.status, r.body
}

func (r *terminalAgentRecorder) seen() (path, query string, header http.Header) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.path, r.query, r.header.Clone()
}

// newTerminalAgentServer is a loopback agent double. With a zero status it
// upgrades and echoes every frame with an "echo:" prefix; a non-zero status is
// written as a JSON error instead, which is how the ticket-invalid case looks.
func newTerminalAgentServer(t *testing.T, rec *terminalAgentRecorder) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{
		CheckOrigin:      func(*http.Request) bool { return true },
		Subprotocols:     []string{"saopanel.terminal.v1"},
		HandshakeTimeout: 5 * time.Second,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, body := rec.record(r)
		if status != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(kind, append([]byte("echo:"), data...)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newTerminalPanelServer wires the same DevMode handler the other proxy tests
// use and serves it over a real HTTP listener so a WebSocket can upgrade.
func newTerminalPanelServer(t *testing.T, nodes NodeLister, client InventoryBFF) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(newInventoryHandler(nodes, client))
	t.Cleanup(srv.Close)
	return srv
}

func terminalPanelWSURL(t *testing.T, srv *httptest.Server, path, ticket string) string {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse panel url: %v", err)
	}
	u.Scheme = "ws"
	u.Path = path
	u.RawQuery = url.Values{"ticket": {ticket}}.Encode()
	return u.String()
}

func dialPanelTerminal(t *testing.T, srv *httptest.Server, path, ticket string, header http.Header) (*websocket.Conn, *http.Response) {
	t.Helper()
	dialer := websocket.Dialer{
		Subprotocols:     []string{"saopanel.terminal.v1"},
		HandshakeTimeout: 5 * time.Second,
	}
	conn, resp, err := dialer.Dial(terminalPanelWSURL(t, srv, path, ticket), header)
	if err != nil {
		return nil, resp
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, resp
}

func assertAgentTerminalHandshake(t *testing.T, rec *terminalAgentRecorder) {
	t.Helper()
	path, query, header := rec.seen()
	if path != "/v1/terminal" || query != "ticket=tk_ws" {
		t.Fatalf("agent saw %s?%s", path, query)
	}
	if got := header.Get("Upgrade"); !strings.EqualFold(got, "websocket") {
		t.Fatalf("upgrade = %q", got)
	}
	if got := header.Get("Connection"); !strings.Contains(strings.ToLower(got), "upgrade") {
		t.Fatalf("connection = %q", got)
	}
	if header.Get("Sec-WebSocket-Key") == "" || header.Get("Sec-WebSocket-Version") != "13" {
		t.Fatalf("websocket key/version lost: %v", header)
	}
	if got := header.Get("Sec-WebSocket-Protocol"); got != "saopanel.terminal.v1" {
		t.Fatalf("subprotocol = %q", got)
	}
	for _, name := range []string{"Cookie", "Origin", "X-CSRF-Token"} {
		if v := header.Get(name); v != "" {
			t.Fatalf("%s forwarded to the agent: %q", name, v)
		}
	}
}

func TestAgentTerminalWSBridgesFramesAndHeaders(t *testing.T) {
	rec := &terminalAgentRecorder{}
	agent := newTerminalAgentServer(t, rec)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": agent.URL}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})

	conn, resp := dialPanelTerminal(t, panel, "/api/v1/terminal", "tk_ws", http.Header{
		"Cookie": {"saopanel_session=secret"},
		"Origin": {panel.URL},
	})
	if conn == nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		t.Fatalf("ws dial failed with status %d", status)
	}
	assertAgentTerminalHandshake(t, rec)

	if err := conn.WriteMessage(websocket.TextMessage, []byte("hello")); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if kind != websocket.TextMessage || string(data) != "echo:hello" {
		t.Fatalf("frame = %d %q", kind, data)
	}

	// A binary frame must cross untouched too: the proxy never parses JSON.
	payload := []byte{0x00, 0xff, 0x10, 0x7f}
	if err := conn.WriteMessage(websocket.BinaryMessage, payload); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	kind, data, err = conn.ReadMessage()
	if err != nil {
		t.Fatalf("read binary: %v", err)
	}
	if kind != websocket.BinaryMessage || string(data) != "echo:"+string(payload) {
		t.Fatalf("binary frame = %d %q", kind, data)
	}
}

func TestAgentTerminalWSExplicitNodePath(t *testing.T) {
	rec := &terminalAgentRecorder{}
	agent := newTerminalAgentServer(t, rec)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": agent.URL}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})

	conn, resp := dialPanelTerminal(t, panel, "/api/nodes/n1/v1/terminal", "tk_node", nil)
	if conn == nil {
		if resp != nil {
			_ = resp.Body.Close()
			t.Fatalf("ws dial failed with status %d", resp.StatusCode)
		}
		t.Fatal("ws dial failed")
	}
	path, query, _ := rec.seen()
	if path != "/v1/terminal" || query != "ticket=tk_node" {
		t.Fatalf("agent saw %s?%s", path, query)
	}
}

// TestAgentTerminalWSInvalidTicketMaps401To503 pins both halves of the replay
// contract: the agent spends the ticket and answers 401 terminal_ticket_invalid,
// and the BFF maps the agent's 401 to 503 because the browser session is still
// valid.
func TestAgentTerminalWSInvalidTicketMaps401To503(t *testing.T) {
	rec := &terminalAgentRecorder{
		status: http.StatusUnauthorized,
		body:   `{"ok":false,"error":{"code":"terminal_ticket_invalid","message":"ticket is invalid"}}`,
	}
	agent := newTerminalAgentServer(t, rec)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": agent.URL}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})

	conn, resp := dialPanelTerminal(t, panel, "/api/v1/terminal", "tk_spent", nil)
	if conn != nil {
		t.Fatal("spent ticket upgraded")
	}
	if resp == nil {
		t.Fatal("no handshake response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
	_, query, _ := rec.seen()
	if query != "ticket=tk_spent" {
		t.Fatalf("agent query = %q", query)
	}
}

func TestAgentTerminalWSNoHomeIs409(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})
	conn, resp := dialPanelTerminal(t, panel, "/api/v1/terminal", "tk_x", nil)
	if conn != nil {
		t.Fatal("no-home websocket upgraded")
	}
	if resp == nil {
		t.Fatal("no handshake response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want 409", resp.StatusCode)
	}
}

func TestAgentTerminalWSRequiresUpgrade(t *testing.T) {
	panel := newTerminalPanelServer(t, newProxyNodes(), &proxyBFF{})
	resp, err := http.Get(panel.URL + "/api/v1/terminal?ticket=tk_plain")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("status = %d, want 426", resp.StatusCode)
	}
}

func TestAgentTerminalWSRejectsForeignOrigin(t *testing.T) {
	rec := &terminalAgentRecorder{}
	agent := newTerminalAgentServer(t, rec)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": agent.URL}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})

	conn, resp := dialPanelTerminal(t, panel, "/api/v1/terminal", "tk_origin", http.Header{
		"Origin": {"https://evil.example"},
	})
	if conn != nil {
		t.Fatal("foreign origin upgraded")
	}
	if resp == nil {
		t.Fatal("no handshake response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if path, _, _ := rec.seen(); path != "" {
		t.Fatalf("agent was dialed for a foreign origin: %q", path)
	}
}

func TestAgentTerminalWSMethodNotAllowed(t *testing.T) {
	h := newInventoryHandler(newProxyNodes(), &proxyBFF{})
	rec := doProxy(t, h, http.MethodPost, "/api/v1/terminal?ticket=tk", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
		t.Fatalf("code = %q", code)
	}
}

func TestAgentTerminalWSUnavailableIs503(t *testing.T) {
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": "http://127.0.0.1:1"}
	panel := newTerminalPanelServer(t, nodes, &proxyBFF{})

	conn, resp := dialPanelTerminal(t, panel, "/api/v1/terminal", "tk_off", nil)
	if conn != nil {
		t.Fatal("unavailable agent upgraded")
	}
	if resp == nil {
		t.Fatal("no handshake response")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}

func TestAgentTerminalWSBFFNotWiredIs503(t *testing.T) {
	h := newInventoryHandler(newProxyNodes(), nil)
	rec := doProxy(t, h, http.MethodGet, "/api/v1/terminal?ticket=tk", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "agent_api_unavailable" {
		t.Fatalf("code = %q", code)
	}
}
