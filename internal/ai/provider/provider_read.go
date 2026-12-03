package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"saopanel/internal/ai/providerpolicy"
	"saopanel/internal/core/audit"
)

// storedCiphertexts reports whether any channel already has a key. The legacy
// ai_providers table is checked too: a panel that starts before 0040 runs (or a
// restored database mid-migration) must not mint a new master key and orphan
// the old ciphertext. A missing table counts as none.
func storedCiphertexts(db *sql.DB) (bool, error) {
	for _, table := range []string{"ai_channels", "ai_providers"} {
		var n int
		err := db.QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE key_cipher <> ''`).Scan(&n)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				continue
			}
			return false, fmt.Errorf("provider: inspect stored keys: %w", err)
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

const modelColumns = `m.id, m.channel_id, c.name, c.kind, c.base_url, m.model,
	c.key_last4, m.enabled, m.thinking, m.reasoning_effort, m.context_tokens,
	m.max_output_tokens`

// List returns every model, masked, joined with the channel that owns it. It is
// the chat path's view: one enabled row means "the model this panel talks to".
func (s *Service) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+modelColumns+`
		FROM ai_models m JOIN ai_channels c ON c.id = m.channel_id
		ORDER BY c.created_at, m.created_at`)
	if err != nil {
		return nil, fmt.Errorf("provider: list: %w", err)
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get returns one model by id, masked.
func (s *Service) Get(ctx context.Context, id string) (Provider, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+modelColumns+`
		FROM ai_models m JOIN ai_channels c ON c.id = m.channel_id
		WHERE m.id=?`, id)
	p, err := scanProvider(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, fmt.Errorf("provider: no model %q", id)
	}
	return p, err
}

// scanner is satisfied by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

func scanProvider(row scanner) (Provider, error) {
	var p Provider
	var on int
	if err := row.Scan(&p.ID, &p.ChannelID, &p.ChannelName, &p.Kind, &p.BaseURL,
		&p.Model, &p.KeyLast4, &on, &p.Thinking, &p.ReasoningEffort,
		&p.ContextTokens, &p.MaxOutputTokens); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Provider{}, err
		}
		return Provider{}, fmt.Errorf("provider: scan: %w", err)
	}
	finish(&p, on)
	return p, nil
}

func finish(p *Provider, enabled int) {
	p.Enabled = enabled != 0
	p.Masked = Mask(p.KeyLast4)
	p.BaseURLValid = providerpolicy.Valid(p.BaseURL)
	if p.Thinking == "" {
		p.Thinking = "auto"
	}
}

// Channels returns every channel with its models, ordered for the settings page.
func (s *Service) Channels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, kind, base_url, key_last4 FROM ai_channels ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("provider: channels: %w", err)
	}
	var out []Channel
	index := map[string]int{}
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.BaseURL, &c.KeyLast4); err != nil {
			rows.Close()
			return nil, fmt.Errorf("provider: channel scan: %w", err)
		}
		c.Masked = Mask(c.KeyLast4)
		c.BaseURLValid = providerpolicy.Valid(c.BaseURL)
		c.Models = []Model{}
		index[c.ID] = len(out)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	models, err := s.Models(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, m := range models {
		if i, ok := index[m.ChannelID]; ok {
			out[i].Models = append(out[i].Models, m)
		}
	}
	return out, nil
}

// Models returns models, optionally limited to one channel.
func (s *Service) Models(ctx context.Context, channelID string) ([]Model, error) {
	query := `SELECT m.id, m.channel_id, m.model, m.display_name, m.enabled,
		m.thinking, m.reasoning_effort, m.context_tokens, m.max_output_tokens
		FROM ai_models m`
	args := []any{}
	if channelID != "" {
		query += ` WHERE m.channel_id=?`
		args = append(args, channelID)
	}
	query += ` ORDER BY m.created_at`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("provider: models: %w", err)
	}
	defer rows.Close()
	out := []Model{}
	for rows.Next() {
		var m Model
		var on int
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.Model, &m.DisplayName, &on,
			&m.Thinking, &m.ReasoningEffort, &m.ContextTokens, &m.MaxOutputTokens); err != nil {
			return nil, fmt.Errorf("provider: model scan: %w", err)
		}
		m.Enabled = on != 0
		if m.Thinking == "" {
			m.Thinking = "auto"
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Secret returns the plaintext key of the channel behind one model. It is the
// single call in the panel that produces a key; callers must keep it out of
// logs, responses and audit events.
func (s *Service) Secret(ctx context.Context, modelID string) (string, error) {
	var blob string
	err := s.db.QueryRowContext(ctx, `SELECT c.key_cipher FROM ai_models m
		JOIN ai_channels c ON c.id = m.channel_id WHERE m.id=?`, modelID).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("provider: no model %q", modelID)
	}
	if err != nil {
		return "", fmt.Errorf("provider: secret: %w", err)
	}
	return openBlob(s.key, blob)
}

// ChannelSecret returns the plaintext key of one channel (connection tests and
// model discovery, neither of which has a model id yet).
func (s *Service) ChannelSecret(ctx context.Context, channelID string) (string, error) {
	var blob string
	err := s.db.QueryRowContext(ctx, `SELECT key_cipher FROM ai_channels WHERE id=?`, channelID).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("provider: no channel %q", channelID)
	}
	if err != nil {
		return "", fmt.Errorf("provider: channel secret: %w", err)
	}
	return openBlob(s.key, blob)
}

func openBlob(key []byte, blob string) (string, error) {
	if blob == "" {
		return "", nil // keyless channel
	}
	return open(key, blob)
}

// Delete removes one model. It exists for the settings page, not for the AI.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.w.Exec(ctx, "DELETE FROM ai_models WHERE id=?", id); err != nil {
		return fmt.Errorf("provider: delete: %w", err)
	}
	audit.Emit(ctx, audit.Event{Event: "ai.model_deleted", Module: "ai",
		Extra: map[string]any{"model_id": id}})
	return nil
}
