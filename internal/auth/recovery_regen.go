package auth

// Recovery-code rotation for one account's enabled TOTP factor.
//
// Regeneration is as sensitive as disabling 2FA: it can lock the legitimate
// account owner out of the recovery path. It therefore requires that account's
// password plus a live TOTP or unused recovery code, and the old set is
// replaced in one transaction. The new plaintext is returned once and never
// stored or audited.

import (
	"context"
	"errors"
	"fmt"

	"saopanel/internal/core/audit"
)

// TOTPRecoveryResult is the one response that contains the new plaintext.
type TOTPRecoveryResult struct {
	RecoveryCodes []string `json:"recovery_codes"`
	Remaining     int      `json:"remaining"`
	RegeneratedAt int64    `json:"regenerated_at"`
}

// RegenerateRecoveryCodesFor replaces all recovery codes of one account
// without changing its TOTP secret, enabled flag or enabled_at timestamp.
func (s *Service) RegenerateRecoveryCodesFor(ctx context.Context, userID int64, password, code string) (TOTPRecoveryResult, error) {
	username, hash, err := s.userCredentials(ctx, userID)
	if err != nil {
		return TOTPRecoveryResult{}, err
	}
	ok, err := verifyPassword(password, hash)
	if err != nil || !ok {
		s.audit2FAFailure(ctx, "auth.recovery_regenerate_failed", userID, username, "invalid_password")
		return TOTPRecoveryResult{}, ErrInvalidCredentials
	}
	status, err := s.TOTPStatusFor(ctx, userID)
	if err != nil {
		return TOTPRecoveryResult{}, err
	}
	if !status.Enabled {
		return TOTPRecoveryResult{}, ErrTOTPNotEnabled
	}
	factor, _, err := s.consumeSecondFactorFor(ctx, userID, code)
	if err != nil {
		if errors.Is(err, ErrInvalidSecondFactor) {
			s.audit2FAFailure(ctx, "auth.recovery_regenerate_failed", userID, username, "invalid_code")
		}
		return TOTPRecoveryResult{}, err
	}
	codes, hashes, err := generateRecoveryCodes()
	if err != nil {
		return TOTPRecoveryResult{}, err
	}
	now := s.now().Unix()
	if err := s.storeRecoveryCodesFor(ctx, userID, hashes, now); err != nil {
		return TOTPRecoveryResult{}, err
	}
	audit.Emit(ctx, audit.Event{Event: "auth.recovery_codes_regenerated", Actor: username,
		Extra: map[string]any{"factor": factor, "count": len(codes),
			"user_id": userID, "username": username}})
	return TOTPRecoveryResult{
		RecoveryCodes: codes,
		Remaining:     len(codes),
		RegeneratedAt: now,
	}, nil
}

func (s *Service) storeRecoveryCodesFor(ctx context.Context, userID int64, hashes []string, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("auth: begin recovery regeneration: %w", err)
	}
	defer tx.Rollback()
	if err := replaceRecoveryCodes(ctx, tx, userID, hashes, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("auth: commit recovery regeneration: %w", err)
	}
	return nil
}
