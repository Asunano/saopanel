package nodehub

// Operational control anchor (P8-4b2b). A node row already stores
// control_panel_id; this file persists the operator's desired anchor and
// releases this panel's writer lease so the restart can hand the agent over.
//
// It deliberately does NOT restart or rebind the agent. One agent has one
// control link; moving it live would need a new handshake protocol and the
// leaseless multi-link state the product rejected. The API returns
// restart_required instead, and the operator restarts the agent out of band.

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// SetControlPanel persists the desired control panel. Validation of a
// non-empty panel is shared with the lease code (ErrPanelIDRequired); an empty
// value would mean "derive from entry_mode", which is the pre-P8 state and not
// something an explicit anchor change may leave behind.
func (r *Registry) SetControlPanel(ctx context.Context, nodeID, panelID string) error {
	if r == nil || r.db == nil {
		return ErrRegistryDisabled
	}
	nodeID = strings.TrimSpace(nodeID)
	panelID = strings.TrimSpace(panelID)
	if nodeID == "" {
		return errors.New("node_id is required")
	}
	if panelID == "" {
		return ErrPanelIDRequired
	}
	now := r.now().UTC().Format(nodeTimeLayout)

	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := r.db.SQL().ExecContext(ctx, `
		UPDATE nodes SET control_panel_id = ?, updated_at = ? WHERE node_id = ?`,
		panelID, now, nodeID)
	if err != nil {
		return fmt.Errorf("set node control panel: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	r.mu.Lock()
	if rec, ok := r.rows[nodeID]; ok {
		rec.ControlPanelID = panelID
		rec.UpdatedAt = now
		r.rows[nodeID] = rec
	}
	r.mu.Unlock()
	return nil
}

// SetControlAnchor records desiredPanelID as the node's control anchor and
// releases a writer lease held by selfPanelID. It returns whether a lease was
// actually released, so the API can audit the fact; restart_required is the
// caller's constant, not a repository concern.
//
// A lease held by another panel is a *LeaseConflictError and stops the change:
// the other panel is the current writer, and pretending the anchor moved while
// it still writes would be the live multi-link state this design refuses. An
// expired lease that this panel still owns is not a live writer; it does not
// block the restart, but there is also nothing to release.
func (h *Hub) SetControlAnchor(ctx context.Context, nodeID, desiredPanelID, selfPanelID string) (bool, error) {
	if h == nil || h.registry == nil {
		return false, ErrRegistryDisabled
	}
	nodeID = strings.TrimSpace(nodeID)
	desiredPanelID = strings.TrimSpace(desiredPanelID)
	if desiredPanelID == "" {
		return false, ErrPanelIDRequired
	}
	if _, ok := h.registry.Get(nodeID); !ok {
		return false, ErrNodeNotFound
	}
	released, err := h.releaseControlLease(ctx, nodeID, strings.TrimSpace(selfPanelID))
	if err != nil {
		return false, err
	}
	if err := h.registry.SetControlPanel(ctx, nodeID, desiredPanelID); err != nil {
		return false, err
	}
	return released, nil
}

func (h *Hub) releaseControlLease(ctx context.Context, nodeID, selfPanelID string) (bool, error) {
	if selfPanelID == "" {
		return false, ErrPanelIDRequired
	}
	lease, err := h.registry.WriterLease(ctx, nodeID)
	if errors.Is(err, ErrWriterLeaseNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read node writer lease: %w", err)
	}
	if lease.HolderPanelID != selfPanelID {
		return false, &LeaseConflictError{
			NodeID:        nodeID,
			HolderPanelID: lease.HolderPanelID,
			Epoch:         lease.Epoch,
			ExpiresAt:     lease.ExpiresAt,
			Reason:        LeaseConflictNotHolder,
		}
	}
	err = h.registry.ReleaseWriterLease(ctx, nodeID, selfPanelID, lease.Epoch)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrWriterLeaseNotFound):
		return false, nil
	case errors.Is(err, ErrWriterLeaseConflict):
		// The holder is this panel but the row has expired: no live writer
		// remains, so the operational restart can proceed.
		var conflict *LeaseConflictError
		if errors.As(err, &conflict) && conflict.HolderPanelID == selfPanelID &&
			conflict.Reason == LeaseConflictExpired {
			return false, nil
		}
		return false, err
	default:
		return false, err
	}
}
