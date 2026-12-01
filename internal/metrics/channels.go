package metrics

import (
	"context"
	"database/sql"
)

func (s *Store) ListChannels(ctx context.Context) ([]Channel, error) {
	const q = `SELECT id, name, kind, url, enabled, created_at, updated_at
		FROM sp_notification_channels ORDER BY name ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Channel, 0, 4)
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(ctx context.Context, id string) (Channel, error) {
	const q = `SELECT id, name, kind, url, enabled, created_at, updated_at
		FROM sp_notification_channels WHERE id=?`
	ch, err := scanChannel(s.db.QueryRowContext(ctx, q, id))
	if err == sql.ErrNoRows {
		return Channel{}, coded("monitor_channel_not_found", "通知渠道不存在")
	}
	return ch, err
}

func (s *Store) CreateChannel(ctx context.Context, in ChannelInput, now int64) (Channel, error) {
	if err := NormalizeChannelInput(&in); err != nil {
		return Channel{}, err
	}
	ch := Channel{
		ID: NewID("channel"), Name: in.Name, Kind: in.Kind, URL: in.URL,
		Enabled: enabledOr(in.Enabled, true), CreatedAt: now, UpdatedAt: now,
	}
	const q = `INSERT INTO sp_notification_channels
		(id, name, kind, url, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`
	err := s.exec(ctx, q, ch.ID, ch.Name, ch.Kind, ch.URL, boolInt(ch.Enabled), now, now)
	return ch, err
}

func (s *Store) UpdateChannel(ctx context.Context, id string, in ChannelInput, now int64) (Channel, error) {
	if err := NormalizeChannelInput(&in); err != nil {
		return Channel{}, err
	}
	old, err := s.GetChannel(ctx, id)
	if err != nil {
		return Channel{}, err
	}
	ch := Channel{
		ID: old.ID, Name: in.Name, Kind: in.Kind, URL: in.URL,
		Enabled: enabledOr(in.Enabled, old.Enabled), CreatedAt: old.CreatedAt, UpdatedAt: now,
	}
	const q = `UPDATE sp_notification_channels
		SET name=?, kind=?, url=?, enabled=?, updated_at=? WHERE id=?`
	err = s.exec(ctx, q, ch.Name, ch.Kind, ch.URL, boolInt(ch.Enabled), now, id)
	return ch, err
}

func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM sp_notification_channels WHERE id=?`, id)
}

func scanChannel(row rowScanner) (Channel, error) {
	var ch Channel
	var enabled int
	if err := row.Scan(&ch.ID, &ch.Name, &ch.Kind, &ch.URL, &enabled,
		&ch.CreatedAt, &ch.UpdatedAt); err != nil {
		return Channel{}, err
	}
	ch.Enabled = enabled != 0
	return ch, nil
}
