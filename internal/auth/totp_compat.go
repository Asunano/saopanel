package auth

// Compatibility wrappers for callers and tests written before 2FA became
// per-account. Each one resolves the first administrator and delegates to the
// explicit user-id method. New code must pass the session user id instead:
// these wrappers exist so the old test surface keeps compiling, not so a
// handler can manage somebody else's factor.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// defaultAdminID is the first administrator by id. It matches the migration
// target for the legacy singleton row.
func (s *Service) defaultAdminID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM users WHERE role = ? ORDER BY id LIMIT 1`, RoleAdmin).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoUser
	}
	if err != nil {
		return 0, fmt.Errorf("auth: read default administrator: %w", err)
	}
	return id, nil
}

// TOTPStatus reads the first administrator's status.
func (s *Service) TOTPStatus(ctx context.Context) (TOTPStatus, error) {
	id, err := s.defaultAdminID(ctx)
	if err != nil {
		return TOTPStatus{}, err
	}
	return s.TOTPStatusFor(ctx, id)
}

// BeginTOTPSetup starts setup for the first administrator.
func (s *Service) BeginTOTPSetup(ctx context.Context) (TOTPSetup, error) {
	id, err := s.defaultAdminID(ctx)
	if err != nil {
		return TOTPSetup{}, err
	}
	return s.BeginTOTPSetupFor(ctx, id)
}

// EnableTOTP enables the first administrator's pending factor.
func (s *Service) EnableTOTP(ctx context.Context, code, sessionToken string) (TOTPEnableResult, error) {
	id, err := s.defaultAdminID(ctx)
	if err != nil {
		return TOTPEnableResult{}, err
	}
	return s.EnableTOTPFor(ctx, id, code, sessionToken)
}

// DisableTOTP disables the first administrator's factor.
func (s *Service) DisableTOTP(ctx context.Context, password, code string) error {
	id, err := s.defaultAdminID(ctx)
	if err != nil {
		return err
	}
	return s.DisableTOTPFor(ctx, id, password, code)
}

// RegenerateRecoveryCodes rotates the first administrator's recovery codes.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, password, code string) (TOTPRecoveryResult, error) {
	id, err := s.defaultAdminID(ctx)
	if err != nil {
		return TOTPRecoveryResult{}, err
	}
	return s.RegenerateRecoveryCodesFor(ctx, id, password, code)
}

// remainingRecoveryCodes is the legacy test helper for the default admin.
func (s *Service) remainingRecoveryCodes(ctx context.Context) (int, error) {
	id, err := s.defaultAdminID(ctx)
	if err != nil {
		return 0, err
	}
	return s.remainingRecoveryCodesFor(ctx, id)
}
