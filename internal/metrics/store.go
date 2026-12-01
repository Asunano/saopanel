package metrics

import (
	"context"
	"database/sql"
	"fmt"
)

// Execer is the panel's serialized writer surface. A nil writer falls back to
// the database handle, which keeps tests and one-shot CLIs simple.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store owns durable samples, rules, events and channels.
type Store struct {
	db *sql.DB
	w  Execer
}

// NewStore wraps an already-migrated database.
func NewStore(db *sql.DB, w Execer) *Store { return &Store{db: db, w: w} }

func (s *Store) exec(ctx context.Context, query string, args ...any) error {
	if s.w != nil {
		return s.w.Exec(ctx, query, args...)
	}
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}

// InsertSample upserts one point. The sampling loop may retry after a short
// failure; the second write replaces rather than duplicates.
func (s *Store) InsertSample(ctx context.Context, sample Sample) error {
	const q = `INSERT INTO sp_metrics_samples
		(node_id, ts, cpu, mem_used_kb, mem_total_kb, disk_used_kb, disk_total_kb,
		 load1, load5, load15, net_rx, net_tx)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, ts) DO UPDATE SET
			cpu=excluded.cpu, mem_used_kb=excluded.mem_used_kb,
			mem_total_kb=excluded.mem_total_kb, disk_used_kb=excluded.disk_used_kb,
			disk_total_kb=excluded.disk_total_kb, load1=excluded.load1,
			load5=excluded.load5, load15=excluded.load15,
			net_rx=excluded.net_rx, net_tx=excluded.net_tx`
	return s.exec(ctx, q, sample.NodeID, sample.TS, sample.CPU,
		sample.MemUsedKB, sample.MemTotalKB, sample.DiskUsedKB, sample.DiskTotalKB,
		sample.Load1, sample.Load5, sample.Load15, sample.NetRX, sample.NetTX)
}

// Purge removes samples older than the retention cutoff.
func (s *Store) Purge(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sp_metrics_samples WHERE ts < ?`, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// History returns downsampled points. It averages within each bucket and
// computes percentages from the averaged numerator/denominator.
func (s *Store) History(ctx context.Context, node string, from, to int64, step int) ([]Point, error) {
	if step <= 0 {
		return nil, fmt.Errorf("metrics: step must be positive")
	}
	const q = `SELECT ts, cpu, mem_used_kb, mem_total_kb, disk_used_kb, disk_total_kb,
		load1, load5, load15, net_rx, net_tx
		FROM sp_metrics_samples
		WHERE node_id=? AND ts>=? AND ts<=?
		ORDER BY ts ASC LIMIT 20000`
	rows, err := s.db.QueryContext(ctx, q, node, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	buckets := make(map[int64]*historyBucket)
	for rows.Next() {
		sample, err := scanSample(rows)
		if err != nil {
			return nil, err
		}
		key := sample.TS - sample.TS%int64(step)
		b := buckets[key]
		if b == nil {
			b = &historyBucket{ts: key}
			buckets[key] = b
		}
		b.add(sample)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return historyPoints(buckets), nil
}

func scanSample(rows *sql.Rows) (Sample, error) {
	var s Sample
	err := rows.Scan(&s.TS, &s.CPU, &s.MemUsedKB, &s.MemTotalKB, &s.DiskUsedKB,
		&s.DiskTotalKB, &s.Load1, &s.Load5, &s.Load15, &s.NetRX, &s.NetTX)
	return s, err
}

// Latest returns the newest sample timestamp, or 0 when empty.
func (s *Store) Latest(ctx context.Context) (int64, error) {
	var ts sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(ts) FROM sp_metrics_samples`).Scan(&ts)
	if err != nil {
		return 0, err
	}
	if !ts.Valid {
		return 0, nil
	}
	return ts.Int64, nil
}

// CountOpenEvents returns the number of firing/acknowledged events.
func (s *Store) CountOpenEvents(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_alert_events WHERE status IN ('firing','acknowledged')`).Scan(&n)
	return n, err
}
