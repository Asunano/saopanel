package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Execer is the panel's single-write queue.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Store owns sp_ai_automation.
type Store struct {
	db  *sql.DB
	w   Execer
	now func() time.Time
}

// New builds the store.
func New(db *sql.DB, w Execer, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, w: w, now: now}
}

// Get returns the configuration row. Defaults are returned if the migration
// has not inserted the row (a read-only test database).
func (s *Store) Get(ctx context.Context) (Config, error) {
	var c Config
	var raw string
	var enabled int
	err := s.db.QueryRowContext(ctx, `SELECT enabled,hour,minute,channel_ids,
		last_run_at,last_doc_id,updated_at FROM sp_ai_automation WHERE id=1`).
		Scan(&enabled, &c.Hour, &c.Minute, &raw, &c.LastRunAt, &c.LastDocID, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return Config{}, err
	}
	c.Enabled = enabled != 0
	if err := json.Unmarshal([]byte(raw), &c.ChannelIDs); err != nil {
		return Config{}, fmt.Errorf("ai automation: decode channels: %w", err)
	}
	if c.ChannelIDs == nil {
		c.ChannelIDs = []string{}
	}
	return c, nil
}

// Save validates and persists the operator configuration. It keeps the last
// run fields, which are runtime evidence, not editable settings.
func (s *Store) Save(ctx context.Context, in Config) (Config, error) {
	if s.w == nil {
		return Config{}, errors.New("ai automation: write store unavailable")
	}
	current, err := s.Get(ctx)
	if err != nil {
		return Config{}, err
	}
	if in.Hour < 0 || in.Hour > 23 || in.Minute < 0 || in.Minute > 59 {
		return Config{}, errors.New("ai automation: hour/minute is outside 00:00-23:59")
	}
	if len(in.ChannelIDs) > 20 {
		return Config{}, errors.New("ai automation: at most 20 notification channels")
	}
	channels, err := json.Marshal(cleanIDs(in.ChannelIDs))
	if err != nil {
		return Config{}, err
	}
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	now := s.now().UTC().UnixMilli()
	if err := s.w.Exec(ctx, `INSERT INTO sp_ai_automation
		(id,enabled,hour,minute,channel_ids,last_run_at,last_doc_id,updated_at)
		VALUES (1,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled,hour=excluded.hour,
		minute=excluded.minute,channel_ids=excluded.channel_ids,
		last_run_at=excluded.last_run_at,last_doc_id=excluded.last_doc_id,
		updated_at=excluded.updated_at`,
		enabled, in.Hour, in.Minute, string(channels), current.LastRunAt,
		current.LastDocID, now); err != nil {
		return Config{}, err
	}
	return s.Get(ctx)
}

// MarkRun records the last successful run.
func (s *Store) MarkRun(ctx context.Context, at int64, docID string) error {
	if s.w == nil {
		return errors.New("ai automation: write store unavailable")
	}
	return s.w.Exec(ctx, `UPDATE sp_ai_automation SET last_run_at=?,last_doc_id=?,
		updated_at=? WHERE id=1`, at, docID, s.now().UTC().UnixMilli())
}

// DefaultConfig is the documented default: every day at 08:00, enabled.
func DefaultConfig() Config {
	return Config{Enabled: true, Hour: 8, Minute: 0, ChannelIDs: []string{}}
}

// Due reports whether the scheduled wall-clock time has passed today and the
// last run is older than that occurrence. A restart after 08:00 catches up once
// instead of skipping the day.
func Due(now time.Time, c Config) bool {
	if !c.Enabled {
		return false
	}
	loc := now.Location()
	at := time.Date(now.Year(), now.Month(), now.Day(), c.Hour, c.Minute, 0, 0, loc)
	if now.Before(at) {
		return false
	}
	last := time.UnixMilli(c.LastRunAt).In(loc)
	return c.LastRunAt == 0 || last.Before(at)
}

func cleanIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
