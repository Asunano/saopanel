package auth

// Interactive password changes. Two distinct operations share one credential
// check:
//
//   - ChangeOwnPassword: any signed-in human re-authenticates with the current
//     password, sets a new one, and keeps the browser session doing the change;
//   - AdminResetPassword: an administrator re-authenticates with their OWN
//     password and replaces another account's password. The target's old
//     password is not required (it is unknowable), which is exactly why the
//     acting administrator must prove presence again and why the target is
//     forced to rotate on next use.
//
// Neither function ever logs or returns a password. Hash comparisons stay in
// password.go; audit events carry only user ids, names and counts.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"saopanel/internal/core/audit"
)

var (
	// ErrInvalidCurrentPassword maps to 401 invalid_current_password. It is
	// deliberately distinct from a login failure so the UI can keep the user on
	// the same dialog instead of bouncing them to /login.
	ErrInvalidCurrentPassword = errors.New("auth: current password is incorrect")
	// ErrPasswordUnchanged prevents a no-op rotation that would otherwise look
	// like a successful security action.
	ErrPasswordUnchanged = errors.New("auth: new password must differ from the current one")
	// ErrAdminRequired is the service-side defence for the admin reset path.
	// The route is already administrator-only; this keeps a future caller from
	// bypassing the policy by calling the service directly.
	ErrAdminRequired = errors.New("auth: administrator role required")
)

// ChangeOwnPassword verifies the signed-in user's password, stores the new
// one, clears must_change_password and revokes every other session of that
// account. The current cookie is kept so the user is not logged out for doing
// the right thing.
func (s *Service) ChangeOwnPassword(ctx context.Context, userID int64, currentToken, currentPassword, newPassword string) (int64, error) {
	username, hash, err := s.userCredentials(ctx, userID)
	if err != nil {
		return 0, err
	}
	ok, err := verifyPassword(currentPassword, hash)
	if err != nil || !ok {
		s.auditPasswordFailure(ctx, "auth.password_change_failed", userID, username,
			"invalid_current_password")
		return 0, ErrInvalidCurrentPassword
	}
	// A no-op change is reported before the policy check: the inherited
	// password may predate the current policy, but repeating it is still not a
	// rotation and the UI should say why.
	if same, err := verifyPassword(newPassword, hash); err != nil {
		return 0, err
	} else if same {
		return 0, ErrPasswordUnchanged
	}
	if err := ValidatePassword(newPassword, username); err != nil {
		return 0, err
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return 0, err
	}
	now := s.now().Unix()
	revoked, err := s.setPasswordAndRevoke(ctx, userID, newHash, false, false, currentToken, now)
	if err != nil {
		return 0, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.password_changed", Actor: truncate(username, 200),
		Extra: map[string]any{"user_id": userID, "username": username,
			"sessions_revoked": revoked},
	})
	return revoked, nil
}

// AdminResetPassword replaces a target account's password after verifying the
// acting administrator's own password. All target sessions are revoked. When
// forceChange is true the target must rotate the password before normal use.
func (s *Service) AdminResetPassword(ctx context.Context, actorID, targetID int64,
	actingPassword, newPassword string, forceChange bool) (int64, error) {
	actorName, actorHash, err := s.actingAdminCredentials(ctx, actorID)
	if err != nil {
		return 0, err
	}
	ok, err := verifyPassword(actingPassword, actorHash)
	if err != nil || !ok {
		s.auditPasswordFailure(ctx, "auth.user_password_reset_failed", actorID, actorName,
			"invalid_current_password")
		return 0, ErrInvalidCurrentPassword
	}
	target, err := s.GetUser(ctx, targetID)
	if err != nil {
		return 0, err
	}
	if err := ValidatePassword(newPassword, target.Username); err != nil {
		return 0, err
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return 0, err
	}
	now := s.now().Unix()
	revoked, err := s.setPasswordAndRevoke(ctx, targetID, newHash, forceChange, false, "", now)
	if err != nil {
		return 0, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.user_password_reset", Actor: truncate(actorName, 200),
		Extra: map[string]any{"user_id": targetID, "username": target.Username,
			"actor_id": actorID, "force_change": forceChange,
			"sessions_revoked": revoked},
	})
	return revoked, nil
}

// actingAdminCredentials resolves the administrator that is performing a
// sensitive action. A disabled or demoted account cannot act even if its
// cookie raced the role change.
func (s *Service) actingAdminCredentials(ctx context.Context, actorID int64) (string, string, error) {
	var (
		username string
		hash     string
		role     string
		disabled int
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT username, password_hash, role, disabled FROM users WHERE id = ?`, actorID).
		Scan(&username, &hash, &role, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrUserNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("auth: read acting administrator: %w", err)
	}
	if disabled != 0 {
		return "", "", ErrUserNotFound
	}
	if !IsAdmin(role) {
		return "", "", ErrAdminRequired
	}
	return username, hash, nil
}

// setPasswordAndRevoke writes the credential, deletes the selected sessions
// and invalidates outstanding reset tokens in one transaction. A failure at
// any step leaves the old password and the old sessions consistent: either all
// three effects happened or none did.
func (s *Service) setPasswordAndRevoke(ctx context.Context, userID int64, newHash string,
	mustChange, clearSecondFactor bool, keepToken string, now int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("auth: begin password write: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, must_change_password = ?, updated_at = ?
		 WHERE id = ?`, newHash, boolInt(mustChange), now, userID); err != nil {
		return 0, fmt.Errorf("auth: write password: %w", err)
	}
	revoked, err := revokeSessionsOn(ctx, tx, userID, keepToken)
	if err != nil {
		return 0, err
	}
	if err := invalidateResetTokensOn(ctx, tx, userID, now); err != nil {
		return 0, err
	}
	if clearSecondFactor {
		if err := clearUserSecondFactorOn(ctx, tx, userID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("auth: commit password write: %w", err)
	}
	return revoked, nil
}

// revokeSessionsOn deletes every session of the account except keepToken. An
// empty keepToken revokes them all, which is the right fallback for a caller
// that could not supply the current cookie.
func revokeSessionsOn(ctx context.Context, ex passwordResetExecer, userID int64, keepToken string) (int64, error) {
	var (
		res sql.Result
		err error
	)
	if keepToken == "" {
		res, err = ex.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	} else {
		res, err = ex.ExecContext(ctx,
			`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`,
			userID, hashToken(keepToken))
	}
	if err != nil {
		return 0, fmt.Errorf("auth: revoke sessions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("auth: revoke sessions result: %w", err)
	}
	return n, nil
}

func (s *Service) auditPasswordFailure(ctx context.Context, event string, userID int64, username, reason string) {
	audit.Emit(ctx, audit.Event{Event: event, Actor: truncate(username, 200),
		Extra: map[string]any{"reason": reason, "user_id": userID, "username": username}})
}
