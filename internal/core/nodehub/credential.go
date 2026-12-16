// Node credentials: the nct_ secret an agent presents on /agent.
//
// One current row per node, with the previous generation kept as retiring for
// a 60s overlap. The verification path hashes the presented token and compares
// in constant time; the plaintext and hash never leave the panel except as the
// one-time issue response. Enrollment tokens live in enroll.go.
package nodehub

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// Credential is one node_credentials row. Hash is internal and tagged out of
// JSON; Prefix is only known when the plaintext was just minted or presented
// (node_credentials has no prefix column).
type Credential struct {
	NodeID    string
	Epoch     int
	Status    string
	Prefix    string
	Hash      string `json:"-"`
	IssuedAt  time.Time
	NotAfter  time.Time
	RevokedAt time.Time
}

const credentialColumns = `node_id, epoch, credential_hash, status, issued_at, COALESCE(not_after, ''), COALESCE(revoked_at, '')`

// IssueCredential mints nct_<32 random bytes> as the new current credential.
// The previous current row becomes retiring for 60s; epochs are per node and
// never reused because the next one is max(epoch)+1 inside the transaction.
func (r *Registry) IssueCredential(ctx context.Context, nodeID string) (string, Credential, error) {
	db, err := r.identityDB()
	if err != nil {
		return "", Credential{}, err
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return "", Credential{}, err
	}
	token, hash, err := newIdentitySecret(credentialScheme)
	if err != nil {
		return "", Credential{}, err
	}
	now := r.identityNow()
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	tx, err := db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return "", Credential{}, fmt.Errorf("issue credential: %w", err)
	}
	defer tx.Rollback()
	var epoch int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(epoch), 0) + 1 FROM node_credentials WHERE node_id = ?`, id).Scan(&epoch); err != nil {
		return "", Credential{}, fmt.Errorf("issue credential: %w", err)
	}
	retireAt := now.Add(retiringOverlap)
	if _, err := tx.ExecContext(ctx, `UPDATE node_credentials SET status = 'retiring', not_after = ? WHERE node_id = ? AND status = 'current' AND revoked_at IS NULL`, identityTime(retireAt), id); err != nil {
		return "", Credential{}, fmt.Errorf("issue credential: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO node_credentials (node_id, epoch, credential_hash, status, issued_at) VALUES (?, ?, ?, 'current', ?)`, id, epoch, hash, identityTime(now)); err != nil {
		return "", Credential{}, fmt.Errorf("issue credential: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", Credential{}, fmt.Errorf("issue credential: %w", err)
	}
	c := Credential{NodeID: id, Epoch: epoch, Status: "current", Hash: hash, Prefix: identityPrefix(token, credentialScheme), IssuedAt: now}
	return token, c, nil
}

// RotateCredential is the management-endpoint name for IssueCredential.
func (r *Registry) RotateCredential(ctx context.Context, nodeID string) (string, Credential, error) {
	return r.IssueCredential(ctx, nodeID)
}

// CurrentCredential reads the live row for a node. It keeps the contextless
// signature for hub promotion paths and applies the same 5s timeout.
func (r *Registry) CurrentCredential(nodeID string) (Credential, bool) {
	db, err := r.identityDB()
	if err != nil {
		return Credential{}, false
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return Credential{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), nodeWriteTimeout)
	defer cancel()
	c, err := scanCredential(db.SQL().QueryRowContext(ctx, `SELECT `+credentialColumns+` FROM node_credentials WHERE node_id = ? AND status = 'current' AND revoked_at IS NULL ORDER BY epoch DESC LIMIT 1`, id))
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) && r.log != nil {
			r.log.Warn("read current credential", "node_id", id, "err", err)
		}
		return Credential{}, false
	}
	return c, true
}

// VerifyCredential accepts the current row and a retiring row inside its
// not_after window. Pending, revoked and expired rows are rejected; a hash
// mismatch is indistinguishable from an unknown token.
func (r *Registry) VerifyCredential(ctx context.Context, token, nodeID string) (Credential, error) {
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return Credential{}, err
	}
	c, err := r.lookupCredential(ctx, token)
	if err != nil {
		return Credential{}, err
	}
	if c.NodeID != id {
		return Credential{}, ErrNodeMismatch
	}
	return c, nil
}

// ResolveCredential authenticates a presented nct_ when the caller does not
// already know which node it belongs to. The tunnel route has no Hello: the
// credential itself names its node, so the returned NodeID is the only identity
// the panel may trust there. The liveness rules are VerifyCredential's exactly;
// the row's lifecycle status is a separate check the caller makes against the
// nodes table.
func (r *Registry) ResolveCredential(ctx context.Context, token string) (Credential, error) {
	return r.lookupCredential(ctx, token)
}

// lookupCredential hashes the presented secret, finds its row and applies the
// generation rules. A wrong hash and an unknown token answer the same way so a
// stolen secret cannot be probed for existence.
func (r *Registry) lookupCredential(ctx context.Context, token string) (Credential, error) {
	db, err := r.identityDB()
	if err != nil {
		return Credential{}, err
	}
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, credentialScheme) {
		return Credential{}, ErrNotFound
	}
	hash, now := identityHash(token), r.identityNow()
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	c, err := scanCredential(db.SQL().QueryRowContext(ctx, `SELECT `+credentialColumns+` FROM node_credentials WHERE credential_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return Credential{}, ErrNotFound
	}
	if err != nil {
		return Credential{}, fmt.Errorf("verify credential: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(c.Hash), []byte(hash)) != 1 {
		return Credential{}, ErrNotFound
	}
	if err := checkCredentialLive(c, now); err != nil {
		return Credential{}, err
	}
	c.Prefix = identityPrefix(token, credentialScheme)
	return c, nil
}

// checkCredentialLive owns the revoked/current/retiring rule the verification
// paths share. Pending is refused: it is not part of a live session yet and
// auth promotion owns that transition.
func checkCredentialLive(c Credential, now time.Time) error {
	if !c.RevokedAt.IsZero() {
		return ErrRevoked
	}
	switch c.Status {
	case "current":
		return nil
	case "retiring":
		if c.NotAfter.IsZero() || !now.Before(c.NotAfter) {
			return ErrExpired
		}
		return nil
	default:
		return ErrNotFound
	}
}

// RevokeCredentials revokes every non-revoked credential of one node. It is
// idempotent: no rows, or only revoked rows, is not an error.
func (r *Registry) RevokeCredentials(ctx context.Context, nodeID string) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	if _, err := db.SQL().ExecContext(ctx, `UPDATE node_credentials SET status = 'revoked', revoked_at = ?, not_after = NULL WHERE node_id = ? AND revoked_at IS NULL`, identityTime(r.identityNow()), id); err != nil {
		return fmt.Errorf("revoke credentials: %w", err)
	}
	return nil
}

func scanCredential(row rowScanner) (Credential, error) {
	var c Credential
	var issuedAt, notAfter, revokedAt string
	err := row.Scan(&c.NodeID, &c.Epoch, &c.Hash, &c.Status, &issuedAt, &notAfter, &revokedAt)
	if err != nil {
		return Credential{}, err
	}
	c.IssuedAt, c.NotAfter, c.RevokedAt = parseIdentityTime(issuedAt), parseIdentityTime(notAfter), parseIdentityTime(revokedAt)
	return c, nil
}
