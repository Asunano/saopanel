package auth

// Multi-user account administration. v1 shipped a single administrator; this
// file turns the reserved users.role column into an enforced role and adds the
// disabled/scopes columns from migration 0037. The existing administrator row
// is untouched: it is already role='admin', and no password or TOTP is moved.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"saopanel/internal/core/audit"
)

var (
	ErrUserNotFound     = errors.New("auth: user not found")
	ErrUsernameTaken    = errors.New("auth: username is already taken")
	ErrRoleInvalid      = errors.New("auth: role must be admin, operator or viewer")
	ErrScopeInvalid     = errors.New("auth: unknown scope")
	ErrLastAdmin        = errors.New("auth: cannot remove the last active administrator")
	ErrCannotDeleteSelf = errors.New("auth: cannot delete the account you are signed in as")
	ErrPasswordPolicy   = errors.New(
		"auth: password must be at least 10 characters and mix at least three of " +
			"lowercase, uppercase, digits and symbols; it must not contain the username")
)

// UserInfo is the safe read model for the account list. It never carries a
// password hash, TOTP secret or session token.
type UserInfo struct {
	ID       int64    `json:"id"`
	Username string   `json:"username"`
	Role     string   `json:"role"`
	Scopes   []string `json:"scopes"`
	Disabled bool     `json:"disabled"`
	// MustChangePassword mirrors users.must_change_password: an admin reset or
	// root recovery forces a rotation before the account can use the panel.
	MustChangePassword bool  `json:"must_change_password"`
	CreatedAt          int64 `json:"created_at"`
	UpdatedAt          int64 `json:"updated_at"`
	LastLoginAt        int64 `json:"last_login_at"`
	Self               bool  `json:"self,omitempty"`
}

// UserCreate is the create payload. Password is plaintext only in memory.
type UserCreate struct {
	Username string
	Password string
	Role     string
	Scopes   []string
}

// UserPatch is a partial update; nil fields are left alone.
type UserPatch struct {
	Role     *string
	Disabled *bool
	Scopes   *[]string
}

// ListUsers returns every account, oldest first.
func (s *Service) ListUsers(ctx context.Context) ([]UserInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, role, scopes_json, disabled, must_change_password <> 0,
		       created_at, updated_at, last_login_at
		FROM users ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("auth: list users: %w", err)
	}
	defer rows.Close()

	out := make([]UserInfo, 0, 4)
	for rows.Next() {
		u, err := scanUserInfo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: read users: %w", err)
	}
	return out, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUserInfo(row rowScanner) (UserInfo, error) {
	var (
		u        UserInfo
		scopes   string
		disabled int
	)
	if err := row.Scan(&u.ID, &u.Username, &u.Role, &scopes, &disabled, &u.MustChangePassword,
		&u.CreatedAt, &u.UpdatedAt, &u.LastLoginAt); err != nil {
		return UserInfo{}, fmt.Errorf("auth: scan user: %w", err)
	}
	u.Scopes = parseScopes(scopes)
	u.Disabled = disabled != 0
	return u, nil
}

// CreateUser adds an operator, viewer or another administrator. The first
// account still comes from Setup.
func (s *Service) CreateUser(ctx context.Context, actor string, in UserCreate) (UserInfo, error) {
	username := strings.TrimSpace(in.Username)
	if err := checkUsername(username); err != nil {
		return UserInfo{}, err
	}
	if err := ValidatePassword(in.Password, username); err != nil {
		return UserInfo{}, err
	}
	role := strings.TrimSpace(in.Role)
	if !ValidRole(role) {
		return UserInfo{}, ErrRoleInvalid
	}
	scopes, err := NormalizeScopes(in.Scopes)
	if err != nil {
		return UserInfo{}, err
	}
	if err := scopesAllowedForRole(role, scopes); err != nil {
		return UserInfo{}, err
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return UserInfo{}, err
	}
	now := s.now().Unix()
	rawScopes, _ := json.Marshal(scopes)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO users (username, password_hash, role, scopes_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		username, hash, role, string(rawScopes), now, now)
	if err != nil {
		if isUniqueViolation(err) {
			return UserInfo{}, ErrUsernameTaken
		}
		return UserInfo{}, fmt.Errorf("auth: create user: %w", err)
	}
	id, _ := res.LastInsertId()
	audit.Emit(ctx, audit.Event{
		Event: "auth.user_created", Actor: truncate(actor, 200),
		Extra: map[string]any{"user_id": id, "username": username, "role": role},
	})
	return UserInfo{ID: id, Username: username, Role: role, Scopes: scopes,
		CreatedAt: now, UpdatedAt: now}, nil
}

// UpdateUser changes role, disabled state or scopes. It refuses to demote or
// disable the last remaining active administrator.
func (s *Service) UpdateUser(ctx context.Context, actor string, id int64, in UserPatch) (UserInfo, error) {
	cur, err := s.GetUser(ctx, id)
	if err != nil {
		return UserInfo{}, err
	}
	role, disabled, scopes, err := resolveUserPatch(cur, in)
	if err != nil {
		return UserInfo{}, err
	}
	removesAdmin := cur.Role == RoleAdmin && !cur.Disabled && (role != RoleAdmin || disabled)
	if removesAdmin {
		n, err := s.otherActiveAdmins(ctx, id)
		if err != nil {
			return UserInfo{}, err
		}
		if n == 0 {
			return UserInfo{}, ErrLastAdmin
		}
	}
	rawScopes, _ := json.Marshal(scopes)
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET role = ?, scopes_json = ?, disabled = ?, updated_at = ?
		WHERE id = ?
		  AND (? = 0 OR (SELECT COUNT(1) FROM users
		                  WHERE role = ? AND disabled = 0 AND id <> ?) > 0)`,
		role, string(rawScopes), boolInt(disabled), now, id,
		boolInt(removesAdmin), RoleAdmin, id)
	if err != nil {
		return UserInfo{}, fmt.Errorf("auth: update user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetUser(ctx, id); errors.Is(err, ErrUserNotFound) {
			return UserInfo{}, ErrUserNotFound
		}
		return UserInfo{}, ErrLastAdmin
	}
	// A disabled account must not keep a live cookie.
	if disabled {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
		// Re-enabling an account must not resurrect a factor the previous
		// owner may still have in an authenticator. It has to be set up again.
		if err := s.clearUserSecondFactor(ctx, id); err != nil {
			return UserInfo{}, err
		}
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.user_updated", Actor: truncate(actor, 200),
		Extra: map[string]any{"user_id": id, "username": cur.Username,
			"role": role, "disabled": disabled},
	})
	cur.Role, cur.Scopes, cur.Disabled, cur.UpdatedAt = role, scopes, disabled, now
	return cur, nil
}

// resolveUserPatch merges a partial update over the current row and validates
// the fields that changed. Extracted to keep UpdateUser inside the function
// budget.
func resolveUserPatch(cur UserInfo, in UserPatch) (string, bool, []string, error) {
	role := cur.Role
	if in.Role != nil {
		role = strings.TrimSpace(*in.Role)
		if !ValidRole(role) {
			return "", false, nil, ErrRoleInvalid
		}
	}
	disabled := cur.Disabled
	if in.Disabled != nil {
		disabled = *in.Disabled
	}
	scopes := cur.Scopes
	if in.Scopes != nil {
		normalized, err := NormalizeScopes(*in.Scopes)
		if err != nil {
			return "", false, nil, err
		}
		scopes = normalized
	}
	if err := scopesAllowedForRole(role, scopes); err != nil {
		return "", false, nil, err
	}
	return role, disabled, scopes, nil
}

// GetUser reads one account for the update path.
func (s *Service) GetUser(ctx context.Context, id int64) (UserInfo, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, role, scopes_json, disabled, must_change_password <> 0,
		       created_at, updated_at, last_login_at
		FROM users WHERE id = ?`, id)
	u, err := scanUserInfo(row)
	if errors.Is(err, sql.ErrNoRows) {
		return UserInfo{}, ErrUserNotFound
	}
	if err != nil {
		return UserInfo{}, err
	}
	return u, nil
}

// otherActiveAdmins counts enabled administrators other than id.
func (s *Service) otherActiveAdmins(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM users WHERE role = ? AND disabled = 0 AND id <> ?`,
		RoleAdmin, id).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("auth: count administrators: %w", err)
	}
	return n, nil
}

// ValidatePassword enforces the v1.x password policy for new/reset accounts.
func ValidatePassword(password, username string) error {
	if len(password) < 10 || len(password) > 200 {
		return ErrPasswordPolicy
	}
	if username != "" && strings.Contains(strings.ToLower(password), strings.ToLower(username)) {
		return ErrPasswordPolicy
	}
	var lower, upper, digit, symbol bool
	for _, r := range password {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			symbol = true
		}
	}
	classes := 0
	for _, ok := range []bool{lower, upper, digit, symbol} {
		if ok {
			classes++
		}
	}
	if classes < 3 {
		return ErrPasswordPolicy
	}
	return nil
}

// NormalizeScopes validates and de-duplicates a scope list.
func NormalizeScopes(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if s != ScopeDestructive {
			return nil, ErrScopeInvalid
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out, nil
}

func scopesAllowedForRole(role string, scopes []string) error {
	if AllowsDestructive(scopes) && role != RoleAdmin {
		return ErrScopeInvalid
	}
	return nil
}

func parseScopes(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func isUniqueViolation(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "constraint")
}
