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
	// Scopes are extra permissions attached to an account or API key. They are
	// not secret; the UI can show them and scripts can inspect them.
	Scopes []string `json:"scopes,omitempty"`
	// Restricted marks a session created while public-bind 2FA policy is
	// unsatisfied. It is not returned to the browser; the session response
	// carries a dedicated two_factor_setup_required flag instead.
	Restricted bool `json:"-"`
	// APIKey marks a script principal. The invoke risk gate uses it to deny
	// destructive tools unless the key carries ScopeDestructive.
	APIKey bool `json:"-"`
	// KeyName is the display name of the key behind an API-key principal.
	KeyName string `json:"-"`
	// MustChangePassword is set by an administrator reset or the root recovery
	// CLI. Login still succeeds, but the session may only read itself, log out
	// and set a new password until the flag is cleared.
	MustChangePassword bool `json:"must_change_password,omitempty"`
}

// Service is the auth entry point. It is safe for concurrent use.
type Service struct {
	db         *sql.DB
	now        func() time.Time
	totpKey    []byte
	challenges *challengeStore
}

// New wraps the database handle.
func New(db *sql.DB) *Service {
	return &Service{db: db, now: time.Now, challenges: newChallengeStore()}
}

// NewWithKey wires the TOTP credential key. It refuses to mint a new key when
// the database already holds ciphertext: that would silently orphan every
// stored secret and make an enabled second factor impossible to verify.
func NewWithKey(db *sql.DB, keyPath string) (*Service, error) {
	s := New(db)
	hasCiphertext, err := s.hasTOTPCiphertext(context.Background())
	if err != nil {
		return nil, err
	}
	key, err := loadOrCreateAuthKey(keyPath, hasCiphertext)
	if err != nil {
		return nil, err
	}
	s.totpKey = key
	if hasCiphertext {
		var cipher string
		if err := db.QueryRow(
			`SELECT secret_cipher FROM auth_totp WHERE secret_cipher <> '' LIMIT 1`).
			Scan(&cipher); err == nil && cipher != "" {
			if _, err := openAuthSecret(key, cipher); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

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
		`INSERT INTO users (username, password_hash, role, created_at, updated_at)
		 VALUES (?, ?, 'admin', ?, ?)`,
		username, hash, now, now)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Username: username, Role: "admin"}, nil
}

// Session resolves a cookie token to a user and rolls the expiry forward.
// The second return value is false for an unknown or expired session.
func (s *Service) Session(ctx context.Context, token string) (User, bool, error) {
	if token == "" {
		return User{}, false, nil
	}
	var (
		u          User
		scopes     string
		expiresAt  int64
		lastSeen   int64
		restricted int
		disabled   int
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.role, u.scopes_json, u.disabled,
		       u.must_change_password <> 0, s.expires_at, s.last_seen, s.restricted
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, hashToken(token)).
		Scan(&u.ID, &u.Username, &u.Role, &scopes, &disabled, &u.MustChangePassword,
			&expiresAt, &lastSeen, &restricted)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, err
	}

	now := s.now()
	if disabled != 0 {
		// A disabled account's cookie dies on its next request.
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
		return User{}, false, nil
	}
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
	u.Restricted = restricted != 0
	u.Scopes = parseScopes(scopes)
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
