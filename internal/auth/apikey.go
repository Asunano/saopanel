package auth

// Script API keys. A key is `pk_` + 32 random bytes, shown once. The database
// stores only its SHA-256 and a short prefix for the list UI, so a database
// dump cannot be replayed as a credential.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/audit"
)

var (
	ErrAPIKeyNotFound = errors.New("auth: api key not found")
	ErrAPIKeyName     = errors.New("auth: api key name must be 1-64 characters")
	ErrAPIKeyExpiry   = errors.New("auth: api key expiry must be in the future")
)

// APIKey is the safe read model: no hash, no plaintext.
type APIKey struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Role       string   `json:"role"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"created_at"`
	LastUsedAt int64    `json:"last_used_at"`
	ExpiresAt  int64    `json:"expires_at"`
}

// APIKeyCreate is the create payload.
type APIKeyCreate struct {
	Name      string
	Role      string
	Scopes    []string
	ExpiresAt int64
}

// CreateAPIKey returns the plaintext token to the caller exactly once.
func (s *Service) CreateAPIKey(ctx context.Context, actor string, in APIKeyCreate) (APIKey, string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 64 {
		return APIKey{}, "", ErrAPIKeyName
	}
	role := strings.TrimSpace(in.Role)
	if !ValidRole(role) {
		return APIKey{}, "", ErrRoleInvalid
	}
	scopes, err := NormalizeScopes(in.Scopes)
	if err != nil {
		return APIKey{}, "", err
	}
	if err := scopesAllowedForRole(role, scopes); err != nil {
		return APIKey{}, "", err
	}
	now := s.now()
	if in.ExpiresAt != 0 {
		exp := time.Unix(in.ExpiresAt, 0)
		if !exp.After(now) {
			return APIKey{}, "", ErrAPIKeyExpiry
		}
	}
	token, err := newAPIKeyToken()
	if err != nil {
		return APIKey{}, "", err
	}
	rawScopes, _ := json.Marshal(scopes)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO sp_api_keys
		    (name, prefix, hash, role, scopes_json, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		name, apiKeyPrefix(token), hashToken(token), role, string(rawScopes),
		now.Unix(), in.ExpiresAt)
	if err != nil {
		return APIKey{}, "", fmt.Errorf("auth: create api key: %w", err)
	}
	id, _ := res.LastInsertId()
	audit.Emit(ctx, audit.Event{
		Event: "auth.apikey_created", Actor: truncate(actor, 200),
		Extra: map[string]any{"key_id": id, "name": name, "role": role,
			"scopes": scopes, "expires_at": in.ExpiresAt},
	})
	return APIKey{ID: id, Name: name, Prefix: apiKeyPrefix(token), Role: role,
		Scopes: scopes, CreatedAt: now.Unix(), ExpiresAt: in.ExpiresAt}, token, nil
}

// ListAPIKeys returns active keys. Revoked rows stay in the table for audit
// history but do not clutter the management screen.
func (s *Service) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, prefix, role, scopes_json, created_at, last_used_at, expires_at
		FROM sp_api_keys WHERE revoked_at = 0 ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("auth: list api keys: %w", err)
	}
	defer rows.Close()
	out := make([]APIKey, 0, 4)
	for rows.Next() {
		var (
			k      APIKey
			scopes string
		)
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.Role, &scopes,
			&k.CreatedAt, &k.LastUsedAt, &k.ExpiresAt); err != nil {
			return nil, fmt.Errorf("auth: scan api key: %w", err)
		}
		k.Scopes = parseScopes(scopes)
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: read api keys: %w", err)
	}
	return out, nil
}

// RevokeAPIKey marks a key dead. The row is kept for the audit trail.
func (s *Service) RevokeAPIKey(ctx context.Context, actor string, id int64) error {
	var name, prefix string
	err := s.db.QueryRowContext(ctx,
		`SELECT name, prefix FROM sp_api_keys WHERE id = ? AND revoked_at = 0`, id).
		Scan(&name, &prefix)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrAPIKeyNotFound
	}
	if err != nil {
		return fmt.Errorf("auth: read api key: %w", err)
	}
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE sp_api_keys SET revoked_at = ? WHERE id = ? AND revoked_at = 0`, now, id)
	if err != nil {
		return fmt.Errorf("auth: revoke api key: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAPIKeyNotFound
	}
	audit.Emit(ctx, audit.Event{
		Event: "auth.apikey_revoked", Actor: truncate(actor, 200),
		Extra: map[string]any{"key_id": id, "name": name, "prefix": prefix},
	})
	return nil
}

// AuthenticateAPIKey resolves a Bearer token. The actor is `key:<name>` so an
// audit reader can tell a script from a human with the same role.
func (s *Service) AuthenticateAPIKey(ctx context.Context, token string) (User, bool, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, "pk_") {
		return User{}, false, nil
	}
	var (
		id         int64
		name       string
		role       string
		scopesRaw  string
		expiresAt  int64
		revokedAt  int64
		lastUsedAt int64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, role, scopes_json, expires_at, revoked_at, last_used_at
		FROM sp_api_keys WHERE hash = ?`, hashToken(token)).
		Scan(&id, &name, &role, &scopesRaw, &expiresAt, &revokedAt, &lastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, fmt.Errorf("auth: read api key: %w", err)
	}
	now := s.now()
	if revokedAt != 0 || (expiresAt != 0 && now.Unix() >= expiresAt) {
		return User{}, false, nil
	}
	if !ValidRole(role) {
		return User{}, false, nil
	}
	if now.Unix()-lastUsedAt >= 60 {
		_, _ = s.db.ExecContext(ctx,
			`UPDATE sp_api_keys SET last_used_at = ? WHERE id = ? AND last_used_at < ?`,
			now.Unix(), id, now.Unix()-60)
	}
	return User{
		// A key is not a users row: leave User.ID zero so callers cannot
		// mistake the key id for an account id (self-delete guards etc.).
		Username: "key:" + name, Role: role,
		Scopes: parseScopes(scopesRaw), APIKey: true, KeyName: name,
	}, true, nil
}

// ParseAPIKeyID accepts only a positive decimal id.
func ParseAPIKeyID(raw string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func newAPIKeyToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("auth: generate api key: %w", err)
	}
	return "pk_" + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func apiKeyPrefix(token string) string {
	const n = 12
	if len(token) <= n {
		return token
	}
	return token[:n]
}
