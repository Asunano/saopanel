package terminal

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
)

type ticketResponse struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expires_in"`
	WSPath    string `json:"ws_path"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorEnvelope struct {
	OK    bool      `json:"ok"`
	Error errorBody `json:"error"`
}

func (m *Module) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if approval.RoleFrom(r.Context()) != "admin" {
		writeError(w, http.StatusForbidden, "terminal_admin_required", "administrator session required")
		return
	}
	var req struct {
		Cwd string `json:"cwd"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "terminal_ticket_invalid", "invalid terminal ticket body")
			return
		}
	}
	token, expires, err := m.mintTicket(r, req.Cwd)
	if err != nil {
		m.deps.Logger.Error("terminal ticket", "err", err)
		writeError(w, http.StatusInternalServerError, "terminal_ticket_failed", "cannot create terminal ticket")
		return
	}
	writeJSON(w, http.StatusOK, ticketResponse{
		Ticket: token, ExpiresIn: int(expires.Sub(m.now()).Seconds()), WSPath: "/api/terminal/ws",
	})
}

func (m *Module) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	if approval.RoleFrom(r.Context()) != "admin" {
		writeError(w, http.StatusForbidden, "terminal_admin_required", "administrator session required")
		return
	}
	rec, ok := m.consumeTicket(r.URL.Query().Get("ticket"), r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "terminal_ticket_invalid", "terminal ticket is invalid, expired or already used")
		return
	}
	// A container ticket is checked against the docker allowlist again, here,
	// before any node resource is reserved. A refused container never reaches
	// the dialer, so the WebSocket cannot start a shell on it.
	if !m.containerAllowed(r.Context(), rec.container) {
		m.failOpen(r, "", "terminal_container_not_allowed")
		writeError(w, http.StatusForbidden, "terminal_container_not_allowed",
			"容器不在 docker.allowed_containers 白名单或 Docker 未启用，拒绝打开终端")
		return
	}
	m.serveTicket(w, r, rec)
}

// serveTicket dials the peer a spent ticket names and upgrades the browser. It
// runs only after the ticket's container passed the policy re-check.
func (m *Module) serveTicket(w http.ResponseWriter, r *http.Request, rec *ticket) {
	dialer := m.getDialer()
	if dialer == nil {
		m.failOpen(r, "", "terminal_agent_unavailable")
		writeError(w, http.StatusServiceUnavailable, "terminal_agent_unavailable", "node agent is not wired")
		return
	}
	node, err := dialer.TerminalNode(r.Context())
	if err != nil {
		m.failOpen(r, "", "terminal_agent_unavailable")
		writeError(w, http.StatusServiceUnavailable, "terminal_agent_unavailable", "node agent is offline")
		return
	}
	if !m.reserve(node) {
		m.failOpen(r, node, "terminal_limit")
		writeError(w, http.StatusTooManyRequests, "terminal_limit", "this node already has two terminals")
		return
	}
	peer, err := m.dialPeer(r, dialer, rec)
	if err != nil {
		m.release(node)
		code := errorCode(err)
		m.failOpen(r, node, code)
		writeError(w, statusForAgent(code), agentErrorCode(code), "cannot open a terminal on the node")
		return
	}
	if peer.NodeID() != node {
		_ = peer.Close("node_mismatch")
		m.release(node)
		m.failOpen(r, node, "terminal_node_mismatch")
		writeError(w, http.StatusServiceUnavailable, "terminal_agent_unavailable", "node changed while opening the terminal")
		return
	}

	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		_ = peer.Close("upgrade_failed")
		m.release(node)
		m.failOpen(r, node, "terminal_upgrade_failed")
		return
	}
	opened := peer.Opened()
	m.audit(r, "terminal.open", map[string]any{
		"node": node, "session": peer.ID(), "user": opened.User,
		"root": opened.Root, "shell": opened.Shell, "remote": clientIP(r),
		"container": rec.container,
	})
	s := newBrowserSession(m, peer, conn, opened, r)
	m.addSession(s)
	s.serve()
}

// dialPeer picks the host shell or the container exec from the ticket. The
// container name came from the docker module's allowlist check, never from the
// browser.
func (m *Module) dialPeer(r *http.Request, dialer Dialer, rec *ticket) (Peer, error) {
	if rec.container != "" {
		return dialer.DialContainerTerminal(r.Context(), rec.container, rec.shell)
	}
	return dialer.DialTerminal(r.Context(), rec.cwd)
}

func (m *Module) failOpen(r *http.Request, node, code string) {
	m.audit(r, "terminal.open_failed", map[string]any{"node": node, "code": code, "remote": clientIP(r)})
}

func (m *Module) audit(r *http.Request, event string, extra map[string]any) {
	audit.Emit(r.Context(), audit.Event{
		Event: event, Module: Name, Actor: approval.ActorFrom(r.Context()), Extra: extra,
	})
}

func errorCode(err error) string {
	if c, ok := err.(interface{ Code() string }); ok && c.Code() != "" {
		return c.Code()
	}
	return "terminal_open_failed"
}

func statusForAgent(code string) int {
	switch code {
	case "node_offline", "terminal_open_timeout", "terminal_agent_unavailable":
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadGateway
	}
}

func agentErrorCode(code string) string {
	if code == "node_offline" || code == "terminal_open_timeout" {
		return "terminal_agent_unavailable"
	}
	return "terminal_open_failed"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{OK: false, Error: errorBody{Code: code, Message: message}})
}

var terminalUpgrader = websocket.Upgrader{
	HandshakeTimeout: 10 * time.Second,
	ReadBufferSize:   1024,
	WriteBufferSize:  1024,
	CheckOrigin:      sameOrigin,
}

// sameOrigin accepts a browser only when Origin and Host agree. An empty
// Origin is a non-browser client (the E2E test); the session and one-use
// ticket are still required.
func sameOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}
