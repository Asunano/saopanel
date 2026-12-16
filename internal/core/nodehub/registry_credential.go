package nodehub

// Node credential/status persistence and the hub's administrative identity
// surface. Registry owns the SQL; the Hub wrappers add the live-session side
// effects (closing a revoked node) and refuse a terminal row before minting.
//
// P5a-2 deliberately keeps the management endpoints and the agent handshake
// decoupled: enrollment rows are minted here, but the /agent auth path that
// consumes them is a later task. Nothing in this file changes how a Hello is
// authenticated today.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// Node lifecycle statuses written by the management API. 'pending' still
// exists for rows a Hello registers; the identity endpoints only move a node
// between these four states.
const (
	NodeStatusPendingActivation = "pending_activation"
	NodeStatusActive            = "active"
	NodeStatusRevoked           = "revoked"
	NodeStatusRetired           = "retired"
)

func validNodeStatus(status string) bool {
	switch status {
	case NodeStatusPendingActivation, NodeStatusActive, NodeStatusRevoked, NodeStatusRetired:
		return true
	default:
		return false
	}
}

// SetNodeCredential replaces the current credential projection on a node row.
// node_credentials keeps the generation history; these columns are the fast
// path the handshake and GET /api/nodes read. issuedAt may be zero for a legacy
// row with no issue time.

// SetNodeMode records who owns the node's data. Enrollment makes a fresh node
// native; an existing legacy row keeps its mode unless an operator migrates it.
func (r *Registry) SetNodeMode(ctx context.Context, nodeID, mode string) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return err
	}
	mode = strings.TrimSpace(mode)
	switch mode {
	case "native", "legacy_dual_source", "migrating", "client":
	default:
		return fmt.Errorf("set node mode: invalid mode %q", mode)
	}
	now := identityTime(r.identityNow())
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := db.SQL().ExecContext(ctx,
		`UPDATE nodes SET mode = ?, updated_at = ? WHERE node_id = ?`, mode, now, id)
	if err != nil {
		return fmt.Errorf("set node mode: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	r.mu.Lock()
	if rec, ok := r.rows[id]; ok {
		rec.Mode = mode
		r.rows[id] = rec
	}
	r.mu.Unlock()
	return nil
}

func (r *Registry) SetNodeCredential(ctx context.Context, nodeID, hash, prefix string, epoch int, status string, issuedAt time.Time) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return err
	}
	status = strings.TrimSpace(status)
	if !validNodeStatus(status) {
		return fmt.Errorf("set node credential: invalid status %q", status)
	}
	var issued any
	if !issuedAt.IsZero() {
		issued = identityTime(issuedAt)
	}
	now := identityTime(r.identityNow())
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := db.SQL().ExecContext(ctx, `
		UPDATE nodes SET
			credential_hash = ?, credential_prefix = ?, credential_epoch = ?,
			credential_issued_at = ?, status = ?, updated_at = ?
		WHERE node_id = ?`,
		strings.TrimSpace(hash), strings.TrimSpace(prefix), epoch, issued, status, now, id)
	if err != nil {
		return fmt.Errorf("set node credential: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	return r.reloadNode(ctx, id)
}

// MarkNodeStatus moves one row's lifecycle status. Revoking also stamps
// revoked_at once; no other transition clears it, because a revoked node is
// never silently resurrected.
func (r *Registry) MarkNodeStatus(ctx context.Context, nodeID, status string) error {
	db, err := r.identityDB()
	if err != nil {
		return err
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return err
	}
	status = strings.TrimSpace(status)
	if !validNodeStatus(status) {
		return fmt.Errorf("mark node status: invalid status %q", status)
	}
	now := identityTime(r.identityNow())
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := db.SQL().ExecContext(ctx, `
		UPDATE nodes SET
			status = ?, updated_at = ?,
			revoked_at = CASE WHEN ? = 'revoked' AND revoked_at IS NULL
				THEN ? ELSE revoked_at END
		WHERE node_id = ?`,
		status, now, status, now, id)
	if err != nil {
		return fmt.Errorf("mark node status: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	return r.reloadNode(ctx, id)
}

// reloadNode refreshes the cache from the row that was just written. It uses
// the caller's timeout context, so a slow disk still fails the request instead
// of leaving the cache permanently stale.
func (r *Registry) reloadNode(ctx context.Context, id string) error {
	rec, err := scanNode(r.db.SQL().QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE node_id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNodeNotFound
	}
	if err != nil {
		return fmt.Errorf("reload node: %w", err)
	}
	r.mu.Lock()
	r.rows[id] = rec
	r.mu.Unlock()
	return nil
}

// EnrollNode mints a one-shot enrollment token through the hub surface the API
// consumes. It creates no nodes row: the row is written only after an agent
// presents the token and says Hello (P5a-1 keeps that split).
func (h *Hub) EnrollNode(ctx context.Context, nodeID, name string, labels map[string]string, ttl time.Duration, createdBy string) (string, Enrollment, error) {
	if h == nil || h.registry == nil {
		return "", Enrollment{}, ErrRegistryDisabled
	}
	return h.registry.CreateEnrollment(ctx, nodeID, name, labels, createdBy, ttl)
}

// RotateNodeCredential mints the next credential generation and updates the
// node row so GET and the future handshake see one current token. The previous
// node_credentials row is retired by IssueCredential's 60s overlap; the row
// status is preserved (pending becomes pending_activation) because rotation
// must not activate a node that has not connected yet.
func (h *Hub) RotateNodeCredential(ctx context.Context, nodeID string) (string, Credential, error) {
	if h == nil || h.registry == nil {
		return "", Credential{}, ErrRegistryDisabled
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return "", Credential{}, ErrNodeNotFound
	}
	rec, ok := h.registry.Get(id)
	if !ok {
		return "", Credential{}, ErrNodeNotFound
	}
	switch rec.Status {
	case NodeStatusRetired:
		return "", Credential{}, ErrNodeRetired
	case NodeStatusRevoked:
		return "", Credential{}, ErrNodeRevoked
	}
	token, c, err := h.registry.RotateCredential(ctx, id)
	if err != nil {
		return "", Credential{}, err
	}
	status := rec.Status
	if !validNodeStatus(status) {
		// A placeholder inserted by POST /api/nodes is 'pending'; issuing its
		// first credential moves it to the enrollment-complete state.
		status = NodeStatusPendingActivation
	}
	if err := h.registry.SetNodeCredential(ctx, id, c.Hash, c.Prefix, c.Epoch, status, c.IssuedAt); err != nil {
		return "", Credential{}, err
	}
	c.Status = status
	return token, c, nil
}

// RevokeNode revokes every generation, marks the row revoked and closes the
// live socket. A retired node is already terminal and is refused rather than
// rewritten; an unknown id is ErrNodeNotFound.
func (h *Hub) RevokeNode(ctx context.Context, nodeID string) error {
	if h == nil || h.registry == nil {
		return ErrRegistryDisabled
	}
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return ErrNodeNotFound
	}
	rec, ok := h.registry.Get(id)
	if !ok {
		return ErrNodeNotFound
	}
	if rec.Status == NodeStatusRetired {
		return ErrNodeRetired
	}
	if err := h.registry.RevokeCredentials(ctx, id); err != nil {
		return err
	}
	if err := h.registry.MarkNodeStatus(ctx, id, NodeStatusRevoked); err != nil {
		return err
	}
	h.DropNode(id)
	return nil
}
