package firewall

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"saopanel/pkg/protocol"
)

// Resume applies changes whose deadline passed while the agent was down and
// re-runs a crash-interrupted apply. A future pending deadline simply waits for
// the ticker.
func (m *Manager) Resume(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return err
	}
	return m.dueLocked(ctx, m.now(), true)
}

// Tick is the deterministic seam tests use with a fake clock.
func (m *Manager) Tick(ctx context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ensureLoadedLocked(); err != nil {
		return err
	}
	return m.dueLocked(ctx, now.UTC(), false)
}

func (m *Manager) dueLocked(ctx context.Context, now time.Time, includeApplying bool) error {
	ids := make([]string, 0, len(m.changes))
	for id, change := range m.changes {
		if change.Status == protocol.FirewallStatusApplying && includeApplying {
			ids = append(ids, id)
			continue
		}
		if change.Status == protocol.FirewallStatusPending && !now.Before(change.EffectiveAt) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var firstErr error
	for _, id := range ids {
		if err := m.applyLocked(ctx, id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Run loads state and then ticks once a second. It is started from the agent's
// lifecycle with rt.Go, so this package contains no bare goroutine statement.
func (m *Manager) Run(ctx context.Context, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	if err := m.Resume(ctx); err != nil {
		log.Warn("firewall resume", "err", err)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.Tick(ctx, m.now()); err != nil {
				log.Warn("firewall apply", "err", err)
			}
		}
	}
}
