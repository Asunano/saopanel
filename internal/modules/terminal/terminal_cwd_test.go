package terminal

// The legacy host ticket route must pass an optional cwd to the dialer; the
// browser page uses the BFF route, but both doors share one Dialer contract.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHostTerminalTicketCarriesCwd(t *testing.T) {
	dialer := &fakeDialer{node: "n1"}
	m, _ := testModule(t, dialer)
	admin := roleServer(m, "admin")
	defer admin.Close()

	req, err := http.NewRequest(http.MethodPost, admin.URL+"/sessions",
		strings.NewReader(`{"cwd":"/srv/www"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "sess-cwd"})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("ticket status = %d", res.StatusCode)
	}
	var tk ticketResponse
	if err := json.NewDecoder(res.Body).Decode(&tk); err != nil {
		t.Fatal(err)
	}

	conn, _, err := dialWS(t, admin.URL, tk.Ticket, "sess-cwd")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if f := readFrame(t, conn); f.Type != "opened" || f.Cwd != "/srv/www" {
		t.Fatalf("opened = %#v, want cwd /srv/www", f)
	}
	_ = conn.WriteJSON(clientFrame{Type: "close"})
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	dialer.mu.Lock()
	got := dialer.lastCwd
	dialer.mu.Unlock()
	if got != "/srv/www" {
		t.Fatalf("dialer cwd = %q, want /srv/www", got)
	}
}
