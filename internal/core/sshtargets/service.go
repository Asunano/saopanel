package sshtargets

// Service is the only door to the ssh_targets table: validation, sealing,
// host-key confirmation, ticket minting and session lifecycle.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxPerTarget = 2
	defaultTicketTTL    = 60 * time.Second
)

// Options wires the service. DB must be the panel database with migration
// 0048 applied; KeyPath is state/secrets/ssh.key.
type Options struct {
	DB           *sql.DB
	KeyPath      string
	Now          func() time.Time
	Logger       *slog.Logger
	MaxPerTarget int
	TicketTTL    time.Duration
}

// Service owns the repo, the key and the live sessions.
type Service struct {
	repo   *repo
	cipher *cipherKey
	now    func() time.Time
	log    *slog.Logger
	max    int
	ttl    time.Duration

	mu      sync.Mutex
	tickets map[string]ticket
	live    map[string]*Session
	active  map[string]int
}

type ticket struct {
	targetID string
	actor    string
	remote   string
	cols     uint16
	rows     uint16
	expires  time.Time
}

// New builds the service. It never reads the key: a panel that has never added
// a target must not create a credential file merely by starting.
func New(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.MaxPerTarget <= 0 {
		o.MaxPerTarget = defaultMaxPerTarget
	}
	if o.TicketTTL <= 0 {
		o.TicketTTL = defaultTicketTTL
	}
	return &Service{
		repo: newRepo(o.DB, o.Now), cipher: newCipherKey(o.KeyPath),
		now: o.Now, log: o.Logger, max: o.MaxPerTarget, ttl: o.TicketTTL,
		tickets: make(map[string]ticket), live: make(map[string]*Session),
		active: make(map[string]int),
	}
}

func randomToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// MintTicket issues one 60s ticket for the terminal WebSocket. The target must
// already have a confirmed host key.
func (s *Service) MintTicket(ctx context.Context, id, actor, remote string, cols, rows uint16) (string, time.Time, error) {
	t, err := s.mustGet(ctx, id)
	if err != nil {
		return "", time.Time{}, err
	}
	if keys, err := parseKnownHosts(t.KnownHosts); err != nil || len(keys) == 0 {
		return "", time.Time{}, fmt.Errorf("%w: %s", ErrHostKeyUnconfirmed, t.Name)
	}
	token, err := randomToken()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now()
	expires := now.Add(s.ttl)
	s.mu.Lock()
	s.sweepTicketsLocked(now)
	s.tickets[hashToken(token)] = ticket{
		targetID: id, actor: actor, remote: remote,
		cols: cols, rows: rows, expires: expires,
	}
	s.mu.Unlock()
	return token, expires, nil
}

// ConsumeTicket spends a ticket exactly once and only for the same actor/IP.
func (s *Service) ConsumeTicket(raw, actor, remote string) (Ticket, error) {
	key := hashToken(strings.TrimSpace(raw))
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	tk, ok := s.tickets[key]
	if !ok {
		return Ticket{}, ErrTicketInvalid
	}
	if !now.Before(tk.expires) {
		delete(s.tickets, key)
		return Ticket{}, ErrTicketInvalid
	}
	// A wrong actor/IP does not burn the permit: the real browser may still be
	// about to spend it, and the ticket already has a 60s life.
	if tk.actor != actor || tk.remote != remote {
		return Ticket{}, ErrTicketInvalid
	}
	delete(s.tickets, key)
	return Ticket{TargetID: tk.targetID, Cols: tk.cols, Rows: tk.rows}, nil
}

// Ticket is the consumed permit: the target and the size the browser asked for.
type Ticket struct {
	TargetID string
	Cols     uint16
	Rows     uint16
}

func (s *Service) sweepTicketsLocked(now time.Time) {
	for key, tk := range s.tickets {
		if !now.Before(tk.expires) {
			delete(s.tickets, key)
		}
	}
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// OpenSession dials the target and starts one remote shell. The caller owns the
// Session and must drain its Events channel.
func (s *Service) OpenSession(ctx context.Context, id, actor, remote string, cols, rows uint16) (*Session, error) {
	t, err := s.mustGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if !s.reserve(t.ID) {
		return nil, ErrLimit
	}
	d, err := s.connect(ctx, t.ID, 0, map[string]bool{})
	if err != nil {
		s.release(t.ID)
		return nil, err
	}
	id2, err := randomID()
	if err != nil {
		d.Close()
		s.release(t.ID)
		return nil, err
	}
	sess, err := newSession(s, d, t, t.View(), id2, cols, rows)
	if err != nil {
		d.Close()
		s.release(t.ID)
		return nil, err
	}
	s.add(sess)
	_ = s.repo.touch(ctx, t.ID)
	s.log.Info("ssh terminal opened", "target", t.ID, "host", t.Host, "user", t.User,
		"actor", actor, "remote", remote)
	return sess, nil
}

func (s *Service) reserve(targetID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[targetID] >= s.max {
		return false
	}
	s.active[targetID]++
	return true
}

func (s *Service) release(targetID string) {
	s.mu.Lock()
	if s.active[targetID] > 0 {
		s.active[targetID]--
	}
	if s.active[targetID] == 0 {
		delete(s.active, targetID)
	}
	s.mu.Unlock()
}

func (s *Service) add(sess *Session) {
	s.mu.Lock()
	s.live[sess.id] = sess
	s.mu.Unlock()
}

func (s *Service) remove(sess *Session) {
	s.mu.Lock()
	if _, ok := s.live[sess.id]; ok {
		delete(s.live, sess.id)
	}
	s.mu.Unlock()
	s.release(sess.targetID)
}

func (s *Service) closeTarget(targetID, reason string) {
	s.mu.Lock()
	all := make([]*Session, 0, len(s.live))
	for _, sess := range s.live {
		if sess.targetID == targetID {
			all = append(all, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range all {
		sess.Close(reason)
	}
}

// CloseAll ends every live SSH session, called when the panel shuts down.
func (s *Service) CloseAll(reason string) {
	s.mu.Lock()
	all := make([]*Session, 0, len(s.live))
	for _, sess := range s.live {
		all = append(all, sess)
	}
	s.mu.Unlock()
	for _, sess := range all {
		sess.Close(reason)
	}
}
