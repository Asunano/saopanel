package auth

// One-time password reset tokens for installations without email/SMTP.
//
// An administrator with a fresh re-authentication mints a token for one
// account. Only the SHA-256 of the token is stored, so the plaintext exists
// exactly once in the HTTP response and never in the database, the audit trail
// or a log line. The token is valid for 15 minutes and is consumed by a
// conditional UPDATE, so two requests carrying the same value cannot both
// succeed.
//
// The public reset service never says whether the username exists: unknown
// account, wrong token, expired token and already-used token are one error.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/core/audit"
)

const (
	// PasswordResetTTL is deliberately short: an operator reads the token out
	// to a user over a phone or a chat, and a leaked chat scroll should not stay
	// usable for a day.
	PasswordResetTTL = 15 * time.Minute
	resetTokenPrefix = "spr_"
	resetTokenBytes  = 32
)

// ErrResetTokenInvalid is the single public failure of the token flow. It
// covers unknown username, unknown token, expiry, reuse and a token reissued
// for another account.
var ErrResetTokenInvalid = errors.New("auth: invalid username, reset token or expired token")

// PasswordResetGrant is the one-time response of token issuance. ExpiresAt is
// unix seconds; ExpiresIn is the remaining lifetime in seconds.
type PasswordResetGrant struct {
	Token     string `json:"token"`
	Username  string `json:"username"`
	ExpiresAt int64  `json:"expires_at"`
	ExpiresIn int64  `json:"expires_in"`
}

// passwordResetExecer is satisfied by *sql.DB and *sql.Tx. It keeps the
// invalidation query identical in the direct and transactional paths.
type passwordResetExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// IssuePasswordResetToken re-authenticates the acting administrator and mints
// one token for targetID. Any earlier unused token of that account is
// invalidated first, so only the newest link works.
func (s *Service) IssuePasswordResetToken(ctx context.Context, actorID, targetID int64,
	actingPassword string) (PasswordResetGrant, error) {
	actorName, actorHash, err := s.actingAdminCredentials(ctx, actorID)
	if err != nil {
		return PasswordResetGrant{}, err
	}
	ok, err := verifyPassword(actingPassword, actorHash)
	if err != nil || !ok {
		s.auditPasswordFailure(ctx, "auth.password_reset_token_failed", actorID, actorName,
			"invalid_current_password")
		return PasswordResetGrant{}, ErrInvalidCurrentPassword
	}
	target, err := s.GetUser(ctx, targetID)
	if err != nil {
		return PasswordResetGrant{}, err
	}
	token, err := newPasswordResetToken()
	if err != nil {
		return PasswordResetGrant{}, err
	}
	now := s.now()
	expires := now.Add(PasswordResetTTL)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PasswordResetGrant{}, fmt.Errorf("auth: begin reset token: %w", err)
	}
	defer tx.Rollback()
	if err := invalidateResetTokensOn(ctx, tx, targetID, now.Unix()); err != nil {
		return PasswordResetGrant{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO password_resets (user_id, token_hash, expires_at, used_at, created_by, created_at)
		VALUES (?, ?, ?, 0, ?, ?)`,
		targetID, hashToken(token), expires.Unix(), actorID, now.Unix()); err != nil {
		return PasswordResetGrant{}, fmt.Errorf("auth: store reset token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return PasswordResetGrant{}, fmt.Errorf("auth: commit reset token: %w", err)
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.password_reset_token_created", Actor: truncate(actorName, 200),
		Extra: map[string]any{"user_id": targetID, "username": target.Username,
			"actor_id": actorID, "expires_at": expires.Unix()},
	})
	return PasswordResetGrant{
		Token: token, Username: target.Username,
		ExpiresAt: expires.Unix(), ExpiresIn: int64(PasswordResetTTL / time.Second),
	}, nil
}

// ResetPasswordWithToken consumes a token and sets a new password. It returns
// the number of revoked sessions. A weak password is rejected before the token
// is consumed, so a policy error does not burn the user's only link.
func (s *Service) ResetPasswordWithToken(ctx context.Context, username, token, newPassword string) (int64, error) {
	username = strings.TrimSpace(username)
	token = strings.TrimSpace(token)
	if username == "" || token == "" {
		s.auditResetFailure(ctx, username, 0, "missing_input")
		return 0, ErrResetTokenInvalid
	}
	tokenHash := hashToken(token)
	var (
		resetID    int64
		userID     int64
		storedHash string
		targetUser string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT r.id, r.user_id, r.token_hash, u.username
		FROM password_resets r JOIN users u ON u.id = r.user_id
		WHERE r.token_hash = ? AND r.used_at = 0 AND r.expires_at > ?`,
		tokenHash, s.now().Unix()).
		Scan(&resetID, &userID, &storedHash, &targetUser)
	if errors.Is(err, sql.ErrNoRows) {
		s.auditResetFailure(ctx, username, 0, "invalid_token")
		return 0, ErrResetTokenInvalid
	}
	if err != nil {
		return 0, fmt.Errorf("auth: read reset token: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(tokenHash), []byte(storedHash)) != 1 ||
		targetUser != username {
		s.auditResetFailure(ctx, username, userID, "invalid_token")
		return 0, ErrResetTokenInvalid
	}
	if err := ValidatePassword(newPassword, targetUser); err != nil {
		s.auditResetFailure(ctx, username, userID, "password_policy")
		return 0, err
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return 0, err
	}
	now := s.now().Unix()
	revoked, err := s.consumeResetToken(ctx, resetID, userID, newHash, now)
	if err != nil {
		return 0, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.password_reset_completed", Actor: truncate(targetUser, 200),
		Extra: map[string]any{"user_id": userID, "username": targetUser,
			"via": "reset_token", "sessions_revoked": revoked},
	})
	return revoked, nil
}

// consumeResetToken performs the single-use claim and the credential write in
// one transaction. The conditional UPDATE is the race barrier: exactly one of
// two concurrent requests can observe used_at = 0.
func (s *Service) consumeResetToken(ctx context.Context, resetID, userID int64, newHash string, now int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("auth: begin reset consume: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE password_resets SET used_at = ? WHERE id = ? AND used_at = 0`, now, resetID)
	if err != nil {
		return 0, fmt.Errorf("auth: consume reset token: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, ErrResetTokenInvalid
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, must_change_password = 0, updated_at = ?
		 WHERE id = ?`, newHash, now, userID); err != nil {
		return 0, fmt.Errorf("auth: reset password with token: %w", err)
	}
	res, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return 0, fmt.Errorf("auth: revoke reset sessions: %w", err)
	}
	revoked, _ := res.RowsAffected()
	if err := invalidateResetTokensOn(ctx, tx, userID, now); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("auth: commit reset consume: %w", err)
	}
	return revoked, nil
}

func (s *Service) invalidateResetTokens(ctx context.Context, userID, now int64) error {
	return invalidateResetTokensOn(ctx, s.db, userID, now)
}

func invalidateResetTokensOn(ctx context.Context, ex passwordResetExecer, userID, now int64) error {
	if _, err := ex.ExecContext(ctx,
		`UPDATE password_resets SET used_at = ? WHERE user_id = ? AND used_at = 0`,
		now, userID); err != nil {
		return fmt.Errorf("auth: invalidate reset tokens: %w", err)
	}
	return nil
}

func (s *Service) auditResetFailure(ctx context.Context, username string, userID int64, reason string) {
	audit.Emit(ctx, audit.Event{Event: "auth.password_reset_failed",
		Actor: truncate(username, 200),
		Extra: map[string]any{"reason": reason, "user_id": userID, "username": truncate(username, 200)}})
}

// newPasswordResetToken returns `spr_` plus 256 random bits encoded as
// base64url. The prefix makes an accidental paste into a password field
// recognisable without parsing it.
func newPasswordResetToken() (string, error) {
	var b [resetTokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("auth: generate reset token: %w", err)
	}
	return resetTokenPrefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}
