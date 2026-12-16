package agentcore

// P4a-10: the terminal ticket and WebSocket surface (docs/design/agent-api.md
// §9.14, §11.3).
//
// Served here: POST /v1/terminal/tickets mints a one-time 60s ticket behind the
// usual bearer + approval (terminal.open, write), and GET /v1/terminal?ticket=
// upgrades it to a WebSocket. The upgrade is the one route that authenticates
// with the ticket instead of the bearer, because a browser WebSocket cannot
// carry a header; it is checked in ServeHTTP before the bearer path.
//
// The bridge shares the existing terminalManager with the legacy panel link:
// open/input/resize/close are the same four calls agent.go makes for terminal
// frames, so the 2/node limit cannot be bypassed by opening one of each. Only
// the JSON envelope differs: the agentcore protocol frames are translated to
// the agentapi.TerminalWS* control messages below.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/rt"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathTerminalTickets = "/v1/terminal/tickets"
	apiPathTerminalWS      = "/v1/terminal"

	// terminalTicketBodyMax bounds the optional open request body (target,
	// shell, cols, rows); it is far below the 1 MiB request bound.
	terminalTicketBodyMax = 64 << 10

	// The WS timers. A browser tab may legitimately be silent for minutes, so
	// silence is measured by pongs, not by data frames: the writer pings every
	// ping period and the pong handler pushes the read deadline forward.
	// The five-minute read deadline is the floor the contract asks for.
	terminalWSReadTimeout  = 5 * time.Minute
	terminalWSPingPeriod   = 30 * time.Second
	terminalWSWriteTimeout = 10 * time.Second
	// cleanup may spend hangup+terminate+kill grace (~7s) before the shell
	// group is gone and the exit frame exists, so the writer gets that long.
	terminalWSCloseGrace = 8 * time.Second
	terminalWSMaxMessage = 1 << 20
	terminalWSFrameQueue = 64
)

// terminalBackend is the smallest terminal-manager surface the bridge needs.
// *terminalManager satisfies it in production; a test substitutes a fake to pin
// the frame translation without spawning a shell.
type terminalBackend interface {
	handleOpen(ctx context.Context, out chan<- protocol.Frame, req protocol.TerminalOpen)
	input(id string, data []byte)
	resize(id string, cols, rows uint16)
	close(id, reason string)
}

// terminalWSUpgrader is the WebSocket handshake. Origin is checked against
// Host when present: a browser page on another site must not spend a ticket
// even if it can read the URL. An empty Origin is the BFF's Go client.
var terminalWSUpgrader = websocket.Upgrader{
	HandshakeTimeout: 10 * time.Second,
	ReadBufferSize:   4096,
	WriteBufferSize:  4096,
	CheckOrigin:      terminalOriginOK,
}

func terminalOriginOK(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	host := strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://")
	return strings.EqualFold(host, r.Host)
}

// init registers the mint route with runWrite's method table.
func init() {
	writeToolMethod[apiToolTerminalOpen] = http.MethodPost
}

// routeTerminalTicket owns POST /v1/terminal/tickets. The route is reached only
// after bearer auth; runWrite adds the method gate, idempotency and the
// terminal.open approval.
func (s *APIServer) routeTerminalTicket(w http.ResponseWriter, r *http.Request, rid string) {
	if s.tickets == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "terminal_unavailable",
			"the terminal ticket store is not configured on this node", rid)
		return
	}
	s.runWrite(w, r, apiToolTerminalOpen, rid, s.handleTerminalTicket)
}

// handleTerminalTicket parses the optional open request and mints one ticket.
// A ticket is a capability, so the response is no-store and no-referrer; the
// secret must never be cached by a proxy or leaked in a referrer header.
func (s *APIServer) handleTerminalTicket(w http.ResponseWriter, r *http.Request, rid string) {
	var req agentapi.TerminalTicketRequest
	body, ok := terminalTicketBody(w, r, rid)
	if !ok {
		return
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeAPIFieldError(w, rid, "body", "the ticket request body must be a JSON object")
			return
		}
	}
	ticket, _, err := s.tickets.mint(req.Target, req.Shell, req.Cwd, req.Cols, req.Rows)
	if err != nil {
		s.log.Error("agent api: mint terminal ticket", "err", err, "request_id", rid)
		writeAPIError(w, http.StatusInternalServerError, "terminal_ticket_failed",
			"cannot create a terminal ticket", rid)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{OK: true, Data: agentapi.TerminalTicket{
		Ticket:    ticket,
		ExpiresIn: int(terminalTicketTTL / time.Second),
		WSPath:    apiPathTerminalWS,
	}, RequestID: rid})
}

// terminalTicketBody reads the small JSON body. Approval already buffered and
// restored it on a real gate; a disabled gate hands the raw stream here, so
// the read and the bound live in one place.
func terminalTicketBody(w http.ResponseWriter, r *http.Request, rid string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, terminalTicketBodyMax+1))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot read request body", rid)
		return nil, false
	}
	if len(body) > terminalTicketBodyMax {
		writePayloadTooLarge(w, rid, "the ticket request body is larger than 64 KiB")
		return nil, false
	}
	return body, true
}

// handleTerminalWS is the pre-bearer branch for GET /v1/terminal. The ticket is
// checked before the upgrade so a plain HTTP probe with a bad or spent secret
// is 401, not 426; a good ticket on a non-upgrade request is 426. The ticket is
// spent even when the upgrade fails, which is the "one upgrade attempt" rule.
func (s *APIServer) handleTerminalWS(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, rid, http.MethodGet)
		return
	}
	if s.tickets == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "terminal_unavailable",
			"the terminal ticket store is not configured on this node", rid)
		return
	}
	tk, ok := s.tickets.consume(r.URL.Query().Get("ticket"))
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "terminal_ticket_invalid",
			"terminal ticket is invalid, expired or already used", rid)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		writeAPIError(w, http.StatusUpgradeRequired, "upgrade_required",
			"GET /v1/terminal needs a WebSocket upgrade", rid)
		return
	}
	if s.terminals == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "terminal_unavailable",
			"the terminal backend is not wired on this node", rid)
		return
	}
	id, err := newTerminalWSID()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot allocate a terminal id", rid)
		return
	}
	conn, err := terminalWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		s.log.Warn("agent api: terminal upgrade failed", "err", err, "request_id", rid)
		return
	}
	sess := newTerminalWSSession(s, conn, id, tk)
	sess.serve()
}

// newTerminalWSID makes the id the terminal manager keys on. It must match
// terminalIDRE (alnum, underscore, dash) and never come from the ticket.
func newTerminalWSID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "ws_" + hex.EncodeToString(raw[:]), nil
}

// terminalWSSession is one upgraded browser terminal. readDone and writeDone
// are owned by their loops; serve is the only closer of the socket.
type terminalWSSession struct {
	server *APIServer
	conn   *websocket.Conn
	id     string
	req    protocol.TerminalOpen
	out    chan protocol.Frame
	ctx    context.Context
	cancel context.CancelFunc

	// closeReason is written by readLoop before it closes readDone and read by
	// serve after that close, so the channel is the synchronisation.
	closeReason string
	readDone    chan struct{}
	writeDone   chan struct{}
}

func newTerminalWSSession(s *APIServer, conn *websocket.Conn, id string,
	tk terminalTicket) *terminalWSSession {
	ctx, cancel := context.WithCancel(context.Background())
	return &terminalWSSession{
		server: s, conn: conn, id: id,
		req: protocol.TerminalOpen{ID: id, Cols: tk.cols, Rows: tk.rows,
			Target: tk.target, Shell: tk.shell, Cwd: tk.cwd},
		out:       make(chan protocol.Frame, terminalWSFrameQueue),
		ctx:       ctx,
		cancel:    cancel,
		readDone:  make(chan struct{}),
		writeDone: make(chan struct{}),
	}
}

// serve runs the two pumps and the terminal. On a client close it first asks
// the terminal to stop and gives the writer a short grace to deliver the exit
// frame; on a natural exit the writer is already the reason to hang up.
func (sess *terminalWSSession) serve() {
	defer sess.cancel()
	defer sess.conn.Close()
	rt.Go("agent.api.terminal.read."+sess.id, func(context.Context) { sess.readLoop() })
	rt.Go("agent.api.terminal.write."+sess.id, func(context.Context) { sess.writeLoop() })
	sess.server.terminals.handleOpen(sess.ctx, sess.out, sess.req)
	select {
	case <-sess.readDone:
		sess.server.terminals.close(sess.id, sess.reasonOr("connection_closed"))
		select {
		case <-sess.writeDone:
		case <-time.After(terminalWSCloseGrace):
		}
	case <-sess.writeDone:
		// A failed write or a natural exit: close is a no-op once the
		// manager has finished, and the only cleanup if the socket died.
		sess.server.terminals.close(sess.id, "connection_closed")
	}
}

func (sess *terminalWSSession) reasonOr(fallback string) string {
	if strings.TrimSpace(sess.closeReason) != "" {
		return strings.TrimSpace(sess.closeReason)
	}
	return fallback
}

// readLoop turns text control frames into manager calls and binary frames into
// raw PTY input. The deadline is refreshed by every pong, so the writer's ping
// is the heartbeat and a half-open NAT mapping dies inside five minutes.
func (sess *terminalWSSession) readLoop() {
	defer close(sess.readDone)
	conn := sess.conn
	conn.SetReadLimit(terminalWSMaxMessage)
	_ = conn.SetReadDeadline(time.Now().Add(terminalWSReadTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(terminalWSReadTimeout))
	})
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind == websocket.BinaryMessage {
			sess.server.terminals.input(sess.id, data)
			continue
		}
		if kind == websocket.TextMessage && !sess.handleControl(data) {
			return
		}
	}
}

// handleControl applies one client JSON frame. Unknown types are ignored so a
// newer client does not break this build; a malformed frame is ignored too
// rather than echoed, because the terminal itself has not failed.
func (sess *terminalWSSession) handleControl(data []byte) bool {
	var msg agentapi.TerminalWSClient
	if err := json.Unmarshal(data, &msg); err != nil {
		return true
	}
	switch msg.Type {
	case agentapi.TerminalMessageInput:
		sess.server.terminals.input(sess.id, msg.Data)
	case agentapi.TerminalMessageResize:
		sess.server.terminals.resize(sess.id, msg.Cols, msg.Rows)
	case agentapi.TerminalMessageClose:
		sess.closeReason = msg.Reason
		return false
	}
	return true
}

// writeLoop is the socket's only data writer. Ping WriteControl is allowed
// concurrently by gorilla, but every JSON frame stays on this goroutine.
func (sess *terminalWSSession) writeLoop() {
	defer close(sess.writeDone)
	ping := time.NewTicker(terminalWSPingPeriod)
	defer ping.Stop()
	for {
		select {
		case <-sess.ctx.Done():
			return
		case <-ping.C:
			if !sess.ping() {
				return
			}
		case f := <-sess.out:
			if !sess.writeFrame(f) {
				return
			}
		}
	}
}

func (sess *terminalWSSession) ping() bool {
	deadline := time.Now().Add(terminalWSWriteTimeout)
	return sess.conn.WriteControl(websocket.PingMessage, nil, deadline) == nil
}

// writeFrame maps one agentcore protocol frame to its JSON message. Only the
// four terminal types are translated; exit and error end the writer because no
// further frame can belong to a session that has already finished.
func (sess *terminalWSSession) writeFrame(f protocol.Frame) bool {
	var msg any
	terminalEnd := false
	switch f.Type {
	case protocol.TypeTerminalOpened:
		if f.TerminalOpened == nil {
			return true
		}
		o := f.TerminalOpened
		msg = agentapi.TerminalWSOpened{Type: agentapi.TerminalMessageOpened,
			User: o.User, Root: o.Root, Shell: o.Shell, Cols: o.Cols, Rows: o.Rows,
			Target: o.Target, Cwd: o.Cwd}
	case protocol.TypeTerminalOutput:
		if f.TerminalOutput == nil {
			return true
		}
		msg = agentapi.TerminalWSOutput{Type: agentapi.TerminalMessageOutput,
			Data: f.TerminalOutput.Data}
	case protocol.TypeTerminalExit:
		if f.TerminalExit == nil {
			return true
		}
		e := f.TerminalExit
		msg = agentapi.TerminalWSExit{Type: agentapi.TerminalMessageExit,
			Code: e.Code, Reason: e.Reason}
		terminalEnd = true
	case protocol.TypeTerminalError:
		if f.TerminalError == nil {
			return true
		}
		e := f.TerminalError
		msg = agentapi.TerminalWSError{Type: agentapi.TerminalMessageError,
			Code: e.Code, Message: e.Msg}
		terminalEnd = true
	default:
		return true
	}
	if err := sess.writeJSON(msg); err != nil {
		return false
	}
	return !terminalEnd
}

func (sess *terminalWSSession) writeJSON(v any) error {
	sess.conn.SetWriteDeadline(time.Now().Add(terminalWSWriteTimeout))
	return sess.conn.WriteJSON(v)
}
