package api

// P9-4 external SSH terminal: one-use ticket plus a browser WebSocket. The
// panel process holds the SSH client (an external host has no agent), and the
// bridge is frame-compatible with the node terminal so the same browser hook
// renders both targets.

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/sshtargets"
)

const (
	sshTerminalIdle      = 10 * time.Minute
	sshTerminalLifetime  = 30 * time.Minute
	sshTerminalPing      = 25 * time.Second
	sshTerminalReadTTL   = 70 * time.Second
	sshTerminalWriteTTL  = 10 * time.Second
	sshTerminalFinalWait = 2 * time.Second
	sshTerminalReadLimit = 64 << 10
	sshTerminalInputMax  = 32 << 10
	sshTerminalQueue     = 64
	sshTicketWSPath      = "/api/v1/ssh-targets/ws"
)

func (o Options) handleSSHTargetTicket(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	var req sshTicketRequest
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
			return
		}
	}
	cols, rows := sshTerminalSize(req.Cols, req.Rows)
	token, expires, err := svc.MintTicket(r.Context(), chi.URLParam(r, "id"),
		actorName(r), o.clientIP(r), cols, rows)
	if err != nil {
		o.writeSSHTargetError(w, "ticket", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	writeJSON(w, http.StatusCreated, sshTicketBody{
		Ticket: token, ExpiresIn: int(time.Until(expires).Seconds()), WSPath: sshTicketWSPath,
	})
}

func (o Options) handleSSHTargetWS(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	actor, ip := actorName(r), o.clientIP(r)
	tk, err := svc.ConsumeTicket(r.URL.Query().Get("ticket"), actor, ip)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "ssh_terminal_ticket_invalid",
			"the SSH terminal ticket is invalid, expired or already used")
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		writeError(w, http.StatusUpgradeRequired, "upgrade_required",
			"GET /api/v1/ssh-targets/ws needs a WebSocket upgrade")
		return
	}
	if !terminalOriginOK(r) {
		writeError(w, http.StatusForbidden, "origin_not_allowed",
			"the websocket origin does not match the panel")
		return
	}
	conn, err := apiTerminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		o.Logger.Debug("ssh terminal upgrade failed", "err", err)
		return
	}
	sess, err := svc.OpenSession(r.Context(), tk.TargetID, actor, ip, tk.Cols, tk.Rows)
	if err != nil {
		writeSSHOpenError(conn, err)
		_ = conn.Close()
		audit.Emit(r.Context(), audit.Event{Event: "ssh.terminal.open_failed", Module: moduleSSH,
			Actor: actor, Extra: map[string]any{"target_id": tk.TargetID, "remote": ip}})
		return
	}
	newSSHBridge(conn, sess, actor, ip, tk.Cols, tk.Rows).serve()
}

var apiTerminalUpgrader = websocket.Upgrader{
	HandshakeTimeout: 10 * time.Second,
	ReadBufferSize:   4096,
	WriteBufferSize:  4096,
	CheckOrigin:      terminalOriginOK,
}

func writeSSHOpenError(conn *websocket.Conn, err error) {
	frame := sshServerFrame{Type: "error", Code: "ssh_open_failed",
		Message: "cannot open the SSH terminal"}
	switch {
	case errors.Is(err, sshtargets.ErrAuthFailed):
		frame.Code, frame.Message = "ssh_target_auth_failed", "the SSH server rejected the credential"
	case errors.Is(err, sshtargets.ErrUnreachable):
		frame.Code, frame.Message = "ssh_target_unreachable", "the SSH target is not reachable"
	case errors.Is(err, sshtargets.ErrHostKeyMismatch):
		frame.Code, frame.Message = "ssh_target_host_key_mismatch",
			"the host key does not match the confirmed fingerprint"
	case errors.Is(err, sshtargets.ErrHostKeyUnconfirmed):
		frame.Code, frame.Message = "ssh_target_host_key_unconfirmed", "the host key is not confirmed"
	case errors.Is(err, sshtargets.ErrLimit):
		frame.Code, frame.Message = "ssh_target_limit",
			"this target already has the maximum number of terminals"
	}
	_ = conn.SetWriteDeadline(time.Now().Add(sshTerminalWriteTTL))
	_ = conn.WriteJSON(frame)
}

func sshTerminalSize(cols, rows uint16) (uint16, uint16) {
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	if cols < 20 {
		cols = 20
	}
	if cols > 500 {
		cols = 500
	}
	if rows < 5 {
		rows = 5
	}
	if rows > 300 {
		rows = 300
	}
	return cols, rows
}
