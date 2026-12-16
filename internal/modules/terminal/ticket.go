package terminal

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/approval"
)

const (
	sessionCookieName = "sp_session"
	defaultTicketTTL  = 10 * time.Minute
)

// errTicketContainer rejects a container ticket without a container: the docker
// module always resolves a name first, so this is a wiring bug.
var errTicketContainer = errors.New("container terminal ticket needs a container name")

// ticket is a one-use permit to upgrade one browser socket. The raw ticket
// exists only in the POST response and the WebSocket URL; the module stores a
// hash, never the value, so neither a heap dump nor an audit line can replay it.
type ticket struct {
	sessionHash string
	ip          string
	actor       string
	expires     time.Time
	// container is empty for a host shell. When set, the socket attaches to
	// that container and shell inside it; both were authorised by the docker
	// module before the ticket was minted.
	container string
	shell     string
	cwd       string
}

// mintTicket binds the permit to the authenticated session cookie and the
// direct peer address. Behind one reverse proxy every browser shares the proxy
// address; the session hash is then the effective anti-theft binding.
func (m *Module) mintTicket(r *http.Request, cwd string) (string, time.Time, error) {
	return m.mintTicketFor(r, "", "", cwd)
}

// MintContainerTicket is the docker module's door: it authorises the container
// against its own allowlist first, then asks for a one-use ticket bound to that
// container. The ticket stays single-use and session-bound like a host one.
func (m *Module) MintContainerTicket(r *http.Request, container, shell string) (string, time.Time, error) {
	if strings.TrimSpace(container) == "" {
		return "", time.Time{}, errTicketContainer
	}
	return m.mintTicketFor(r, container, shell, "")
}

func (m *Module) mintTicketFor(r *http.Request, container, shell, cwd string) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := m.now()
	expires := now.Add(m.deps.TicketTTL)
	rec := &ticket{
		sessionHash: sessionBinding(r),
		ip:          clientIP(r),
		actor:       approval.ActorFrom(r.Context()),
		expires:     expires,
		container:   container,
		shell:       shell,
		cwd:         strings.TrimSpace(cwd),
	}
	m.mu.Lock()
	m.cleanupTicketsLocked(now)
	m.tickets[hashToken(token)] = rec
	m.mu.Unlock()
	return token, expires, nil
}

// consumeTicket removes the permit whether or not the caller succeeds, so a
// failed agent open cannot leave a replayable ticket. A wrong session or IP
// does not burn a valid ticket.
func (m *Module) consumeTicket(raw string, r *http.Request) (*ticket, bool) {
	if raw == "" {
		return nil, false
	}
	key := hashToken(raw)
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.tickets[key]
	if !ok || rec.expires.Before(now) {
		delete(m.tickets, key)
		return nil, false
	}
	if rec.sessionHash != sessionBinding(r) || rec.ip != clientIP(r) {
		return nil, false
	}
	delete(m.tickets, key)
	return rec, true
}

func (m *Module) cleanupTicketsLocked(now time.Time) {
	for key, rec := range m.tickets {
		if rec.expires.Before(now) {
			delete(m.tickets, key)
		}
	}
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// sessionBinding uses the cookie the auth middleware already validated. In a
// `-dev` build there is no cookie; the actor is then the only stable value.
func sessionBinding(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return "cookie:" + hashToken(c.Value)
	}
	return "actor:" + approval.ActorFrom(r.Context())
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}
