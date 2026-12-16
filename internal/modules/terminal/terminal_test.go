package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/pkg/protocol"
)

type fakePeer struct {
	id, node string
	opened   protocol.TerminalOpened
	events   chan protocol.TerminalEvent
	input    chan []byte
	resize   chan [2]uint16
	closed   chan string
	released atomic.Int64
	once     sync.Once
}

func newFakePeer(id, node string) *fakePeer {
	return &fakePeer{
		id: id, node: node,
		opened: protocol.TerminalOpened{ID: id, User: "root", Root: true, Shell: "/bin/sh", Cols: 80, Rows: 24},
		events: make(chan protocol.TerminalEvent, 16),
		input:  make(chan []byte, 16),
		resize: make(chan [2]uint16, 16),
		closed: make(chan string, 1),
	}
}

func (p *fakePeer) ID() string                            { return p.id }
func (p *fakePeer) NodeID() string                        { return p.node }
func (p *fakePeer) Opened() protocol.TerminalOpened       { return p.opened }
func (p *fakePeer) Events() <-chan protocol.TerminalEvent { return p.events }
func (p *fakePeer) Release(n int)                         { p.released.Add(int64(n)) }
func (p *fakePeer) Input(b []byte) error {
	p.input <- append([]byte(nil), b...)
	return nil
}
func (p *fakePeer) Resize(c, r uint16) error {
	p.resize <- [2]uint16{c, r}
	return nil
}
func (p *fakePeer) Close(reason string) error {
	p.once.Do(func() { p.closed <- reason })
	return nil
}

type fakeDialer struct {
	node    string
	nodeErr error
	openErr error
	mu      sync.Mutex
	next    int
	peers   []*fakePeer
	// last request, so a test can prove the ticket reached the dialer
	lastTarget string
	lastShell  string
	lastCwd    string
}

func (d *fakeDialer) TerminalNode(context.Context) (string, error) {
	return d.node, d.nodeErr
}

func (d *fakeDialer) DialContainerTerminal(_ context.Context, target, shell string) (Peer, error) {
	d.mu.Lock()
	d.lastTarget, d.lastShell = target, shell
	d.mu.Unlock()
	peer, err := d.DialTerminal(context.Background(), "")
	if err != nil {
		return nil, err
	}
	if p, ok := peer.(*fakePeer); ok {
		p.opened.Target = target
		p.opened.Shell = "/bin/" + shell
	}
	return peer, nil
}

func (d *fakeDialer) DialTerminal(_ context.Context, cwd string) (Peer, error) {
	if d.openErr != nil {
		return nil, d.openErr
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastCwd = cwd
	if d.next >= len(d.peers) {
		d.next++
		peer := newFakePeer(fmt.Sprintf("t%d", d.next), d.node)
		peer.opened.Cwd = cwd
		return peer, nil
	}
	p := d.peers[d.next]
	d.next++
	p.opened.Cwd = cwd
	return p, nil
}

type auditRecorder struct {
	mu   sync.Mutex
	rows []audit.Event
}

func (a *auditRecorder) Emit(_ context.Context, ev audit.Event) {
	a.mu.Lock()
	a.rows = append(a.rows, ev)
	a.mu.Unlock()
}

func (a *auditRecorder) text() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return fmt.Sprint(a.rows)
}

func testModule(t *testing.T, d Dialer) (*Module, *auditRecorder) {
	t.Helper()
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })
	m := New(Deps{})
	m.SetDialer(d)
	return m, rec
}

func roleServer(m *Module, role string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := approval.WithRole(r.Context(), role)
		ctx = approval.WithActor(ctx, "admin")
		m.HTTP().ServeHTTP(w, r.WithContext(ctx))
	}))
}

func postTicket(t *testing.T, base, cookie string) ticketResponse {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/sessions", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("ticket status = %d", res.StatusCode)
	}
	var out ticketResponse
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Ticket == "" || out.WSPath == "" || out.ExpiresIn <= 0 {
		t.Fatalf("ticket response = %#v", out)
	}
	return out
}

func dialWS(t *testing.T, base, ticket, cookie string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	url := "ws" + strings.TrimPrefix(base, "http") + "/ws?ticket=" + ticket
	h := http.Header{}
	h.Set("Cookie", sessionCookieName+"="+cookie)
	d := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	return d.Dial(url, h)
}

func readFrame(t *testing.T, conn *websocket.Conn) serverFrame {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var out serverFrame
	if err := conn.ReadJSON(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTicketIsAdminOnlySingleUseAndBound(t *testing.T) {
	m, _ := testModule(t, &fakeDialer{node: "n1"})
	admin := roleServer(m, "admin")
	defer admin.Close()
	anon := roleServer(m, "")
	defer anon.Close()

	res, err := http.Post(anon.URL+"/sessions", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("anonymous ticket status = %d", res.StatusCode)
	}

	tk := postTicket(t, admin.URL, "sess-a")
	conn, _, err := dialWS(t, admin.URL, tk.Ticket, "sess-a")
	if err != nil {
		t.Fatal(err)
	}
	if f := readFrame(t, conn); f.Type != "opened" {
		t.Fatalf("first frame = %#v", f)
	}
	conn.Close()

	if _, res, err := dialWS(t, admin.URL, tk.Ticket, "sess-a"); err == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("reused ticket = %v / %v", err, res)
	}

	tk = postTicket(t, admin.URL, "sess-b")
	if _, res, err := dialWS(t, admin.URL, tk.Ticket, "other"); err == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong session = %v / %v", err, res)
	}
}

func TestTicketExpiresAndBindsIP(t *testing.T) {
	now := time.Now()
	m, _ := testModule(t, &fakeDialer{node: "n1"})
	m.deps.Now = func() time.Time { return now }
	admin := roleServer(m, "admin")
	defer admin.Close()

	req := httptest.NewRequest(http.MethodPost, "/sessions", nil)
	req.RemoteAddr = "203.0.113.9:5555"
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "sess"})
	token, _, err := m.mintTicket(req, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, res, err := dialWS(t, admin.URL, token, "sess"); err == nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong IP = %v / %v", err, res)
	}

	req.RemoteAddr = "127.0.0.1:5555"
	token, _, err = m.mintTicket(req, "")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	if _, ok := m.consumeTicket(token, req); ok {
		t.Fatal("expired ticket was accepted")
	}
}

func TestAgentUnavailableAndAdminGate(t *testing.T) {
	m, _ := testModule(t, &fakeDialer{nodeErr: fmt.Errorf("no node")})
	admin := roleServer(m, "admin")
	defer admin.Close()
	tk := postTicket(t, admin.URL, "sess")
	if _, res, err := dialWS(t, admin.URL, tk.Ticket, "sess"); err == nil || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline agent = %v / %v", err, res)
	}

	m2, _ := testModule(t, &fakeDialer{node: "n1"})
	viewer := roleServer(m2, "viewer")
	defer viewer.Close()
	if res, err := http.Post(viewer.URL+"/sessions", "application/json", nil); err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer ticket = %v / %v", err, res)
	}
}

func TestWebSocketBridgesInputOutputAndAudit(t *testing.T) {
	peer := newFakePeer("t1", "n1")
	m, rec := testModule(t, &fakeDialer{node: "n1", peers: []*fakePeer{peer}})
	admin := roleServer(m, "admin")
	defer admin.Close()
	tk := postTicket(t, admin.URL, "sess")
	conn, _, err := dialWS(t, admin.URL, tk.Ticket, "sess")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if f := readFrame(t, conn); f.Type != "opened" || f.User != "root" || !f.Root {
		t.Fatalf("opened = %#v", f)
	}

	peer.events <- protocol.TerminalEvent{Type: "output", Data: []byte("SECRET-OUTPUT")}
	out := readFrame(t, conn)
	if out.Type != "output" || string(out.Data) != "SECRET-OUTPUT" {
		t.Fatalf("output = %#v", out)
	}
	if peer.released.Load() != int64(len("SECRET-OUTPUT")) {
		t.Fatalf("released = %d", peer.released.Load())
	}

	input := base64.StdEncoding.EncodeToString([]byte("SECRET-COMMAND"))
	if err := conn.WriteJSON(clientFrame{Type: "input", Data: input}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-peer.input:
		if string(got) != "SECRET-COMMAND" {
			t.Fatalf("input = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("input was not forwarded")
	}

	if err := conn.WriteJSON(clientFrame{Type: "resize", Cols: 120, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-peer.resize:
		if got != [2]uint16{120, 40} {
			t.Fatalf("resize = %#v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("resize was not forwarded")
	}
	peer.events <- protocol.TerminalEvent{Type: "exit", ExitCode: 0, Reason: "shell_exit"}
	if f := readFrame(t, conn); f.Type != "exit" {
		t.Fatalf("final = %#v", f)
	}
	waitAudit(t, rec, "terminal.close")
	text := rec.text()
	for _, leak := range []string{tk.Ticket, "SECRET-OUTPUT", "SECRET-COMMAND"} {
		if strings.Contains(text, leak) {
			t.Fatalf("audit leaked %q: %s", leak, text)
		}
	}
}

func TestPerNodeTerminalLimit(t *testing.T) {
	m, _ := testModule(t, &fakeDialer{node: "n1"})
	admin := roleServer(m, "admin")
	defer admin.Close()
	var conns []*websocket.Conn
	for i := 0; i < 2; i++ {
		tk := postTicket(t, admin.URL, "sess")
		conn, _, err := dialWS(t, admin.URL, tk.Ticket, "sess")
		if err != nil {
			t.Fatal(err)
		}
		if f := readFrame(t, conn); f.Type != "opened" {
			t.Fatalf("open %d = %#v", i, f)
		}
		conns = append(conns, conn)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	tk := postTicket(t, admin.URL, "sess")
	if _, res, err := dialWS(t, admin.URL, tk.Ticket, "sess"); err == nil || res.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("third terminal = %v / %v", err, res)
	}
}

func TestIdleTimerClosesBrowserSession(t *testing.T) {
	peer := newFakePeer("t1", "n1")
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(audit.NewLogSink(nil)) })
	m := New(Deps{Idle: 100 * time.Millisecond, Lifetime: time.Minute})
	m.SetDialer(&fakeDialer{node: "n1", peers: []*fakePeer{peer}})
	admin := roleServer(m, "admin")
	defer admin.Close()
	tk := postTicket(t, admin.URL, "sess")
	conn, _, err := dialWS(t, admin.URL, tk.Ticket, "sess")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if f := readFrame(t, conn); f.Type != "opened" {
		t.Fatalf("opened = %#v", f)
	}
	if f := readFrame(t, conn); f.Type != "exit" || f.Reason != "idle_timeout" {
		t.Fatalf("idle frame = %#v", f)
	}
	waitAudit(t, rec, "terminal.close")
}

func waitAudit(t *testing.T, rec *auditRecorder, event string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rec.mu.Lock()
		for _, row := range rec.rows {
			if row.Event == event {
				rec.mu.Unlock()
				return
			}
		}
		rec.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("audit event %s not emitted", event)
}
