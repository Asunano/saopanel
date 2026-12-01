package metrics

import (
	"context"
	"log/slog"
	"time"

	"saopanel/internal/core/nodehub"
)

// Sampler copies online node snapshots into SQLite. It does not add load on the
// agent: the hub already received the snapshot for the live dashboard.
type Sampler struct {
	Store     *Store
	List      func() []nodehub.NodeView
	Logger    *slog.Logger
	Interval  time.Duration
	Retention time.Duration
	Now       func() time.Time
}

func (s *Sampler) Run(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	if s.Logger == nil {
		s.Logger = slog.Default()
	}
	if s.Interval <= 0 {
		s.Interval = time.Minute
	}
	if s.Retention <= 0 {
		s.Retention = 7 * 24 * time.Hour
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	s.sampleOnce(ctx)
	s.purgeOnce(ctx)

	tick := time.NewTicker(s.Interval)
	defer tick.Stop()
	purge := time.NewTicker(time.Hour)
	defer purge.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.sampleOnce(ctx)
		case <-purge.C:
			s.purgeOnce(ctx)
		}
	}
}

func (s *Sampler) sampleOnce(ctx context.Context) {
	if s.List == nil {
		return
	}
	now := s.Now().UTC()
	for _, node := range s.List() {
		if node.Status != "online" || node.Snapshot == nil {
			continue
		}
		if err := s.Store.InsertSample(ctx, SampleFromSnapshot(node.ID, *node.Snapshot, now)); err != nil {
			s.Logger.Warn("metrics sample", "node", node.ID, "err", err)
		}
	}
}

func (s *Sampler) purgeOnce(ctx context.Context) {
	cutoff := s.Now().Add(-s.Retention).Unix()
	if n, err := s.Store.Purge(ctx, cutoff); err != nil {
		s.Logger.Warn("metrics purge", "err", err)
	} else if n > 0 {
		s.Logger.Info("metrics samples purged", "count", n)
	}
}
