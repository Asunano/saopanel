package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/providerpolicy"
	"saopanel/internal/core/audit"
)

// Channel and model writes. The settings page edits a channel once and then
// adds many models under it; the old Save (one triple + key) is an adapter in
// provider_save.go and shares these tables.

// ErrNotFound is a missing channel or model. The HTTP layer maps it to 404.
var ErrNotFound = errors.New("provider: not found")

// ErrChannelConflict rejects a second channel with the same kind+base_url.
var ErrChannelConflict = errors.New("provider: a channel with this kind and base_url already exists")

// SaveChannel creates or updates one channel. An empty Key keeps the stored
// credential, which is how the editor changes the endpoint or name without
// asking for the key again.
func (s *Service) SaveChannel(ctx context.Context, in ChannelSave) (Channel, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Key = strings.TrimSpace(in.Key)
	if !KindSupported(in.Kind) {
		return Channel{}, fmt.Errorf("%w: %s", ErrKindUnsupported, in.Kind)
	}
	normalized, err := endpoint.NormalizeBaseURL(in.BaseURL)
	if err != nil {
		return Channel{}, err
	}
	if in.ID == "" {
		return s.createOrTouchChannel(ctx, in, normalized)
	}
	return s.updateChannel(ctx, in, normalized)
}

func (s *Service) createOrTouchChannel(ctx context.Context, in ChannelSave, baseURL string) (Channel, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM ai_channels WHERE kind=? AND base_url=?`,
		in.Kind, baseURL).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Channel{}, fmt.Errorf("provider: find channel: %w", err)
	}
	now := s.now().UTC().UnixMilli()
	if errors.Is(err, sql.ErrNoRows) {
		blob, last, err := s.sealKey(in.Key)
		if err != nil {
			return Channel{}, err
		}
		id = newChannelID()
		if err := s.w.Exec(ctx, `INSERT INTO ai_channels
			(id, name, kind, base_url, key_cipher, key_last4, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?)`,
			id, in.Name, in.Kind, baseURL, blob, last, now, now); err != nil {
			return Channel{}, fmt.Errorf("provider: create channel: %w", err)
		}
	} else if err := s.touchChannel(ctx, id, in.Name, in.Key, now); err != nil {
		return Channel{}, err
	}
	audit.Emit(ctx, audit.Event{Event: "ai.channel_saved", Module: "ai",
		Extra: map[string]any{"channel_id": id, "kind": in.Kind}})
	return s.channel(ctx, id)
}

func (s *Service) updateChannel(ctx context.Context, in ChannelSave, baseURL string) (Channel, error) {
	if _, err := s.channel(ctx, in.ID); err != nil {
		return Channel{}, err
	}
	var other string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM ai_channels
		WHERE kind=? AND base_url=? AND id<>?`, in.Kind, baseURL, in.ID).Scan(&other)
	if err == nil {
		return Channel{}, ErrChannelConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Channel{}, fmt.Errorf("provider: check channel conflict: %w", err)
	}
	now := s.now().UTC().UnixMilli()
	if in.Key == "" {
		err = s.w.Exec(ctx, `UPDATE ai_channels SET name=?, kind=?, base_url=?, updated_at=?
			WHERE id=?`, in.Name, in.Kind, baseURL, now, in.ID)
	} else {
		blob, last, serr := s.sealKey(in.Key)
		if serr != nil {
			return Channel{}, serr
		}
		err = s.w.Exec(ctx, `UPDATE ai_channels SET name=?, kind=?, base_url=?,
			key_cipher=?, key_last4=?, updated_at=? WHERE id=?`,
			in.Name, in.Kind, baseURL, blob, last, now, in.ID)
	}
	if err != nil {
		return Channel{}, fmt.Errorf("provider: update channel: %w", err)
	}
	audit.Emit(ctx, audit.Event{Event: "ai.channel_saved", Module: "ai",
		Extra: map[string]any{"channel_id": in.ID, "kind": in.Kind}})
	return s.channel(ctx, in.ID)
}

// touchChannel updates the display name and, when supplied, the key.
func (s *Service) touchChannel(ctx context.Context, id, name, key string, now int64) error {
	if key == "" {
		return s.w.Exec(ctx, `UPDATE ai_channels SET name=?, updated_at=? WHERE id=?`, name, now, id)
	}
	blob, last, err := s.sealKey(key)
	if err != nil {
		return err
	}
	return s.w.Exec(ctx, `UPDATE ai_channels SET name=?, key_cipher=?, key_last4=?, updated_at=?
		WHERE id=?`, name, blob, last, now, id)
}

// DeleteChannel removes the channel and every model under it.
func (s *Service) DeleteChannel(ctx context.Context, id string) error {
	if _, err := s.channel(ctx, id); err != nil {
		return err
	}
	if err := s.w.Exec(ctx, "DELETE FROM ai_models WHERE channel_id=?", id); err != nil {
		return fmt.Errorf("provider: delete channel models: %w", err)
	}
	if err := s.w.Exec(ctx, "DELETE FROM ai_channels WHERE id=?", id); err != nil {
		return fmt.Errorf("provider: delete channel: %w", err)
	}
	audit.Emit(ctx, audit.Event{Event: "ai.channel_deleted", Module: "ai",
		Extra: map[string]any{"channel_id": id}})
	return nil
}

// AddModels inserts the named models under a channel, skipping duplicates. The
// bulk path is what "获取可用模型 → 选中几个 → 添加" calls; it never touches a
// model that is already there, so re-fetching is safe.
func (s *Service) AddModels(ctx context.Context, channelID string, in []ModelSave) (Channel, error) {
	channel, err := s.channel(ctx, channelID)
	if err != nil {
		return Channel{}, err
	}
	if !KindSupported(channel.Kind) {
		return Channel{}, fmt.Errorf("%w: %s", ErrKindUnsupported, channel.Kind)
	}
	now := s.now().UTC().UnixMilli()
	for _, m := range in {
		name := strings.TrimSpace(m.Model)
		if name == "" {
			continue
		}
		display := ""
		if m.DisplayName != nil {
			display = strings.TrimSpace(*m.DisplayName)
		}
		if err := s.w.Exec(ctx, `INSERT INTO ai_models
			(id, channel_id, model, display_name, enabled, thinking, reasoning_effort,
			 context_tokens, max_output_tokens, created_at, updated_at)
			VALUES (?,?,?,?,0,'auto','',0,0,?,?)
			ON CONFLICT(channel_id, model) DO UPDATE SET
				display_name = CASE WHEN excluded.display_name <> '' THEN excluded.display_name ELSE display_name END,
				updated_at = excluded.updated_at`,
			newModelID(), channelID, name, display, now, now); err != nil {
			return Channel{}, fmt.Errorf("provider: add model %q: %w", name, err)
		}
	}
	audit.Emit(ctx, audit.Event{Event: "ai.models_added", Module: "ai",
		Extra: map[string]any{"channel_id": channelID, "count": len(in)}})
	return s.channel(ctx, channelID)
}

// UpdateModel changes one model's display name, per-model knobs and enabled
// flag. Enabling also disables every other model, so the chat path keeps
// resolving exactly one.
func (s *Service) UpdateModel(ctx context.Context, in ModelSave) (Model, error) {
	if strings.TrimSpace(in.ID) == "" {
		return Model{}, fmt.Errorf("%w: model id is required", ErrNotFound)
	}
	if err := normalizeSettings(in.Settings); err != nil {
		return Model{}, err
	}
	sets := []string{"updated_at=?"}
	args := []any{s.now().UTC().UnixMilli()}
	if in.DisplayName != nil {
		sets = append(sets, "display_name=?")
		args = append(args, strings.TrimSpace(*in.DisplayName))
	}
	if in.Enabled != nil {
		sets = append(sets, "enabled=?")
		args = append(args, boolInt(*in.Enabled))
	}
	appendSettings(&sets, &args, in.Settings)
	query := "UPDATE ai_models SET " + strings.Join(sets, ", ") + " WHERE id=?"
	if err := s.w.Exec(ctx, query, append(args, in.ID)...); err != nil {
		return Model{}, fmt.Errorf("provider: update model: %w", err)
	}
	if in.Enabled != nil && *in.Enabled {
		if err := s.disableOtherModels(ctx, in.ID); err != nil {
			return Model{}, err
		}
	}
	return s.model(ctx, in.ID)
}

// EnableModel is the row toggle: exactly one model is enabled at a time.
func (s *Service) EnableModel(ctx context.Context, id string, on bool) (Model, error) {
	return s.UpdateModel(ctx, ModelSave{ID: id, Enabled: &on})
}

// FetchModels lists the models behind a saved channel. It lives here rather
// than in fetch.go because it reads the database; fetch.go is the HTTP half
// (lint-arch rule 10 keeps transport and SQL in separate files).
func (s *Service) FetchModels(ctx context.Context, channelID string) ([]string, error) {
	var kind, baseURL string
	err := s.db.QueryRowContext(ctx, `SELECT kind, base_url FROM ai_channels WHERE id=?`,
		channelID).Scan(&kind, &baseURL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: no channel %q", ErrNotFound, channelID)
	}
	if err != nil {
		return nil, fmt.Errorf("provider: fetch channel: %w", err)
	}
	key, err := s.ChannelSecret(ctx, channelID)
	if err != nil {
		return nil, err
	}
	return FetchModels(ctx, kind, baseURL, key)
}

func (s *Service) model(ctx context.Context, id string) (Model, error) {
	var m Model
	var on int
	err := s.db.QueryRowContext(ctx, `SELECT m.id, m.channel_id, m.model, m.display_name,
		m.enabled, m.thinking, m.reasoning_effort, m.context_tokens, m.max_output_tokens
		FROM ai_models m WHERE m.id=?`, id).
		Scan(&m.ID, &m.ChannelID, &m.Model, &m.DisplayName, &on, &m.Thinking,
			&m.ReasoningEffort, &m.ContextTokens, &m.MaxOutputTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return Model{}, fmt.Errorf("%w: no model %q", ErrNotFound, id)
	}
	if err != nil {
		return Model{}, fmt.Errorf("provider: get model: %w", err)
	}
	m.Enabled = on != 0
	if m.Thinking == "" {
		m.Thinking = "auto"
	}
	return m, nil
}

func (s *Service) channel(ctx context.Context, id string) (Channel, error) {
	var c Channel
	err := s.db.QueryRowContext(ctx, `SELECT id, name, kind, base_url, key_last4
		FROM ai_channels WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.Kind, &c.BaseURL, &c.KeyLast4)
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, fmt.Errorf("%w: no channel %q", ErrNotFound, id)
	}
	if err != nil {
		return Channel{}, fmt.Errorf("provider: get channel: %w", err)
	}
	c.Masked = Mask(c.KeyLast4)
	c.BaseURLValid = providerpolicy.Valid(c.BaseURL)
	models, err := s.Models(ctx, id)
	if err != nil {
		return Channel{}, err
	}
	c.Models = models
	return c, nil
}
