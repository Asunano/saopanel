package api

// P4a-10: the panel side of the agent terminal (plan 16 §P4a-10,
// docs/design/agent-api.md §9.14/§11.3). POST /api/v1/terminal/tickets mints a
// ticket behind terminal.open; GET /api/v1/terminal?ticket= relays the
// WebSocket byte-for-byte: the ticket is the only credential the agent needs.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/gorilla/websocket"

	"saopanel/internal/bff"
	"saopanel/internal/core/rt"
	"saopanel/pkg/agentapi"
)

const (
	agentTerminalTicketPath = "/v1/terminal/tickets"
	agentTerminalWSPath     = "/v1/terminal"
	agentTerminalOpenTool   = "terminal.open"
	// terminalWSHeadMax and terminalWSErrorMax stop a broken upstream from
	// growing the panel heap; a real handshake is a few hundred bytes.
	terminalWSHeadMax  = 64 << 10
	terminalWSErrorMax = 1 << 20
	// terminalWSDialTimeout covers connect, request write and head read; after
	// the upgrade the agent owns the idle timeout.
	terminalWSDialTimeout = 10 * time.Second
)

// terminalWSForwardHeaders are the only browser headers forwarded; no Cookie/Origin.
var terminalWSForwardHeaders = []string{
	"Upgrade", "Connection",
	"Sec-WebSocket-Key", "Sec-WebSocket-Version",
	"Sec-WebSocket-Protocol", "Sec-WebSocket-Extensions",
}

// mountAgentTerminalRoutes mounts the ticket POST and WS in both shapes.
func mountAgentTerminalRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}/v1/terminal", "/v1/terminal"} {
		r.HandleFunc(prefix, o.handleAgentTerminalWS)
		r.HandleFunc(prefix+"/tickets", o.handleAgentTerminalTicket)
	}
}

// terminalTicketBody is the flat ticket the panel returns from the agent envelope.
type terminalTicketBody struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expires_in"`
	WSPath    string `json:"ws_path"`
}

// handleAgentTerminalTicket proxies POST /v1/terminal/tickets as a 4 MiB write.
func (o Options) handleAgentTerminalTicket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only POST is supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	// A container target is a Docker write: the v1 allowlist policy has to
	// refuse it before a ticket exists, because a ticket is the only credential
	// the WebSocket needs.
	if !o.dockerTerminalTargetGate(w, r, id, addr, body) {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    http.MethodPost,
		NodeID:    id,
		Path:      agentTerminalTicketPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: agentTerminalOpenTool,
			Risk: bff.ApprovalRiskWrite, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentTerminalTicket(w, r, id, resp)
}

// writeAgentTerminalTicket flattens a 201; otherwise the normal BFF writer runs.
func (o Options) writeAgentTerminalTicket(w http.ResponseWriter, r *http.Request, id string, resp bff.Response) {
	ticket, ok := decodeAgentTerminalTicket(resp)
	if !ok {
		o.writeAgentReadResponse(w, r, id, resp)
		return
	}
	// A ticket is a capability: no proxy or browser cache may keep it.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(ticket); err != nil {
		o.Logger.Debug("write terminal ticket", "node", id, "err", err)
	}
}

// decodeAgentTerminalTicket accepts both the agent envelope and a flat ticket.
func decodeAgentTerminalTicket(resp bff.Response) (terminalTicketBody, bool) {
	if resp.Status != http.StatusCreated || len(resp.Body) == 0 {
		return terminalTicketBody{}, false
	}
	var body struct {
		agentapi.TerminalTicket
		Data *agentapi.TerminalTicket `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return terminalTicketBody{}, false
	}
	ticket := body.TerminalTicket
	if body.Data != nil {
		ticket = *body.Data
	}
	if strings.TrimSpace(ticket.Ticket) == "" {
		return terminalTicketBody{}, false
	}
	wsPath := strings.TrimSpace(ticket.WSPath)
	if wsPath == "" {
		wsPath = agentTerminalWSPath
	}
	return terminalTicketBody{
		Ticket: ticket.Ticket, ExpiresIn: ticket.ExpiresIn, WSPath: wsPath,
	}, true
}

// handleAgentTerminalWS proxies GET /v1/terminal?ticket=; no home is an HTTP 409.
func (o Options) handleAgentTerminalWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET is supported here")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	if !terminalOriginOK(r) {
		writeError(w, http.StatusForbidden, "origin_not_allowed",
			"the websocket origin does not match the panel")
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		writeError(w, http.StatusUpgradeRequired, "upgrade_required",
			"GET /api/v1/terminal needs a WebSocket upgrade")
		return
	}
	host, err := terminalAgentHost(addr)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent address is not usable")
		return
	}
	conn, err := (&net.Dialer{Timeout: terminalWSDialTimeout}).DialContext(r.Context(), "tcp", host)
	if err != nil {
		o.Logger.Debug("terminal agent dial failed", "node", id, "err", err)
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent is not reachable")
		return
	}
	o.relayAgentTerminalWS(w, r, conn, host, id)
}

// relayAgentTerminalWS performs the raw handshake and pumps bytes after a 101.
func (o Options) relayAgentTerminalWS(w http.ResponseWriter, r *http.Request, conn net.Conn, host, id string) {
	_ = conn.SetDeadline(time.Now().Add(terminalWSDialTimeout))
	if _, err := conn.Write(terminalAgentHandshake(r, host)); err != nil {
		_ = conn.Close()
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent did not accept the WebSocket request")
		return
	}
	br := bufio.NewReader(conn)
	head, err := readHTTPResponseHead(br, terminalWSHeadMax)
	if err != nil {
		_ = conn.Close()
		o.Logger.Debug("terminal agent handshake read failed", "node", id, "err", err)
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent did not answer the WebSocket handshake")
		return
	}
	status := httpStatusOfHead(head)
	if status != http.StatusSwitchingProtocols {
		_ = conn.SetDeadline(time.Now().Add(terminalWSDialTimeout))
		defer func() { _ = conn.Close() }()
		o.writeAgentTerminalHandshakeHTTP(w, head, br, status)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	o.pumpAgentTerminalWS(w, r, conn, br, head, id)
}

// terminalAgentHandshake builds the raw request: browser WS headers, agent
// Host, no Cookie, Origin or panel agent token.
func terminalAgentHandshake(r *http.Request, host string) []byte {
	var b bytes.Buffer
	b.WriteString("GET ")
	b.WriteString(agentTerminalWSPath)
	if q := r.URL.RawQuery; q != "" {
		b.WriteByte('?')
		b.WriteString(q)
	}
	b.WriteString(" HTTP/1.1\r\nHost: ")
	b.WriteString(host)
	b.WriteString("\r\n")
	for _, name := range terminalWSForwardHeaders {
		for _, v := range r.Header.Values(name) {
			b.WriteString(name)
			b.WriteString(": ")
			b.WriteString(v)
			b.WriteString("\r\n")
		}
	}
	if rid := middleware.GetReqID(r.Context()); rid != "" {
		b.WriteString("X-Request-Id: ")
		b.WriteString(rid)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\n")
	return b.Bytes()
}

// pumpAgentTerminalWS hijacks the browser and copies bytes both ways. No frame
// is parsed; the first side to end closes both sockets.
func (o Options) pumpAgentTerminalWS(w http.ResponseWriter, r *http.Request, agent net.Conn, br *bufio.Reader, head []byte, id string) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = agent.Close()
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the panel cannot bridge a WebSocket")
		return
	}
	browser, rw, err := hijacker.Hijack()
	if err != nil {
		_ = agent.Close()
		o.Logger.Debug("terminal browser hijack failed", "err", err)
		return
	}
	// The server's ReadTimeout deadline survives Hijack; a terminal is long-lived.
	_ = browser.SetDeadline(time.Time{})
	meta := newTerminalProxyMeta(id, r, o.clientIP(r))
	o.auditTerminalOpen(meta)
	defer func() { o.auditTerminalClose(meta, "relay_closed") }()
	if _, err := rw.Writer.Write(head); err != nil {
		_ = browser.Close()
		_ = agent.Close()
		return
	}
	if err := rw.Writer.Flush(); err != nil {
		_ = browser.Close()
		_ = agent.Close()
		return
	}
	toAgent := rt.Go("api.terminal.ws.to_agent", func(context.Context) {
		_, _ = io.Copy(agent, rw.Reader)
	})
	toBrowser := rt.Go("api.terminal.ws.to_browser", func(context.Context) {
		_, _ = io.Copy(browser, br)
	})
	select {
	case <-toAgent:
	case <-toBrowser:
	}
	_ = browser.Close()
	_ = agent.Close()
	<-toAgent
	<-toBrowser
}

// writeAgentTerminalHandshakeHTTP relays a non-101 response. An agent 401 is
// the panel's 503, like every other BFF proxy: the browser session is valid,
// the agent did not accept this request.
func (o Options) writeAgentTerminalHandshakeHTTP(w http.ResponseWriter, head []byte, br *bufio.Reader, status int) {
	if status < 100 || status > 599 {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent response has no valid status")
		return
	}
	resp, err := http.ReadResponse(bufio.NewReader(io.MultiReader(bytes.NewReader(head), br)),
		&http.Request{Method: http.MethodGet})
	if err != nil {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent response could not be read")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the node agent rejected the terminal ticket")
		return
	}
	for _, name := range []string{"Content-Type", "Cache-Control", "Retry-After"} {
		if v := resp.Header.Get(name); v != "" {
			w.Header().Set(name, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, terminalWSErrorMax))
}

// terminalOriginOK validates the panel origin; the agent would compare it with
// its loopback Host, so the proxy checks it and omits Origin upstream.
func terminalOriginOK(r *http.Request) bool {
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

// terminalAgentHost extracts the dialable host from the registry's loopback
// http address; this is the second check before opening a raw TCP connection.
func terminalAgentHost(addr string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(addr))
	if err != nil || u.Scheme != "http" || u.User != nil {
		return "", fmt.Errorf("terminal agent address is not a loopback http origin")
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Host == "" {
		return "", fmt.Errorf("terminal agent address must be a bare origin")
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return u.Host, nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("terminal agent address is not loopback")
	}
	return u.Host, nil
}

// readHTTPResponseHead reads one head, byte by byte, and leaves frame bytes in
// br; bufio read-ahead is harmless because io.Copy(br) starts after the head.
func readHTTPResponseHead(br *bufio.Reader, limit int) ([]byte, error) {
	head := make([]byte, 0, 256)
	for {
		b, err := br.ReadByte()
		if err != nil {
			return nil, err
		}
		head = append(head, b)
		if len(head) > limit {
			return nil, fmt.Errorf("terminal agent response head exceeds %d bytes", limit)
		}
		if bytes.HasSuffix(head, []byte("\r\n\r\n")) || bytes.HasSuffix(head, []byte("\n\n")) {
			return head, nil
		}
	}
}

// httpStatusOfHead parses the status code from an HTTP response head.
func httpStatusOfHead(head []byte) int {
	line := head
	if i := bytes.IndexByte(head, '\n'); i >= 0 {
		line = head[:i]
	}
	fields := bytes.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	status, err := strconv.Atoi(string(fields[1]))
	if err != nil {
		return 0
	}
	return status
}
