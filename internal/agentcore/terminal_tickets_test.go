package agentcore

import (
	"encoding/base64"
	"testing"
)

// TestTerminalTicketStore pins the §11.3 ticket rules without HTTP: 32 random
// bytes as base64url, one consumption, 60s expiry and a sweep on mint.
func TestTerminalTicketStore(t *testing.T) {
	clock := &apiTestClock{at: apiTestNow}
	store := newTerminalTicketStore(clock.Now)

	first, expires, err := store.mint("web-1", "bash", "/srv/www", 120, 32)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if len(first) != 43 {
		t.Fatalf("ticket length = %d, want 43 (32 bytes base64url)", len(first))
	}
	raw, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil || len(raw) != terminalTicketBytes {
		t.Fatalf("ticket is not 32-byte base64url: %v (%d bytes)", err, len(raw))
	}
	if !expires.Equal(apiTestNow.Add(terminalTicketTTL)) {
		t.Fatalf("expires = %s, want now+60s", expires)
	}

	second, _, err := store.mint("", "", "", 0, 0)
	if err != nil {
		t.Fatalf("second mint: %v", err)
	}
	if second == first {
		t.Fatal("two mints returned the same ticket")
	}

	tk, ok := store.consume(first)
	if !ok {
		t.Fatal("first consume must succeed")
	}
	if tk.target != "web-1" || tk.shell != "bash" || tk.cwd != "/srv/www" ||
		tk.cols != 120 || tk.rows != 32 {
		t.Fatalf("ticket payload = %+v", tk)
	}
	if _, ok := store.consume(first); ok {
		t.Fatal("second consume must fail: a ticket is one-time")
	}

	if _, ok := store.consume(second); !ok {
		t.Fatal("second ticket must still be live")
	}
	if _, ok := store.consume(" "); ok {
		t.Fatal("an empty token must never match")
	}
}

func TestTerminalTicketStoreExpiry(t *testing.T) {
	clock := &apiTestClock{at: apiTestNow}
	store := newTerminalTicketStore(clock.Now)
	ticket, _, err := store.mint("", "", "", 0, 0)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	clock.at = apiTestNow.Add(terminalTicketTTL)
	if _, ok := store.consume(ticket); ok {
		t.Fatal("a ticket must not consume at its exact expiry instant")
	}

	expired, _, err := store.mint("", "", "", 0, 0)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	clock.at = apiTestNow.Add(2 * terminalTicketTTL)
	live, _, err := store.mint("", "", "", 0, 0)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	store.mu.Lock()
	n := len(store.live)
	store.mu.Unlock()
	// The sweep removed both old tickets; only the newest remains.
	if n != 1 {
		t.Fatalf("live tickets after sweep = %d, want 1", n)
	}
	if _, ok := store.consume(live); !ok {
		t.Fatal("the fresh ticket must survive the sweep")
	}
	if _, ok := store.consume(expired); ok {
		t.Fatal("the expired ticket must not survive the sweep")
	}
}
