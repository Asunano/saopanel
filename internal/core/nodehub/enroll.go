// Enrollment and node-credential storage: the durable half of node identity.
//
// Both secrets are returned as plaintext exactly once, when they are minted;
// the panel stores only sha256 hex. Tokens are single use and bound to a
// node_id. Credentials keep one current row per node and retire the previous
// one for a short overlap so a rotation does not drop the agent offline.
//
// Methods hang off Registry because it already owns the panel database and the
// injectable clock. Tables are node_enrollments/node_credentials (0041);
// nodes.credential_* is updated by the enrollment/auth path, not here.
package nodehub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

// Typed identity errors. The API maps used/mismatch/revoked to 409, expired to
// 410, and not-found to the generic invalid-token response.
var (
	ErrNotFound     = errors.New("node identity: not found")
	ErrUsed         = errors.New("node identity: enrollment already used")
	ErrExpired      = errors.New("node identity: token expired")
	ErrNodeMismatch = errors.New("node identity: token bound to another node")
	ErrRevoked      = errors.New("node identity: credential revoked")
)

const (
	enrollScheme      = "enr_"
	credentialScheme  = "nct_"
	identitySecretLen = 32
	identityPrefixLen = 8
	defaultEnrollTTL  = 20 * time.Minute
	retiringOverlap   = 60 * time.Second
)

// Enrollment is one node_enrollments row. The hash is deliberately absent:
// callers only ever see the display prefix.
type Enrollment struct {
	ID          string
	NodeID      string
	Name        string
	Labels      map[string]string
	CreatedBy   string
	TokenPrefix string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	UsedAt      time.Time
	UsedIP      string
	RevokedAt   time.Time
}

const enrollmentColumns = `id, node_id, name, labels_json, created_by, token_prefix, created_at, expires_at, COALESCE(used_at, ''), used_ip, COALESCE(revoked_at, '')`

// Expired reports whether the token is past its expires_at at now.
func (e Enrollment) Expired(now time.Time) bool { return !now.Before(e.ExpiresAt) }

// CreateEnrollment mints enr_<32 random bytes> and stores only its hash.
// A non-positive ttl keeps the 20 minute default; node_id is mandatory.
func (r *Registry) CreateEnrollment(ctx context.Context, nodeID, name string, labels map[string]string, createdBy string, ttl time.Duration) (string, Enrollment, error) {
	db, err := r.identityDB()
	if err != nil {
		return "", Enrollment{}, err
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return "", Enrollment{}, err
	}
	token, hash, err := newIdentitySecret(enrollScheme)
	if err != nil {
		return "", Enrollment{}, err
	}
	eid, err := newEnrollmentID()
	if err != nil {
		return "", Enrollment{}, err
	}
	if ttl <= 0 {
		ttl = defaultEnrollTTL
	}
	raw, err := marshalLabels(labels)
	if err != nil {
		return "", Enrollment{}, err
	}
	now := r.identityNow()
	e := Enrollment{ID: eid, NodeID: id, Name: strings.TrimSpace(name), Labels: decodeLabels(raw),
		CreatedBy: strings.TrimSpace(createdBy), TokenPrefix: identityPrefix(token, enrollScheme),
		CreatedAt: now, ExpiresAt: now.Add(ttl)}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	_, err = db.SQL().ExecContext(ctx, `INSERT INTO node_enrollments (id, token_hash, token_prefix, node_id, name, labels_json, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, hash, e.TokenPrefix, e.NodeID, e.Name, raw, e.CreatedBy, identityTime(e.CreatedAt), identityTime(e.ExpiresAt))
	if err != nil {
		return "", Enrollment{}, fmt.Errorf("create enrollment: %w", err)
	}
	return token, e, nil
}

// GetEnrollment reads one row by enrollment id (ne_..., not the token).
func (r *Registry) GetEnrollment(ctx context.Context, enrollmentID string) (Enrollment, error) {
	db, err := r.identityDB()
	if err != nil {
		return Enrollment{}, err
	}
	enrollmentID = strings.TrimSpace(enrollmentID)
	if enrollmentID == "" {
		return Enrollment{}, ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	e, err := scanEnrollment(db.SQL().QueryRowContext(ctx, `SELECT `+enrollmentColumns+` FROM node_enrollments WHERE id = ?`, enrollmentID))
	if errors.Is(err, sql.ErrNoRows) {
		return Enrollment{}, ErrNotFound
	}
	if err != nil {
		return Enrollment{}, fmt.Errorf("get enrollment: %w", err)
	}
	return e, nil
}

// ListEnrollments returns every enrollment newest first.
func (r *Registry) ListEnrollments(ctx context.Context) ([]Enrollment, error) {
	db, err := r.identityDB()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	rows, err := db.SQL().QueryContext(ctx, `SELECT `+enrollmentColumns+` FROM node_enrollments ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("list enrollments: %w", err)
	}
	defer rows.Close()
	out := make([]Enrollment, 0)
	for rows.Next() {
		e, err := scanEnrollment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan enrollment: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list enrollments: %w", err)
	}
	return out, nil
}

// ConsumeEnrollment marks a token used in one transaction. A mismatch leaves
// the token usable, so an operator can fix the node_id and retry.
func (r *Registry) ConsumeEnrollment(ctx context.Context, token, nodeID, ip string) (Enrollment, error) {
	db, err := r.identityDB()
	if err != nil {
		return Enrollment{}, err
	}
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, enrollScheme) {
		return Enrollment{}, ErrNotFound
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return Enrollment{}, err
	}
	now, ip := r.identityNow(), strings.TrimSpace(ip)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return Enrollment{}, fmt.Errorf("consume enrollment: %w", err)
	}
	defer tx.Rollback()
	e, err := scanEnrollment(tx.QueryRowContext(ctx, `SELECT `+enrollmentColumns+` FROM node_enrollments WHERE token_hash = ?`, identityHash(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Enrollment{}, ErrNotFound
	}
	if err != nil {
		return Enrollment{}, fmt.Errorf("consume enrollment: %w", err)
	}
	switch {
	case !e.RevokedAt.IsZero():
		return Enrollment{}, ErrRevoked
	case !e.UsedAt.IsZero():
		return Enrollment{}, ErrUsed
	case e.Expired(now):
		return Enrollment{}, ErrExpired
	case e.NodeID != id:
		return Enrollment{}, ErrNodeMismatch
	}
	res, err := tx.ExecContext(ctx, `UPDATE node_enrollments SET used_at = ?, used_ip = ? WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL`, identityTime(now), ip, e.ID)
	if err != nil {
		return Enrollment{}, fmt.Errorf("consume enrollment: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Enrollment{}, ErrUsed
	}
	if err := tx.Commit(); err != nil {
		return Enrollment{}, fmt.Errorf("consume enrollment: %w", err)
	}
	e.UsedAt, e.UsedIP = now, ip
	return e, nil
}

// RevokeEnrollment invalidates an unused token. Revoking an already revoked
// token is idempotent; a consumed one cannot be revoked (ErrUsed).
func (r *Registry) RevokeEnrollment(ctx context.Context, enrollmentID string) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	enrollmentID = strings.TrimSpace(enrollmentID)
	if enrollmentID == "" {
		return ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := db.SQL().ExecContext(ctx, `UPDATE node_enrollments SET revoked_at = ? WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL`, identityTime(r.identityNow()), enrollmentID)
	if err != nil {
		return fmt.Errorf("revoke enrollment: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	e, err := r.GetEnrollment(ctx, enrollmentID)
	if err != nil {
		return err
	}
	if !e.UsedAt.IsZero() {
		return ErrUsed
	}
	return nil
}

// identityDB is the nil-safe database accessor shared by identity methods.
func (r *Registry) identityDB() (*store.DB, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("node registry: no database")
	}
	return r.db, nil
}

func (r *Registry) identityNow() time.Time {
	if r != nil && r.now != nil {
		return r.now().UTC()
	}
	return time.Now().UTC()
}

func newIdentitySecret(scheme string) (token, hash string, err error) {
	var raw [identitySecretLen]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", fmt.Errorf("generate %s token: %w", scheme, err)
	}
	token = scheme + base64.RawURLEncoding.EncodeToString(raw[:])
	return token, identityHash(token), nil
}

func newEnrollmentID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate enrollment id: %w", err)
	}
	return "ne_" + hex.EncodeToString(raw[:]), nil
}

func identityHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// identityPrefix is the display prefix: the scheme plus the first 8 characters
// of the random body. It is safe to show; the hash and plaintext are not.
func identityPrefix(token, scheme string) string {
	body := strings.TrimPrefix(token, scheme)
	if len(body) > identityPrefixLen {
		body = body[:identityPrefixLen]
	}
	return scheme + body
}

func identityTime(t time.Time) string { return t.UTC().Format(nodeTimeLayout) }

func parseIdentityTime(s string) time.Time {
	t, err := time.Parse(nodeTimeLayout, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func decodeLabels(raw string) map[string]string {
	out := make(map[string]string)
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func scanEnrollment(row rowScanner) (Enrollment, error) {
	var e Enrollment
	var labels, created, expires, used, revoked string
	err := row.Scan(&e.ID, &e.NodeID, &e.Name, &labels, &e.CreatedBy, &e.TokenPrefix,
		&created, &expires, &used, &e.UsedIP, &revoked)
	if err != nil {
		return Enrollment{}, err
	}
	e.Labels = decodeLabels(labels)
	e.CreatedAt, e.ExpiresAt = parseIdentityTime(created), parseIdentityTime(expires)
	e.UsedAt, e.RevokedAt = parseIdentityTime(used), parseIdentityTime(revoked)
	return e, nil
}
