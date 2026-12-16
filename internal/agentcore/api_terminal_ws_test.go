package agentcore

// P4a-10 WebSocket tests: the pre-bearer ticket check, the one-time and expiry
// rules, and the frame bridge over a fake terminal backend. The real PTY
// variant at the bottom is skipped where a shell or a PTY is unavailable.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// fakeTerminalBackend records every manager call and answers with the frames a
// real manager would send: opened + one output on open, an echo output on
// input, and exit on close. fail replaces the open with an error frame.
type fakeTerminalBackend struct {
	mu      sync.Mutex
	out     chan<- protocol.Frame
	opened  protocol.TerminalOpen
	inputs  [][]byte
	resizes [][2]uint16
	closes  []string
	fail    bool
}

func (f *fakeTerminalBackend) handleOpen(_ context.Context, out chan<- protocol.Frame,
	req protocol.TerminalOpen) {
	f.mu.Lock()
	f.out, f.opened = out, req
	f.mu.Unlock()
	if f.fail {
		_ = f.send(protocol.Frame{Type: protocol.TypeTerminalError, ID: req.ID,
			TerminalError: &protocol.TerminalError{ID: req.ID, Code: "terminal_limit", Msg: "no slot"}})
		return
	}
	_ = f.send(protocol.Frame{Type: protocol.TypeTerminalOpened, ID: req.ID,
		TerminalOpened: &protocol.TerminalOpened{ID: req.ID, User: "tester", Root: true,
			Shell: "bash", Cols: req.Cols, Rows: req.Rows, Target: req.Target, Cwd: req.Cwd}})
	_ = f.send(protocol.Frame{Type: protocol.TypeTerminalOutput, ID: req.ID,
		TerminalOutput: &protocol.TerminalOutput{ID: req.ID, Data: []byte("hello")}})
}

func (f *fakeTerminalBackend) openRequest() protocol.TerminalOpen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opened
}

func (f *fakeTerminalBackend) calls() ([][]byte, [][2]uint16, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inputs := append([][]byte(nil), f.inputs...)
	resizes := append([][2]uint16(nil), f.resizes...)
	closes := append([]string(nil), f.closes...)
	return inputs, resizes, closes
}

func (f *fakeTerminalBackend) send(frame protocol.Frame) bool {
	f.mu.Lock()
	out := f.out
	f.mu.Unlock()
	if out == nil {
		return false
	}
	out <- frame
	return true
}

func (f *fakeTerminalBackend) input(_ string, data []byte) {
	f.mu.Lock()
	f.inputs = append(f.inputs, append([]byte(nil), data...))
	out := f.out
	f.mu.Unlock()
	if out != nil {
		out <- protocol.Frame{Type: protocol.TypeTerminalOutput,
			TerminalOutput: &protocol.TerminalOutput{Data: append([]byte("echo:"), data...)}}
	}
}

func (f *fakeTerminalBackend) resize(_ string, cols, rows uint16) {
	f.mu.Lock()
	f.resizes = append(f.resizes, [2]uint16{cols, rows})
	f.mu.Unlock()
}

func (f *fakeTerminalBackend) close(_ string, reason string) {
	f.mu.Lock()
	f.closes = append(f.closes, reason)
	out := f.out
	f.mu.Unlock()
	if out != nil {
		out <- protocol.Frame{Type: protocol.TypeTerminalExit,
			TerminalExit: &protocol.TerminalExit{Code: 0, Reason: reason}}
	}
}

func newTerminalWSTestServer(t *testing.T, backend terminalBackend) (*APIServer, *apiTestClock, *httptest.Server) {
	t.Helper()
	s, clock := newTestAPIServer(t, APIOptions{})
	s.terminals = backend
	hs := httptest.NewServer(s)
	t.Cleanup(hs.Close)
	return s, clock, hs
}

func mintTerminalTicket(t *testing.T, s *APIServer, target, shell, cwd string, cols, rows uint16) string {
	t.Helper()
	ticket, _, err := s.tickets.mint(target, shell, cwd, cols, rows)
	if err != nil {
		t.Fatalf("mint ticket: %v", err)
	}
	return ticket
}

func terminalWSURL(hs *httptest.Server, ticket string) string {
	return "ws" + strings.TrimPrefix(hs.URL, "http") + apiPathTerminalWS +
		"?" + url.Values{"ticket": {ticket}}.Encode()
}

func dialTerminalWS(t *testing.T, hs *httptest.Server, ticket string) *websocket.Conn {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial(terminalWSURL(hs, ticket), nil)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		t.Fatalf("dial terminal: %v", err)
	}
	return conn
}

// expectTerminalDialStatus asserts the upgrade was refused with status. The
// failed handshake returns an HTTP response whose body must be closed.
func expectTerminalDialStatus(t *testing.T, hs *httptest.Server, ticket string, status int) {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial(terminalWSURL(hs, ticket), nil)
	if err == nil {
		conn.Close()
		t.Fatalf("dial succeeded, want HTTP %d", status)
	}
	if resp == nil {
		t.Fatalf("handshake error without a response: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != status {
		t.Fatalf("handshake status = %d, want %d", resp.StatusCode, status)
	}
}

func TestTerminalWSRoutingWithoutTicket(t *testing.T) {
	backend := &fakeTerminalBackend{}
	s, clock, hs := newTerminalWSTestServer(t, backend)

	// A non-GET method is 405 before the ticket lookup.
	post := apiDo(t, s, http.MethodPost, apiPathTerminalWS, "", "")
	wantAPIError(t, post, http.StatusMethodNotAllowed, "method_not_allowed")

	// Missing and unknown tickets are 401 without a bearer.
	missing := apiDo(t, s, http.MethodGet, apiPathTerminalWS, "", "")
	wantAPIError(t, missing, http.StatusUnauthorized, "terminal_ticket_invalid")
	expectTerminalDialStatus(t, hs, "not-a-ticket", http.StatusUnauthorized)

	// A good ticket on a plain HTTP GET is 426 and is spent by the probe.
	ticket := mintTerminalTicket(t, s, "", "", "", 0, 0)
	plain := apiDo(t, s, http.MethodGet, apiPathTerminalWS+"?ticket="+url.QueryEscape(ticket), "", "")
	wantAPIError(t, plain, http.StatusUpgradeRequired, "upgrade_required")
	expectTerminalDialStatus(t, hs, ticket, http.StatusUnauthorized)

	// An expired ticket is refused at the upgrade.
	expired := mintTerminalTicket(t, s, "", "", "", 0, 0)
	clock.at = clock.at.Add(terminalTicketTTL + time.Second)
	expectTerminalDialStatus(t, hs, expired, http.StatusUnauthorized)
}

func TestTerminalWSTicketOnce(t *testing.T) {
	backend := &fakeTerminalBackend{}
	s, _, hs := newTerminalWSTestServer(t, backend)
	ticket := mintTerminalTicket(t, s, "", "", "", 0, 0)

	conn := dialTerminalWS(t, hs, ticket)
	conn.Close()
	expectTerminalDialStatus(t, hs, ticket, http.StatusUnauthorized)
}

func TestTerminalWSTicketCarriesCwd(t *testing.T) {
	backend := &fakeTerminalBackend{}
	s, _, hs := newTerminalWSTestServer(t, backend)
	cwd := t.TempDir()

	conn := dialTerminalWS(t, hs, mintTerminalTicket(t, s, "", "", cwd, 0, 0))
	defer conn.Close()
	opened := readTerminalWS(t, conn, agentapi.TerminalMessageOpened)
	if opened.Cwd != cwd {
		t.Fatalf("opened cwd = %q, want %q", opened.Cwd, cwd)
	}
	if req := backend.openRequest(); req.Cwd != cwd || req.Target != "" {
		t.Fatalf("open request = %+v, want host cwd %q", req, cwd)
	}
}

func TestTerminalWSBridgeOpenedFramesClose(t *testing.T) {
	backend := &fakeTerminalBackend{}
	s, _, hs := newTerminalWSTestServer(t, backend)
	ticket := mintTerminalTicket(t, s, "web-1", "bash", "", 120, 32)

	conn := dialTerminalWS(t, hs, ticket)
	defer conn.Close()

	opened := readTerminalWS(t, conn, agentapi.TerminalMessageOpened)
	if opened.User != "tester" || !opened.Root || opened.Shell != "bash" ||
		opened.Cols != 120 || opened.Rows != 32 || opened.Target != "web-1" {
		t.Fatalf("opened frame = %+v", opened)
	}
	openReq := backend.openRequest()
	if !strings.HasPrefix(openReq.ID, "ws_") ||
		openReq.Target != "web-1" || openReq.Shell != "bash" {
		t.Fatalf("open request = %+v", openReq)
	}
	if out := readTerminalOutput(t, conn, "hello"); string(out) != "hello" {
		t.Fatalf("first output = %q", out)
	}

	if err := conn.WriteJSON(agentapi.TerminalWSClient{
		Type: agentapi.TerminalMessageInput, Data: []byte("ls\n")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	if out := readTerminalOutput(t, conn, "echo:ls\n"); !bytes.Contains(out, []byte("echo:ls\n")) {
		t.Fatalf("echo output = %q", out)
	}
	if err := conn.WriteJSON(agentapi.TerminalWSClient{
		Type: agentapi.TerminalMessageResize, Cols: 100, Rows: 40}); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	if err := conn.WriteJSON(agentapi.TerminalWSClient{
		Type: agentapi.TerminalMessageClose, Reason: "user_done"}); err != nil {
		t.Fatalf("write close: %v", err)
	}
	exit := readTerminalWS(t, conn, agentapi.TerminalMessageExit)
	if codeNumber(t, exit.Code) != 0 || exit.Reason != "user_done" {
		t.Fatalf("exit frame = %+v (code %s)", exit, exit.Code)
	}

	inputs, resizes, closes := backend.calls()
	if len(inputs) != 1 || string(inputs[0]) != "ls\n" {
		t.Fatalf("inputs = %q", inputs)
	}
	if len(resizes) != 1 || resizes[0] != [2]uint16{100, 40} {
		t.Fatalf("resizes = %v", resizes)
	}
	if len(closes) != 1 || closes[0] != "user_done" {
		t.Fatalf("closes = %v", closes)
	}
}

func TestTerminalWSBridgeErrorFrame(t *testing.T) {
	backend := &fakeTerminalBackend{fail: true}
	s, _, hs := newTerminalWSTestServer(t, backend)
	conn := dialTerminalWS(t, hs, mintTerminalTicket(t, s, "", "", "", 0, 0))
	defer conn.Close()

	frame := readTerminalWS(t, conn, agentapi.TerminalMessageError)
	if string(frame.Code) != `"terminal_limit"` || frame.Message != "no slot" {
		t.Fatalf("error frame = %+v (code %s)", frame, frame.Code)
	}
}

func TestTerminalWSRealShell(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the PTY path is Linux-only")
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh on this host")
	}
	mgr := newTerminalManager(Options{TerminalShell: "/bin/sh",
		TerminalIdle: 2 * time.Minute, TerminalLifetime: 5 * time.Minute})
	s, _, hs := newTerminalWSTestServer(t, mgr)
	conn := dialTerminalWS(t, hs, mintTerminalTicket(t, s, "", "", "", 80, 24))
	defer conn.Close()

	first := readTerminalMessage(t, conn)
	if first.Type == agentapi.TerminalMessageError {
		t.Skipf("PTY unavailable on this host: code %s", first.Code)
	}
	if first.Type != agentapi.TerminalMessageOpened {
		t.Fatalf("first frame = %+v, want opened", first)
	}
	if err := conn.WriteJSON(agentapi.TerminalWSClient{
		Type: agentapi.TerminalMessageInput, Data: []byte("echo __SAOPANEL_WS_OK__\n")}); err != nil {
		t.Fatalf("write input: %v", err)
	}
	readTerminalOutput(t, conn, "__SAOPANEL_WS_OK__")

	if err := conn.WriteJSON(agentapi.TerminalWSClient{
		Type: agentapi.TerminalMessageClose, Reason: "test_done"}); err != nil {
		t.Fatalf("write close: %v", err)
	}
	exit := readTerminalWS(t, conn, agentapi.TerminalMessageExit)
	if exit.Reason != "test_done" {
		t.Fatalf("exit reason = %q", exit.Reason)
	}
}

// terminalTestMessage accepts every server frame: Code is raw because exit
// carries an int and error a string.
type terminalTestMessage struct {
	Type    string          `json:"type"`
	User    string          `json:"user"`
	Root    bool            `json:"root"`
	Shell   string          `json:"shell"`
	Cols    uint16          `json:"cols"`
	Rows    uint16          `json:"rows"`
	Target  string          `json:"target"`
	Cwd     string          `json:"cwd"`
	Data    []byte          `json:"data"`
	Code    json.RawMessage `json:"code"`
	Reason  string          `json:"reason"`
	Message string          `json:"message"`
}

func readTerminalMessage(t *testing.T, conn *websocket.Conn) terminalTestMessage {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var m terminalTestMessage
	if err := conn.ReadJSON(&m); err != nil {
		t.Fatalf("read terminal frame: %v", err)
	}
	return m
}

func readTerminalWS(t *testing.T, conn *websocket.Conn, want string) terminalTestMessage {
	t.Helper()
	for i := 0; i < 64; i++ {
		m := readTerminalMessage(t, conn)
		if m.Type == want {
			return m
		}
		if m.Type == agentapi.TerminalMessageError {
			t.Fatalf("unexpected error frame: %+v", m)
		}
		if m.Type == agentapi.TerminalMessageExit && want != agentapi.TerminalMessageExit {
			t.Fatalf("exit before %q: %+v", want, m)
		}
	}
	t.Fatalf("no %q frame", want)
	return terminalTestMessage{}
}

func readTerminalOutput(t *testing.T, conn *websocket.Conn, marker string) []byte {
	t.Helper()
	var all []byte
	for i := 0; i < 64; i++ {
		m := readTerminalWS(t, conn, agentapi.TerminalMessageOutput)
		all = append(all, m.Data...)
		if bytes.Contains(all, []byte(marker)) {
			return all
		}
	}
	t.Fatalf("output never contained %q", marker)
	return nil
}

func codeNumber(t *testing.T, raw json.RawMessage) int {
	t.Helper()
	var code int
	if err := json.Unmarshal(raw, &code); err != nil {
		t.Fatalf("code %s is not a number: %v", raw, err)
	}
	return code
}
