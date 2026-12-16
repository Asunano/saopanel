// Panel client keys: the panel-side trust anchor for panel -> agent JWTs.
//
// Repository only (P5b-1), table panel_client_keys (0041); public_key is
// unpadded base64url over the raw 32-byte key. JWT mint/verify is later, and
// the table has no unique kid index so CreateClientKey checks it itself.
package nodehub

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const (
	ClientKeyKindPanel = "panel"
	ClientKeyKindApp   = "app"
	ClientKeyKindCLI   = "cli"

	clientKeyIDPrefix    = "pc_"
	clientKeyKidPrefix   = "pk_"
	clientKeyKidHexBytes = 16 // hex chars of the public-key SHA-256
)

// ErrConflict also covers a duplicate kid/client_id.
var (
	ErrConflict         = errors.New("panel client key: conflict")
	ErrInvalidClientKey = errors.New("panel client key: invalid")
)

var clientKeyReadScopes = map[string]bool{
	"*:read": true, "inventory:read": true, "sites:read": true,
	"apps:read": true, "databases:read": true, "cron:read": true,
	"files:read": true, "logs:read": true, "services:read": true,
	"containers:read": true, "redis:read": true, "security:read": true,
	"jobs:read": true, "events:read": true, "audit:read": true,
}

// ClientKey is one row; empty NodeIDs means "all nodes".
type ClientKey struct {
	ClientID   string    `json:"client_id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Kid        string    `json:"kid"`
	PublicKey  []byte    `json:"public_key"`
	Scopes     []string  `json:"scopes"`
	NodeIDs    []string  `json:"node_ids"`
	Enabled    bool      `json:"enabled"`
	KeyEpoch   int       `json:"key_epoch"`
	CreatedAt  time.Time `json:"created_at"`
	RevokedAt  time.Time `json:"revoked_at,omitempty"`
	LastUsedAt time.Time `json:"last_used_at,omitempty"`
}

// CreateClientKeyInput: empty ClientID/Kid are generated; Enabled nil is true.
type CreateClientKeyInput struct {
	ClientID  string
	Name      string
	Kind      string
	Kid       string
	PublicKey []byte
	Scopes    []string
	NodeIDs   []string
	Enabled   *bool
}

const clientKeyColumns = "client_id, name, kind, kid, public_key, scopes_json, node_ids_json, enabled, key_epoch, created_at, COALESCE(revoked_at, ''), COALESCE(last_used_at, '')"

// CreateClientKey stores one key; a repeated kid/client_id is ErrConflict.
func (r *Registry) CreateClientKey(ctx context.Context, in CreateClientKeyInput) (ClientKey, error) {
	db, err := r.identityDB()
	if err != nil {
		return ClientKey{}, err
	}
	key, err := prepareClientKey(in)
	if err != nil {
		return ClientKey{}, err
	}
	scopesJSON, _ := json.Marshal(key.Scopes)
	nodesJSON, _ := json.Marshal(key.NodeIDs)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return ClientKey{}, fmt.Errorf("create client key: %w", err)
	}
	defer tx.Rollback()
	taken, err := clientKeyTaken(ctx, tx, "kid", key.Kid)
	if err != nil {
		return ClientKey{}, err
	}
	if taken {
		return ClientKey{}, fmt.Errorf("%w: kid %q is already registered", ErrConflict, key.Kid)
	}
	if key.ClientID, err = reserveClientKeyID(ctx, tx, key.ClientID); err != nil {
		return ClientKey{}, err
	}
	enabled := 0
	if key.Enabled {
		enabled = 1
	}
	now := r.identityNow()
	_, err = tx.ExecContext(ctx, `INSERT INTO panel_client_keys
		(client_id, name, kind, kid, public_key, scopes_json, node_ids_json,
		 enabled, key_epoch, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		key.ClientID, key.Name, key.Kind, key.Kid,
		base64.RawURLEncoding.EncodeToString(key.PublicKey),
		string(scopesJSON), string(nodesJSON),
		enabled, identityTime(now))
	if err != nil {
		return ClientKey{}, fmt.Errorf("create client key: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ClientKey{}, fmt.Errorf("create client key: %w", err)
	}
	key.KeyEpoch, key.CreatedAt = 1, now
	return key, nil
}

func prepareClientKey(in CreateClientKeyInput) (ClientKey, error) {
	pub, err := normalizeClientKeyPublicKey(in.PublicKey)
	if err != nil {
		return ClientKey{}, err
	}
	kind, err := normalizeClientKeyKind(in.Kind)
	if err != nil {
		return ClientKey{}, err
	}
	scopes, err := normalizeClientKeyScopes(in.Scopes)
	if err != nil {
		return ClientKey{}, err
	}
	nodes, err := normalizeClientKeyNodeIDs(in.NodeIDs)
	if err != nil {
		return ClientKey{}, err
	}
	kid, err := normalizeClientKeyKid(in.Kid, pub)
	if err != nil {
		return ClientKey{}, err
	}
	clientID := strings.TrimSpace(in.ClientID)
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return ClientKey{
		ClientID: clientID, Name: strings.TrimSpace(in.Name), Kind: kind,
		Kid: kid, PublicKey: pub, Scopes: scopes, NodeIDs: nodes, Enabled: enabled,
	}, nil
}

func (r *Registry) ListClientKeys(ctx context.Context) ([]ClientKey, error) {
	db, err := r.identityDB()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	rows, err := db.SQL().QueryContext(ctx, `SELECT `+clientKeyColumns+
		` FROM panel_client_keys ORDER BY created_at DESC, client_id`)
	if err != nil {
		return nil, fmt.Errorf("list client keys: %w", err)
	}
	defer rows.Close()
	out := make([]ClientKey, 0)
	for rows.Next() {
		key, err := scanClientKey(rows)
		if err != nil {
			return nil, fmt.Errorf("scan client key: %w", err)
		}
		out = append(out, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list client keys: %w", err)
	}
	return out, nil
}

func (r *Registry) GetClientKey(ctx context.Context, clientID string) (ClientKey, error) {
	db, err := r.identityDB()
	if err != nil {
		return ClientKey{}, err
	}
	clientID = strings.TrimSpace(clientID)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	key, err := scanClientKey(db.SQL().QueryRowContext(ctx,
		`SELECT `+clientKeyColumns+` FROM panel_client_keys WHERE client_id = ?`, clientID))
	if errors.Is(err, sql.ErrNoRows) {
		return ClientKey{}, ErrNotFound
	}
	if err != nil {
		return ClientKey{}, fmt.Errorf("get client key: %w", err)
	}
	return key, nil
}

func (r *Registry) ResolveClientKey(ctx context.Context, kid string) (ClientKey, error) {
	db, err := r.identityDB()
	if err != nil {
		return ClientKey{}, err
	}
	kid = strings.TrimSpace(kid)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	key, err := scanClientKey(db.SQL().QueryRowContext(ctx,
		`SELECT `+clientKeyColumns+` FROM panel_client_keys WHERE kid = ? LIMIT 1`, kid))
	if errors.Is(err, sql.ErrNoRows) {
		return ClientKey{}, ErrNotFound
	}
	if err != nil {
		return ClientKey{}, fmt.Errorf("resolve client key: %w", err)
	}
	if !key.RevokedAt.IsZero() || !key.Enabled {
		return ClientKey{}, ErrNotFound
	}
	return key, nil
}

// SetEnabled flips the flag; a revoked row is terminal (ErrConflict).
func (r *Registry) SetEnabled(ctx context.Context, clientID string, enabled bool) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	clientID = strings.TrimSpace(clientID)
	flag := 0
	if enabled {
		flag = 1
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := db.SQL().ExecContext(ctx,
		`UPDATE panel_client_keys SET enabled = ? WHERE client_id = ? AND revoked_at IS NULL`,
		flag, clientID)
	if err != nil {
		return fmt.Errorf("set client key enabled: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	if _, err := r.GetClientKey(ctx, clientID); err != nil {
		return err
	}
	return fmt.Errorf("%w: client_id %q is revoked", ErrConflict, clientID)
}

// RevokeClientKey disables and stamps a row once; a repeat keeps the stamp.
func (r *Registry) RevokeClientKey(ctx context.Context, clientID string) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	clientID = strings.TrimSpace(clientID)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := db.SQL().ExecContext(ctx,
		`UPDATE panel_client_keys SET revoked_at = ?, enabled = 0
		 WHERE client_id = ? AND revoked_at IS NULL`,
		identityTime(r.identityNow()), clientID)
	if err != nil {
		return fmt.Errorf("revoke client key: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = r.GetClientKey(ctx, clientID)
	return err
}

func normalizeClientKeyPublicKey(pub []byte) ([]byte, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: public key must be %d raw bytes, got %d",
			ErrInvalidClientKey, ed25519.PublicKeySize, len(pub))
	}
	return append([]byte(nil), pub...), nil
}

func normalizeClientKeyKind(kind string) (string, error) {
	switch kind = strings.TrimSpace(kind); kind {
	case "":
		return ClientKeyKindPanel, nil
	case ClientKeyKindPanel, ClientKeyKindApp, ClientKeyKindCLI:
		return kind, nil
	default:
		return "", fmt.Errorf("%w: kind must be panel, app or cli", ErrInvalidClientKey)
	}
}

func normalizeClientKeyScopes(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("%w: at least one scope is required", ErrInvalidClientKey)
	}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		scope := strings.TrimSpace(raw)
		if scope == "" || !clientKeyReadScopes[scope] {
			return nil, fmt.Errorf("%w: scope %q is not a P5b read scope", ErrInvalidClientKey, scope)
		}
		out = append(out, scope)
	}
	return out, nil
}

func normalizeClientKeyNodeIDs(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		id, err := protocol.NormalizeNodeID(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidClientKey, err)
		}
		out = append(out, id)
	}
	return out, nil
}

func normalizeClientKeyKid(kid string, pub []byte) (string, error) {
	kid = strings.TrimSpace(kid)
	if kid == "" {
		kid = clientKeyKidPrefix + identityHash(string(pub))[:clientKeyKidHexBytes]
	}
	return kid, nil
}

func reserveClientKeyID(ctx context.Context, tx *sql.Tx, requested string) (string, error) {
	id := requested
	if id == "" {
		generated, _, err := newIdentitySecret(clientKeyIDPrefix)
		if err != nil {
			return "", err
		}
		id = generated
	}
	taken, err := clientKeyTaken(ctx, tx, "client_id", id)
	if err != nil {
		return "", err
	}
	if taken {
		return "", fmt.Errorf("%w: client_id %q already exists", ErrConflict, id)
	}
	return id, nil
}

func clientKeyTaken(ctx context.Context, tx *sql.Tx, column, value string) (bool, error) {
	var one int
	err := tx.QueryRowContext(ctx,
		`SELECT 1 FROM panel_client_keys WHERE `+column+` = ? LIMIT 1`, value).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("check %s: %w", column, err)
	default:
		return true, nil
	}
}

func decodeClientKeyPublicKey(text string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("decode public key: got %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return raw, nil
}

func scanClientKey(row rowScanner) (ClientKey, error) {
	var key ClientKey
	var pub, scopes, nodes, created, revoked, used string
	var enabled int
	err := row.Scan(&key.ClientID, &key.Name, &key.Kind, &key.Kid, &pub,
		&scopes, &nodes, &enabled, &key.KeyEpoch, &created, &revoked, &used)
	if err != nil {
		return ClientKey{}, err
	}
	if key.PublicKey, err = decodeClientKeyPublicKey(pub); err != nil {
		return ClientKey{}, fmt.Errorf("client key %q: %w", key.ClientID, err)
	}
	key.Scopes, key.NodeIDs = []string{}, []string{}
	if err := json.Unmarshal([]byte(scopes), &key.Scopes); err != nil {
		return ClientKey{}, fmt.Errorf("client key %q scopes: %w", key.ClientID, err)
	}
	if err := json.Unmarshal([]byte(nodes), &key.NodeIDs); err != nil {
		return ClientKey{}, fmt.Errorf("client key %q nodes: %w", key.ClientID, err)
	}
	key.Enabled = enabled != 0
	key.CreatedAt, key.RevokedAt = parseIdentityTime(created), parseIdentityTime(revoked)
	key.LastUsedAt = parseIdentityTime(used)
	return key, nil
}
