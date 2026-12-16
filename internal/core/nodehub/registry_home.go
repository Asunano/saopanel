package nodehub

// The home node is the panel's explicit choice of one machine. It is persisted
// in panel_settings rather than derived, so the panel never has to guess.

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// HomeID returns the persisted home node only while it still names a live row.
// An empty, dangling or retired value is a no-home panel and is logged: the
// panel never substitutes "the most recent node" for an explicit choice.
func (r *Registry) HomeID() (string, bool) {
	if r == nil {
		return "", false
	}
	r.mu.RLock()
	home := r.home
	rec, ok := r.rows[home]
	r.mu.RUnlock()
	if home == "" {
		return "", false
	}
	if !ok {
		r.log.Warn("home node is not registered", "node", home)
		return "", false
	}
	if rec.Retired() {
		r.log.Warn("home node is retired", "node", home, "status", rec.Status)
		return "", false
	}
	return home, true
}

// SetHome persists the home node. An empty id clears it (strict mode for the
// compatibility paths P1-6/P1-8 add later). A retired row cannot be selected.
func (r *Registry) SetHome(ctx context.Context, id string) error {
	if r == nil || r.db == nil {
		return errors.New("node registry: no database")
	}
	id = strings.TrimSpace(id)
	if id != "" {
		rec, ok := r.Get(id)
		if !ok {
			return ErrNodeNotFound
		}
		if rec.Retired() {
			return ErrNodeRetired
		}
	}
	ctx, cancel := context.WithTimeout(ctx, nodeWriteTimeout)
	defer cancel()
	_, err := r.db.SQL().ExecContext(ctx,
		`UPDATE panel_settings SET home_node_id = ?, updated_at = ? WHERE id = 1`,
		id, r.now().UTC().Format(nodeTimeLayout))
	if err != nil {
		return fmt.Errorf("set home node: %w", err)
	}
	r.mu.Lock()
	r.home = id
	r.mu.Unlock()
	return nil
}

// MaybeAutoHome makes the first single-node deployment usable without an
// operator step: if no home is set and exactly one non-retired row exists, that
// row becomes home. With two or more rows it deliberately does nothing; the
// panel must not guess between machines.
func (r *Registry) MaybeAutoHome(ctx context.Context, id string) bool {
	if r == nil {
		return false
	}
	home, live, rec, ok := r.autoHomeCandidate(id)
	if home != "" || !ok || rec.Retired() || live != 1 {
		return false
	}
	if err := r.SetHome(ctx, id); err != nil {
		r.log.Warn("auto home node failed", "node", id, "err", err)
		return false
	}
	r.log.Info("home node set from the single registered node", "node", id)
	return true
}

// autoHomeCandidate snapshots the state MaybeAutoHome decides on: the current
// home, how many rows are still live, and the row the caller named.
func (r *Registry) autoHomeCandidate(id string) (home string, live int, rec NodeRecord, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, row := range r.rows {
		if !row.Retired() {
			live++
		}
	}
	rec, ok = r.rows[id]
	return r.home, live, rec, ok
}
