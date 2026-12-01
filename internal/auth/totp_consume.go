package auth

// Second-factor consumption for one account. Split from totp_store.go so
// each transition file stays inside the size budget.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// consumeSecondFactorFor tries a TOTP and then a recovery code. The returned
// factor is only for the audit trail; callers answer a failure generically.
func (s *Service) consumeSecondFactorFor(ctx context.Context, userID int64, code string) (string, int, error) {
	if len(s.totpKey) == 0 {
		return "", 0, ErrTOTPUnavailable
	}
	var (
		cipher  string
		enabled int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT secret_cipher, enabled FROM auth_totp WHERE user_id = ?`, userID).
		Scan(&cipher, &enabled)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && enabled == 0) {
		return "", 0, ErrTOTPNotEnabled
	}
	if err != nil {
		return "", 0, fmt.Errorf("auth: read TOTP factor: %w", err)
	}
	secret, err := openAuthSecret(s.totpKey, cipher)
	if err != nil {
		return "", 0, err
	}
	raw, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", 0, err
	}
	if step, valid := verifyTOTP(raw, code, s.now()); valid {
		claimed, err := s.claimStep(ctx, userID, step)
		if err != nil {
			return "", 0, err
		}
		if claimed {
			return "totp", 0, nil
		}
	}
	used, err := s.useRecoveryCode(ctx, userID, code)
	if err != nil {
		return "", 0, err
	}
	if used {
		remaining, err := s.remainingRecoveryCodesFor(ctx, userID)
		if err != nil {
			return "", 0, err
		}
		return "recovery", remaining, nil
	}
	return "", 0, ErrInvalidSecondFactor
}

// claimStep is the anti-replay point. It succeeds for exactly one request per
// time step, and only for a step newer than every previously used step.
func (s *Service) claimStep(ctx context.Context, userID, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE auth_totp
		    SET last_used_step = ?, updated_at = ?
		  WHERE user_id = ? AND enabled = 1 AND last_used_step < ?`,
		step, s.now().Unix(), userID, step)
	if err != nil {
		return false, fmt.Errorf("auth: claim TOTP step: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("auth: claim TOTP step result: %w", err)
	}
	return n == 1, nil
}

func (s *Service) useRecoveryCode(ctx context.Context, userID int64, code string) (bool, error) {
	normalized := normalizeRecoveryCode(code)
	if normalized == "" {
		return false, nil
	}
	hash := hashRecoveryCode(normalized)
	res, err := s.db.ExecContext(ctx,
		`UPDATE auth_recovery_codes SET used_at = ?
		  WHERE user_id = ? AND code_hash = ? AND used_at = 0`,
		s.now().Unix(), userID, hash)
	if err != nil {
		return false, fmt.Errorf("auth: use recovery code: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("auth: use recovery code result: %w", err)
	}
	return n == 1, nil
}

func (s *Service) remainingRecoveryCodesFor(ctx context.Context, userID int64) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM auth_recovery_codes WHERE user_id = ? AND used_at = 0`,
		userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("auth: count recovery codes: %w", err)
	}
	return n, nil
}
