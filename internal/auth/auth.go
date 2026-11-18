// Package auth owns the administrator account and server-side sessions.
//
// Design points that matter for a panel exposed to the internet (01 §3.1):
//   - passwords are argon2id, never reversible, never logged;
//   - session cookies are random 256-bit tokens, and the database stores only
//     their SHA-256, so a stolen sqlite file is not a stolen login;
//   - sessions live in SQLite, so "kick this device" is a DELETE, and a panel
//     restart does not silently keep old cookies valid forever;
//   - a 7-day session rolls forward, but `last_seen` is written at most once an
//     hour to keep the single-writer SQLite pool out of the request path.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// SessionCookie is the cookie name. Changing it logs everyone out.
// The sp_ prefix matches the gate cookie (sp_gate) and 06 §3.2.1's naming.
const SessionCookie = "sp_session"

// SessionTTL is the rolling session lifetime (01 §3.1).
const SessionTTL = 7 * 24 * time.Hour

// touchEvery throttles last_seen/expires writes for a busy session.
const touchEvery = time.Hour

// Errors returned to the transport layer; each maps to a distinct HTTP status.
var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrNoUser             = errors.New("no administrator account yet")
	ErrUserExists         = errors.New("administrator account already exists")
	ErrWeakPassword       = errors.New("password must be at least 8 characters")
	ErrInvalidUsername    = errors.New("username must be 3-32 characters, letters/digits/._- only")
)

// User is the authenticated principal. There is exactly one in v1.
type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// Service is the auth entry point. It is safe for concurrent use.
type Service struct {
	db  *sql.DB
	now func() time.Time
}

// New wraps the database handle.
func New(db *sql.DB) *Service { return &Service{db: db, now: time.Now} }

// HasUsers reports whether the first-run wizard already ran.
func (s *Service) HasUsers(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// Setup creates the first administrator. It refuses to run twice: the first
// caller wins, everyone else must log in.
func (s *Service) Setup(ctx context.Context, username, password string) (User, error) {
	username = strings.TrimSpace(username)
	if err := checkUsername(username); err != nil {
		return User{}, err
	}
	if len(password) < 8 {
		return User{}, ErrWeakPassword
	}

	exists, err := s.HasUsers(ctx)
	if err != nil {
		return User{}, err
	}
	if exists {
		return User{}, ErrUserExists
	}

	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, role, created_at) VALUES (?, ?, 'admin', ?)`,
		username, hash, now)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Username: username, Role: "admin"}, nil
}

// Login verifies the password and opens a session. On success it returns the
// user, the cookie token and the expiry.
func (s *Service) Login(ctx context.Context, username, password, ip, ua string) (User, string, time.Time, error) {
	var (
		u    User
		hash string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, role, password_hash FROM users WHERE username = ?`,
		strings.TrimSpace(username)).Scan(&u.ID, &u.Username, &u.Role, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same time as a real verification so the response time
		// does not reveal whether the username exists.
		_, _ = verifyPassword(password, dummyHash)
		return User{}, "", time.Time{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	ok, err := verifyPassword(password, hash)
	if err != nil || !ok {
		return User{}, "", time.Time{}, ErrInvalidCredentials
	}

	token, err := newToken()
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	now := s.now()
	expires := now.Add(SessionTTL)
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, last_seen, expires_at, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		hashToken(token), u.ID, now.Unix(), now.Unix(), expires.Unix(), ip, truncate(ua, 200)); err != nil {
		return User{}, "", time.Time{}, fmt.Errorf("create session: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE users SET last_login_at = ? WHERE id = ?`, now.Unix(), u.ID); err != nil {
		return User{}, "", time.Time{}, err
	}
	return u, token, expires, nil
}

// Session resolves a cookie token to a user and rolls the expiry forward.
// The second return value is false for an unknown or expired session.
func (s *Service) Session(ctx context.Context, token string) (User, bool, error) {
	if token == "" {
		return User{}, false, nil
	}
	var (
		u         User
		expiresAt int64
		lastSeen  int64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.role, s.expires_at, s.last_seen
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, hashToken(token)).
		Scan(&u.ID, &u.Username, &u.Role, &expiresAt, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, err
	}

	now := s.now()
	if now.Unix() >= expiresAt {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
		return User{}, false, nil
	}
	if now.Unix()-lastSeen >= int64(touchEvery/time.Second) {
		newExpiry := now.Add(SessionTTL)
		if _, err := s.db.ExecContext(ctx,
			`UPDATE sessions SET last_seen = ?, expires_at = ? WHERE token_hash = ?`,
			now.Unix(), newExpiry.Unix(), hashToken(token)); err != nil {
			return User{}, false, err
		}
	}
	return u, true, nil
}

// Logout deletes the session, so the cookie is dead even if it is replayed.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// Sweep deletes expired sessions. Run once at startup and hourly; there is no
// per-session timer, which keeps idle memory flat.
// SweepLoop deletes expired sessions once an hour until ctx ends.
func (s *Service) SweepLoop(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := s.Sweep(ctx)
			if err != nil {
				log.Warn("session sweep failed", "err", err)
			} else if n > 0 {
				log.Info("expired sessions removed", "count", n)
			}
		}
	}
}

func (s *Service) Sweep(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func checkUsername(name string) error {
	if len(name) < 3 || len(name) > 32 {
		return ErrInvalidUsername
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-':
		default:
			return ErrInvalidUsername
		}
	}
	return nil
}

func newToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// hashToken is what the database stores. SHA-256 is enough here: the token is
// 256 bits of entropy, so there is nothing to brute-force.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
