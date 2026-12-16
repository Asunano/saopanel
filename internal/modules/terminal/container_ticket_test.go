package terminal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/core/approval"
)

// containerTicketServer exposes minting over HTTP so the request carries the
// same cookie and peer address the real gateway would.
func containerTicketServer(t *testing.T, m *Module, container, shell string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := approval.WithRole(r.Context(), "admin")
		ctx = approval.WithActor(ctx, "admin")
		r = r.WithContext(ctx)
		if r.URL.Path == "/container-ticket" {
			ticket, expires, err := m.MintContainerTicket(r, container, shell)
			if err != nil {
				http.Error(w, err.Error(), http.StatusUnprocessableEntity)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ticket": ticket, "ws_path": "/ws",
				"expires_in": int(time.Until(expires).Seconds()),
			})
			return
		}
		m.HTTP().ServeHTTP(w, r)
	}))
}

func TestContainerTicketDialsContainer(t *testing.T) {
	dialer := &fakeDialer{node: "n1"}
	m, _ := testModule(t, dialer)
	// The socket re-checks the container; production wiring hands it the
	// docker module's allowlist.
	m.SetContainerPolicy(&fakeContainerPolicy{allowed: map[string]bool{"web-1": true}})
	srv := containerTicketServer(t, m, "web-1", "bash")
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/container-ticket", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "sess-c"})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Ticket string `json:"ticket"`
		WSPath string `json:"ws_path"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if body.Ticket == "" {
		t.Fatalf("no ticket: %d", res.StatusCode)
	}

	conn, _, err := dialWS(t, srv.URL, body.Ticket, "sess-c")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	frame := readFrame(t, conn)
	if frame.Type != "opened" || frame.Target != "web-1" || frame.Shell != "/bin/bash" {
		t.Fatalf("first frame = %#v", frame)
	}
	if dialer.lastTarget != "web-1" || dialer.lastShell != "bash" {
		t.Fatalf("dialer got %q/%q", dialer.lastTarget, dialer.lastShell)
	}
}

func TestContainerTicketNeedsContainer(t *testing.T) {
	m, _ := testModule(t, &fakeDialer{node: "n1"})
	req := httptest.NewRequest(http.MethodPost, "/container-ticket", nil)
	req = req.WithContext(approval.WithRole(req.Context(), "admin"))
	if _, _, err := m.MintContainerTicket(req, " ", "sh"); err == nil {
		t.Fatal("empty container must be refused")
	}
}
