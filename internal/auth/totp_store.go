package auth

// Persistence and state transitions for a per-account TOTP factor. Every
// statement is keyed by user_id; there is no process-wide "the administrator"
// row any more. The single-use claims stay conditional UPDATEs:
//   - a TOTP step is claimed only when last_used_step < step;
//   - a recovery code is claimed only when used_at = 0.
// SQLite serialises writes, so concurrent identical requests produce exactly
// one winner.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"saopanel/internal/core/audit"
)

// TOTPStatusFor returns the safe read model for one account. It never contains
// the secret or a code.
func (s *Service) TOTPStatusFor(ctx context.Context, userID int64) (TOTPStatus, error) {
	var (
		cipher    string
		enabled   int
		enabledAt int64
		remaining int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT secret_cipher, enabled, enabled_at,
		        CASE WHEN enabled = 1
		             THEN (SELECT COUNT(1) FROM auth_recovery_codes rc
		                    WHERE rc.user_id = auth_totp.user_id AND rc.used_at = 0)
		             ELSE 0 END
		   FROM auth_totp WHERE user_id = ?`, userID).
		Scan(&cipher, &enabled, &enabledAt, &remaining)
	if errors.Is(err, sql.ErrNoRows) {
		return TOTPStatus{}, nil
	}
	if err != nil {
		return TOTPStatus{}, fmt.Errorf("auth: read TOTP status: %w", err)
	}
	return TOTPStatus{
		Enabled:                enabled != 0,
		EnabledAt:              enabledAt,
		Pending:                cipher != "" && enabled == 0,
		RecoveryCodesRemaining: remaining,
	}, nil
}

// BeginTOTPSetupFor creates a new pending secret for one account. Calling it
// again before enable replaces the old pending secret, which is the recovery
// path for a page that was closed before confirmation.
func (s *Service) BeginTOTPSetupFor(ctx context.Context, userID int64) (TOTPSetup, error) {
	if len(s.totpKey) == 0 {
		return TOTPSetup{}, ErrTOTPUnavailable
	}
	username, err := s.usernameByID(ctx, userID)
	if err != nil {
		return TOTPSetup{}, err
	}
	status, err := s.TOTPStatusFor(ctx, userID)
	if err != nil {
		return TOTPSetup{}, err
	}
	if status.Enabled {
		return TOTPSetup{}, ErrTOTPAlreadyEnabled
	}

	secret, err := generateTOTPSecret()
	if err != nil {
		return TOTPSetup{}, err
	}
	cipher, err := sealAuthSecret(s.totpKey, secret)
	if err != nil {
		return TOTPSetup{}, err
	}
	now := s.now().Unix()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO auth_totp
		    (user_id, secret_cipher, enabled, enabled_at, last_used_step, pending_at, updated_at)
		 VALUES (?, ?, 0, 0, 0, ?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET
		    secret_cipher = excluded.secret_cipher,
		    enabled = 0, enabled_at = 0, last_used_step = 0,
		    pending_at = excluded.pending_at, updated_at = excluded.updated_at`,
		userID, cipher, now, now); err != nil {
		return TOTPSetup{}, fmt.Errorf("auth: save pending TOTP secret: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM auth_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return TOTPSetup{}, fmt.Errorf("auth: clear recovery codes: %w", err)
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.2fa_setup_started", Actor: username,
		Extra: map[string]any{"issuer": TOTPIssuer, "account": username,
			"user_id": userID, "username": username},
	})
	return TOTPSetup{
		Secret:     secret,
		OTPAuthURI: otpauthURI(TOTPIssuer, username, secret),
		Issuer:     TOTPIssuer,
		Account:    username,
	}, nil
}

// EnableTOTPFor verifies the pending secret and atomically flips enabled on.
// The same transaction generates the recovery codes and un-restricts only the
// session that performed the setup. Other restricted sessions of the same
// account are deleted: they proved the password but not the second factor.
func (s *Service) EnableTOTPFor(ctx context.Context, userID int64, code, sessionToken string) (TOTPEnableResult, error) {
	if len(s.totpKey) == 0 {
		return TOTPEnableResult{}, ErrTOTPUnavailable
	}
	username, err := s.usernameByID(ctx, userID)
	if err != nil {
		return TOTPEnableResult{}, err
	}
	cipher, enabled, err := s.pendingTOTPSecret(ctx, userID)
	if err != nil {
		return TOTPEnableResult{}, err
	}
	if enabled != 0 {
		return TOTPEnableResult{}, ErrTOTPAlreadyEnabled
	}
	secret, err := openAuthSecret(s.totpKey, cipher)
	if err != nil {
		return TOTPEnableResult{}, err
	}
	raw, err := decodeTOTPSecret(secret)
	if err != nil {
		return TOTPEnableResult{}, err
	}
	step, valid := verifyTOTP(raw, code, s.now())
	if !valid {
		s.audit2FAFailure(ctx, "auth.2fa_enable_failed", userID, username, "invalid_code")
		return TOTPEnableResult{}, ErrInvalidSecondFactor
	}
	codes, hashes, err := generateRecoveryCodes()
	if err != nil {
		return TOTPEnableResult{}, err
	}
	now := s.now().Unix()
	tokenHash := ""
	if sessionToken != "" {
		tokenHash = hashToken(sessionToken)
	}
	if err := s.enableTransaction(ctx, userID, hashes, step, now, tokenHash); err != nil {
		return TOTPEnableResult{}, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.2fa_enabled", Actor: username,
		Extra: map[string]any{"recovery_codes": len(codes),
			"user_id": userID, "username": username},
	})
	return TOTPEnableResult{Enabled: true, EnabledAt: now, RecoveryCodes: codes}, nil
}

// pendingTOTPSecret reads the unenabled secret. An empty row means setup never
// started, which the transport maps to 409 rather than a generic 500.
func (s *Service) pendingTOTPSecret(ctx context.Context, userID int64) (string, int, error) {
	var (
		cipher  string
		enabled int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT secret_cipher, enabled FROM auth_totp WHERE user_id = ?`, userID).
		Scan(&cipher, &enabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && cipher == "") {
		return "", 0, ErrTOTPSetupNotStarted
	}
	if err != nil {
		return "", 0, fmt.Errorf("auth: read pending TOTP secret: %w", err)
	}
	return cipher, enabled, nil
}

func (s *Service) enableTransaction(ctx context.Context, userID int64, hashes []string, step, now int64, tokenHash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("auth: begin enable: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`UPDATE auth_totp
		    SET enabled = 1, enabled_at = ?,
		        last_used_step = ?, pending_at = 0, updated_at = ?
		  WHERE user_id = ? AND enabled = 0 AND last_used_step < ?`,
		now, step, now, userID, step)
	if err != nil {
		return fmt.Errorf("auth: enable TOTP: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("auth: enable TOTP result: %w", err)
	}
	if n != 1 {
		return ErrInvalidSecondFactor
	}
	if err := replaceRecoveryCodes(ctx, tx, userID, hashes, now); err != nil {
		return err
	}
	if err := promoteCurrentSession(ctx, tx, userID, tokenHash); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("auth: commit enable: %w", err)
	}
	return nil
}

func promoteCurrentSession(ctx context.Context, tx *sql.Tx, userID int64, tokenHash string) error {
	if tokenHash != "" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE sessions SET restricted = 0 WHERE token_hash = ? AND user_id = ?`,
			tokenHash, userID); err != nil {
			return fmt.Errorf("auth: un-restrict current session: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM sessions WHERE restricted = 1 AND user_id = ? AND token_hash <> ?`,
		userID, tokenHash); err != nil {
		return fmt.Errorf("auth: remove other restricted sessions: %w", err)
	}
	return nil
}

func replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, userID int64, hashes []string, now int64) error {
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM auth_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("auth: clear recovery codes: %w", err)
	}
	for _, hash := range hashes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO auth_recovery_codes (user_id, code_hash, created_at, used_at)
			 VALUES (?, ?, ?, 0)`,
			userID, hash, now); err != nil {
			return fmt.Errorf("auth: store recovery code: %w", err)
		}
	}
	return nil
}

// DisableTOTPFor requires the account password plus one valid factor. A failed
// attempt leaves the row untouched.
func (s *Service) DisableTOTPFor(ctx context.Context, userID int64, password, code string) error {
	username, hash, err := s.userCredentials(ctx, userID)
	if err != nil {
		return err
	}
	ok, err := verifyPassword(password, hash)
	if err != nil || !ok {
		s.audit2FAFailure(ctx, "auth.2fa_disable_failed", userID, username, "invalid_password")
		return ErrInvalidCredentials
	}
	status, err := s.TOTPStatusFor(ctx, userID)
	if err != nil {
		return err
	}
	if !status.Enabled {
		return ErrTOTPNotEnabled
	}
	factor, remaining, err := s.consumeSecondFactorFor(ctx, userID, code)
	if err != nil {
		if errors.Is(err, ErrInvalidSecondFactor) {
			s.audit2FAFailure(ctx, "auth.2fa_disable_failed", userID, username, "invalid_code")
		}
		return err
	}
	if err := s.disableTransaction(ctx, userID); err != nil {
		return err
	}
	audit.Emit(ctx, audit.Event{Event: "auth.2fa_disabled", Actor: username,
		Extra: map[string]any{"factor": factor, "user_id": userID, "username": username}})
	if factor == "recovery" {
		audit.Emit(ctx, audit.Event{Event: "auth.recovery_code_used", Actor: username,
			Extra: map[string]any{"remaining": remaining, "context": "disable",
				"user_id": userID, "username": username}})
	}
	return nil
}

func (s *Service) disableTransaction(ctx context.Context, userID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("auth: begin disable: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM auth_totp WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("auth: disable TOTP: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM auth_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("auth: clear recovery codes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("auth: commit disable: %w", err)
	}
	return nil
}
