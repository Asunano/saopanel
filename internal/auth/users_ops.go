package auth

// Account deletion and the last-admin invariant. Kept apart from users.go so
// each file stays inside the 400-line budget. Password resets live in
// password_manage.go / password_reset.go and always require re-authentication
// or a one-time token.

import (
	"context"
	"errors"
	"fmt"

	"saopanel/internal/core/audit"
)

// DeleteUser removes an account and its sessions. It refuses to delete the
// signed-in account or the last active administrator.
func (s *Service) DeleteUser(ctx context.Context, actor string, currentUserID, id int64) error {
	if id == currentUserID {
		return ErrCannotDeleteSelf
	}
	u, err := s.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if u.Role == RoleAdmin && !u.Disabled {
		n, err := s.otherActiveAdmins(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrLastAdmin
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return fmt.Errorf("auth: delete sessions: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM users
		WHERE id = ?
		  AND NOT (role = ? AND disabled = 0
		           AND (SELECT COUNT(1) FROM users
		                 WHERE role = ? AND disabled = 0 AND id <> ?) = 0)`,
		id, RoleAdmin, RoleAdmin, id)
	if err != nil {
		return fmt.Errorf("auth: delete user: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("auth: delete user result: %w", err)
	}
	if n == 0 {
		if _, err := s.GetUser(ctx, id); errors.Is(err, ErrUserNotFound) {
			return ErrUserNotFound
		}
		return ErrLastAdmin
	}
	// The new schema cascades, but an upgrade from a pre-0038 database may
	// still carry the old tables until the migration runs. Deleting here keeps
	// the invariant true either way.
	if err := s.clearUserSecondFactor(ctx, id); err != nil {
		return err
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.user_deleted", Actor: truncate(actor, 200),
		Extra: map[string]any{"user_id": id, "username": u.Username},
	})
	return nil
}

// checkActiveAdmin is used by tests and future role changes.
func (s *Service) checkActiveAdmin(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM users WHERE role = ? AND disabled = 0`, RoleAdmin).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
