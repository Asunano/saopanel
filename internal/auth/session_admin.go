package auth

// Administrator session inventory and revocation for the settings page.
//
// The database still keys sessions by token_hash, because that is the only
// safe lookup key for a cookie. The transport never sees that hash: every row
// carries a random public_id created with the session, and revoking by that id
// cannot be turned back into a live cookie.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"saopanel/internal/core/audit"
)

var (
	// ErrSessionNotFound means the id is unknown, expired or already revoked.
	ErrSessionNotFound = errors.New("auth: session not found")
	// ErrCannotRevokeCurrentSession protects the browser that is doing the
	// revoking: logging it out is a dedicated logout action, not a side effect
	// of the session list.
	ErrCannotRevokeCurrentSession = errors.New("auth: cannot revoke the current session")
)

// SessionInfo is the safe read model for one session. It deliberately has no
// token, token hash or user id.
type SessionInfo struct {
	ID         string `json:"id"`
	CreatedAt  int64  `json:"created_at"`
	LastSeen   int64  `json:"last_seen"`
	ExpiresAt  int64  `json:"expires_at"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	Restricted bool   `json:"restricted"`
	Current    bool   `json:"current"`
}

// newSessionPublicID returns 128 random bits as 22 url-safe characters. It is
// stable for the life of the session and unrelated to the cookie.
func newSessionPublicID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("auth: generate session id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// ListSessions returns the current administrator's unexpired sessions. The
// caller's own row is marked current so the UI can disable "kick" for it.
func (s *Service) ListSessions(ctx context.Context, currentToken string) ([]SessionInfo, error) {
	userID, currentID, err := s.currentSession(ctx, currentToken)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT public_id, created_at, last_seen, expires_at, ip, user_agent, restricted
		FROM sessions
		WHERE user_id = ? AND expires_at > ?
		ORDER BY last_seen DESC, created_at DESC`,
		userID, s.now().Unix())
	if err != nil {
		return nil, fmt.Errorf("auth: list sessions: %w", err)
	}
	defer rows.Close()

	out := make([]SessionInfo, 0, 4)
	for rows.Next() {
		var (
			info SessionInfo
			rest int
		)
		if err := rows.Scan(&info.ID, &info.CreatedAt, &info.LastSeen, &info.ExpiresAt,
			&info.IP, &info.UserAgent, &rest); err != nil {
			return nil, fmt.Errorf("auth: scan session: %w", err)
		}
		info.Restricted = rest != 0
		info.Current = info.ID == currentID
		out = append(out, info)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: read sessions: %w", err)
	}
	return out, nil
}

// RevokeSession deletes one non-current session of the same administrator.
// A second call for the same id is a 404, not a silent success.
func (s *Service) RevokeSession(ctx context.Context, currentToken, id string) error {
	userID, currentID, err := s.currentSession(ctx, currentToken)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrSessionNotFound
	}
	if id == currentID {
		return ErrCannotRevokeCurrentSession
	}
	var ip string
	err = s.db.QueryRowContext(ctx,
		`SELECT ip FROM sessions WHERE public_id = ? AND user_id = ? AND expires_at > ?`,
		id, userID, s.now().Unix()).Scan(&ip)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSessionNotFound
	}
	if err != nil {
		return fmt.Errorf("auth: read revoke target: %w", err)
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE public_id = ? AND user_id = ? AND expires_at > ?`,
		id, userID, s.now().Unix())
	if err != nil {
		return fmt.Errorf("auth: revoke session: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("auth: revoke session result: %w", err)
	}
	if n == 0 {
		return ErrSessionNotFound
	}
	username, _ := s.adminUsername(ctx)
	audit.Emit(ctx, audit.Event{
		Event: "auth.session_revoked", Actor: username,
		Extra: map[string]any{"session_id": id, "ip": truncate(ip, 200)},
	})
	return nil
}

// currentSession resolves the cookie to its user and public id. The token hash
// stays inside this function.
func (s *Service) currentSession(ctx context.Context, currentToken string) (int64, string, error) {
	if currentToken == "" {
		return 0, "", ErrSessionNotFound
	}
	var (
		userID int64
		id     string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, public_id FROM sessions WHERE token_hash = ?`,
		hashToken(currentToken)).Scan(&userID, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrSessionNotFound
	}
	if err != nil {
		return 0, "", fmt.Errorf("auth: read current session: %w", err)
	}
	return userID, id, nil
}
