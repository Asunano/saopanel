package auth

// Small reads used by the login state machine and the per-account TOTP store.
// They stay separate so the transition files stay inside the size budget.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"saopanel/internal/core/audit"
)

func (s *Service) adminUsername(ctx context.Context) (string, error) {
	var username string
	err := s.db.QueryRowContext(ctx, `SELECT username FROM users ORDER BY id LIMIT 1`).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoUser
	}
	if err != nil {
		return "", fmt.Errorf("auth: read administrator: %w", err)
	}
	return username, nil
}

func (s *Service) adminCredentials(ctx context.Context) (string, string, error) {
	var username, hash string
	err := s.db.QueryRowContext(ctx,
		`SELECT username, password_hash FROM users ORDER BY id LIMIT 1`).Scan(&username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNoUser
	}
	if err != nil {
		return "", "", fmt.Errorf("auth: read administrator credentials: %w", err)
	}
	return username, hash, nil
}

func (s *Service) usernameByID(ctx context.Context, userID int64) (string, error) {
	var username string
	err := s.db.QueryRowContext(ctx,
		`SELECT username FROM users WHERE id = ?`, userID).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUserNotFound
	}
	if err != nil {
		return "", fmt.Errorf("auth: read user: %w", err)
	}
	return username, nil
}

func (s *Service) userCredentials(ctx context.Context, userID int64) (string, string, error) {
	var username, hash string
	err := s.db.QueryRowContext(ctx,
		`SELECT username, password_hash FROM users WHERE id = ?`, userID).
		Scan(&username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrUserNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("auth: read user credentials: %w", err)
	}
	return username, hash, nil
}

// totpEnabledFor is a cheap read used by Login before it touches the key. A
// broken key must not be mistaken for "2FA off".
func (s *Service) totpEnabledFor(ctx context.Context, userID int64) (bool, error) {
	var enabled int
	err := s.db.QueryRowContext(ctx,
		`SELECT enabled FROM auth_totp WHERE user_id = ?`, userID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("auth: read TOTP switch: %w", err)
	}
	return enabled != 0, nil
}

// hasTOTPCiphertext is used at startup: a database with an encrypted secret
// must bring its key file with it.
func (s *Service) hasTOTPCiphertext(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM auth_totp WHERE secret_cipher <> ''`).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("auth: inspect TOTP secret: %w", err)
	}
	return n > 0, nil
}

// clearUserSecondFactor removes the TOTP row and every recovery code for an
// account. User disable/delete calls it directly as well as relying on the
// foreign-key cascade, so an older database handle cannot keep a stale factor.
func (s *Service) clearUserSecondFactor(ctx context.Context, userID int64) error {
	return clearUserSecondFactorOn(ctx, s.db, userID)
}

func clearUserSecondFactorOn(ctx context.Context, ex passwordResetExecer, userID int64) error {
	if _, err := ex.ExecContext(ctx,
		`DELETE FROM auth_totp WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("auth: clear TOTP: %w", err)
	}
	if _, err := ex.ExecContext(ctx,
		`DELETE FROM auth_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("auth: clear recovery codes: %w", err)
	}
	return nil
}

func (s *Service) audit2FAFailure(ctx context.Context, event string, userID int64, username, reason string) {
	audit.Emit(ctx, audit.Event{Event: event, Actor: username,
		Extra: map[string]any{"reason": reason, "user_id": userID, "username": username}})
}
