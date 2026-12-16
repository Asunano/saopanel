package nodehub

// Heartbeat persistence and retirement. Both only own the durable row; closing
// the live WebSocket is the caller's job.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TouchLastSeen persists a heartbeat timestamp. The hub throttles calls to at
// most one per node per 10s; the in-memory lastSeen is updated on every frame.
func (r *Registry) TouchLastSeen(ctx context.Context, id string, at time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("node registry: no database")
	}
	now := at.UTC().Format(nodeTimeLayout)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := r.db.SQL().ExecContext(ctx,
		`UPDATE nodes SET last_seen = ?, updated_at = ?
		 WHERE node_id = ? AND status NOT IN ('revoked', 'retired')`,
		now, now, id)
	if err != nil {
		return fmt.Errorf("touch node: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	r.mu.Lock()
	if rec, ok := r.rows[id]; ok {
		rec.LastSeen = now
		rec.UpdatedAt = now
		r.rows[id] = rec
	}
	r.mu.Unlock()
	return nil
}

// Retire soft-retires a node: the row and its history stay, the status blocks
// every later Hello. The caller closes the live WebSocket; this function only
// owns the durable state.
func (r *Registry) Retire(ctx context.Context, id string) error {
	if r == nil || r.db == nil {
		return errors.New("node registry: no database")
	}
	id = strings.TrimSpace(id)
	rec, ok := r.Get(id)
	if !ok {
		return ErrNodeNotFound
	}
	if rec.Status == "retired" {
		return nil
	}
	now := r.now().UTC().Format(nodeTimeLayout)
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	res, err := r.db.SQL().ExecContext(ctx,
		`UPDATE nodes SET status = 'retired', updated_at = ? WHERE node_id = ?`,
		now, id)
	if err != nil {
		return fmt.Errorf("retire node: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNodeNotFound
	}
	rec.Status = "retired"
	rec.UpdatedAt = now
	r.mu.Lock()
	r.rows[id] = rec
	r.mu.Unlock()
	return nil
}
