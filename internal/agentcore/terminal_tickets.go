package agentcore

// One-time terminal tickets (docs/design/agent-api.md §11.3). The browser
// cannot set an Authorization header on a WebSocket dial, so the write route
// mints a short-lived secret that the upgrade presents in the query string.
// The agent keeps only a SHA-256 of each ticket: a heap dump or a log line must
// not contain an upgradeable credential, and consumption deletes the entry so
// the second presentation is 401.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

const (
	// terminalTicketTTL is the §11.3 window: long enough for the panel's
	// WebSocket proxy to connect, short enough that a leaked URL dies fast.
	terminalTicketTTL = 60 * time.Second
	// terminalTicketBytes is the §11.3 entropy: 32 random bytes, base64url.
	terminalTicketBytes = 32
)

// terminalTicket is what the upgrade needs after the secret is spent: the
// fixed open parameters the approval token was bound to.
type terminalTicket struct {
	target  string
	shell   string
	cwd     string
	cols    uint16
	rows    uint16
	expires time.Time
}

// terminalTicketStore is the in-memory, per-server ticket table. now is the
// server clock so a test can expire a ticket without sleeping.
type terminalTicketStore struct {
	now  func() time.Time
	mu   sync.Mutex
	live map[string]terminalTicket // key is SHA-256 of the token, never the token
}

func newTerminalTicketStore(now func() time.Time) *terminalTicketStore {
	if now == nil {
		now = time.Now
	}
	return &terminalTicketStore{now: now, live: make(map[string]terminalTicket)}
}

// mint creates one ticket and sweeps every expired entry in the same lock, so
// the table cannot grow past the number of mints inside one TTL. The expiry is
// the §11.3 60s; a caller does not get to extend it.
func (s *terminalTicketStore) mint(target, shell, cwd string, cols, rows uint16) (string, time.Time, error) {
	raw := make([]byte, terminalTicketBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	expires := now.Add(terminalTicketTTL)
	s.mu.Lock()
	s.sweepLocked(now)
	s.live[ticketDigest(token)] = terminalTicket{
		target: strings.TrimSpace(target), shell: strings.TrimSpace(shell),
		cwd: strings.TrimSpace(cwd), cols: cols, rows: rows, expires: expires,
	}
	s.mu.Unlock()
	return token, expires, nil
}

// consume spends a ticket. A missing, empty, expired or already-spent token
// answers false; the entry is deleted even when it is expired so a sweep does
// not keep resurrecting it.
func (s *terminalTicketStore) consume(token string) (terminalTicket, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return terminalTicket{}, false
	}
	key := ticketDigest(token)
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	tk, ok := s.live[key]
	if !ok {
		return terminalTicket{}, false
	}
	delete(s.live, key)
	if !now.Before(tk.expires) {
		return terminalTicket{}, false
	}
	return tk, true
}

// sweepLocked drops every expired ticket. Callers hold mu.
func (s *terminalTicketStore) sweepLocked(now time.Time) {
	for key, tk := range s.live {
		if !now.Before(tk.expires) {
			delete(s.live, key)
		}
	}
}

// ticketDigest is the only form a ticket takes inside the store.
func ticketDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
