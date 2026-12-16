package provider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"saopanel/internal/ai/endpoint"
	"saopanel/internal/store/writer"
)

// Save is the legacy single-row write: it names kind+base_url+model and lets a
// plaintext key travel with it. The new UI writes a channel once and then adds
// models; this adapter keeps the old HTTP contract working by resolving or
// creating the channel behind the triple. The key lives on that channel from
// now on, so two models on one endpoint share one credential.
func (s *Service) Save(ctx context.Context, in Save) (Provider, error) {
	in = normalizeSave(in)
	if err := normalizeSettings(in.Settings); err != nil {
		return Provider{}, err
	}
	if in.Kind == "" {
		return Provider{}, fmt.Errorf("provider: kind is required (openai|ollama)")
	}
	if in.Model == "" {
		return Provider{}, fmt.Errorf("provider: model is required")
	}
	enabled := in.Enabled == nil || *in.Enabled
	if !KindSupported(in.Kind) {
		return s.saveUnsupportedKind(ctx, in, enabled)
	}
	normalized, err := endpoint.NormalizeBaseURL(in.BaseURL)
	if err != nil {
		return s.disableStoredRow(ctx, in, enabled, err)
	}
	in.BaseURL = normalized
	if err := validate(in); err != nil {
		return Provider{}, err
	}
	channelID, found, err := s.findChannelCanonical(ctx, in.Kind, in.BaseURL)
	if err != nil {
		return Provider{}, err
	}
	if found {
		// A row stored as ".../v1/" is the same channel as ".../v1": reuse it
		// so a close/rekey keeps the model id instead of creating a duplicate.
		if in.Key != "" {
			if err := s.setChannelKey(ctx, channelID, in.Key); err != nil {
				return Provider{}, err
			}
		}
	} else if channelID, err = s.ensureChannel(ctx, in.Kind, in.BaseURL, in.Key); err != nil {
		return Provider{}, err
	}
	modelID, err := s.ensureModel(ctx, channelID, in.Model, enabled, in.Settings)
	if err != nil {
		return Provider{}, err
	}
	p, err := s.Get(ctx, modelID)
	if err != nil {
		return Provider{}, err
	}
	emitSaved(ctx, p, in.Key)
	return p, nil
}

// saveUnsupportedKind keeps the old repair path: an unsupported row may be
// turned off, but never enabled, rekeyed or created through this API.
func (s *Service) saveUnsupportedKind(ctx context.Context, in Save, enabled bool) (Provider, error) {
	id, found, err := s.findModelByRaw(ctx, in.Kind, in.BaseURL, in.Model)
	if err != nil {
		return Provider{}, err
	}
	if !found || enabled || in.Key != "" {
		return Provider{}, fmt.Errorf("%w: %s", ErrKindUnsupported, in.Kind)
	}
	return s.disableModel(ctx, id)
}

// disableStoredRow allows the only write an invalid legacy row may receive:
// enabled=false with no key. Everything else is the URL rule.
func (s *Service) disableStoredRow(ctx context.Context, in Save, enabled bool, cause error) (Provider, error) {
	id, found, err := s.findModelByRaw(ctx, in.Kind, in.BaseURL, in.Model)
	if err != nil {
		return Provider{}, err
	}
	if found && !enabled && in.Key == "" {
		return s.disableModel(ctx, id)
	}
	return Provider{}, fmt.Errorf("%w: 该行地址不合规，只能停用或删除后重新添加", cause)
}

func (s *Service) findModelByRaw(ctx context.Context, kind, rawURL, model string) (string, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT m.id FROM ai_models m
		JOIN ai_channels c ON c.id = m.channel_id
		WHERE c.kind=? AND rtrim(c.base_url, '/')=rtrim(?, '/') AND m.model=?`,
		kind, rawURL, model).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("provider: find legacy row: %w", err)
	}
	return id, true, nil
}

func (s *Service) disableModel(ctx context.Context, id string) (Provider, error) {
	if err := s.w.Exec(ctx, `UPDATE ai_models SET enabled=0, updated_at=? WHERE id=?`,
		s.now().UTC().UnixMilli(), id); err != nil {
		return Provider{}, fmt.Errorf("provider: disable: %w", err)
	}
	return s.Get(ctx, id)
}

func normalizeSave(in Save) Save {
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.Model = strings.TrimSpace(in.Model)
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.ID = strings.TrimSpace(in.ID)
	in.Key = strings.TrimSpace(in.Key)
	return in
}

// ensureChannel resolves (kind, base_url) to a channel and applies a fresh key
// when one was supplied. It never clears a stored key, and it is one statement:
// a second concurrent Save for the same endpoint must not fail on
// idx_ai_channels_endpoint (and take the rest of its batch down with it).
func (s *Service) ensureChannel(ctx context.Context, kind, baseURL, key string) (string, error) {
	blob, last, err := s.sealKey(key)
	if err != nil {
		return "", err
	}
	now := s.now().UTC().UnixMilli()
	if err := s.w.Exec(ctx, `INSERT INTO ai_channels
		(id, name, kind, base_url, key_cipher, key_last4, created_at, updated_at)
		VALUES (?,? ,?,?,?,?,?,?)
		ON CONFLICT(kind, base_url) DO UPDATE SET
			key_cipher = CASE WHEN excluded.key_cipher <> '' THEN excluded.key_cipher ELSE key_cipher END,
			key_last4 = CASE WHEN excluded.key_cipher <> '' THEN excluded.key_last4 ELSE key_last4 END,
			updated_at = excluded.updated_at`,
		newChannelID(), "", kind, baseURL, blob, last, now, now); err != nil {
		return "", fmt.Errorf("provider: save channel: %w", err)
	}
	return s.channelIDByEndpoint(ctx, kind, baseURL)
}

// ensureModel inserts or updates the model under a channel. The settings patch
// keeps unnamed knobs; enabling one model disables the rest (the chat path
// resolves exactly one), and those two writes share one transaction.
func (s *Service) ensureModel(ctx context.Context, channelID, model string, enabled bool, settings *SettingsPatch) (string, error) {
	id, found, err := s.modelID(ctx, channelID, model)
	if err != nil {
		return "", err
	}
	now := s.now().UTC().UnixMilli()
	var write writer.Stmt
	if !found {
		id = newModelID()
		thinking, effort, ctxTokens, maxOut, _, _, _, _ := settingsForInsert(settings)
		write = writer.Stmt{Query: `INSERT INTO ai_models
			(id, channel_id, model, display_name, enabled, thinking, reasoning_effort,
			 context_tokens, max_output_tokens, created_at, updated_at)
			VALUES (?,?,?,'',?,?,?,?,?,?,?)`,
			Args: []any{id, channelID, model, boolInt(enabled), thinking, effort, ctxTokens, maxOut, now, now}}
	} else {
		sets := []string{"enabled=?", "updated_at=?"}
		args := []any{boolInt(enabled), now}
		appendSettings(&sets, &args, settings)
		query := "UPDATE ai_models SET " + strings.Join(sets, ", ") + " WHERE id=?"
		write = writer.Stmt{Query: query, Args: append(args, id)}
	}
	stmts := []writer.Stmt{write}
	if enabled {
		stmts = append(stmts, disableOtherStmt(id, now))
	}
	if err := s.w.ExecGroup(ctx, stmts); err != nil {
		return "", fmt.Errorf("provider: save model: %w", err)
	}
	return id, nil
}

func (s *Service) modelID(ctx context.Context, channelID, model string) (string, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM ai_models WHERE channel_id=? AND model=?`,
		channelID, model).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("provider: find model: %w", err)
	}
	return id, true, nil
}

// findChannelCanonical compares normalized endpoints, which is what keeps a
// legacy ".../v1/" row from becoming a second channel.
func (s *Service) findChannelCanonical(ctx context.Context, kind, normalized string) (string, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, base_url FROM ai_channels WHERE kind=?`, kind)
	if err != nil {
		return "", false, fmt.Errorf("provider: list channels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, base string
		if err := rows.Scan(&id, &base); err != nil {
			return "", false, fmt.Errorf("provider: scan channel: %w", err)
		}
		if canonical, err := endpoint.NormalizeBaseURL(base); err == nil && canonical == normalized {
			return id, true, nil
		}
	}
	return "", false, rows.Err()
}

func (s *Service) setChannelKey(ctx context.Context, id, key string) error {
	blob, last, err := s.sealKey(key)
	if err != nil {
		return err
	}
	if err := s.w.Exec(ctx, `UPDATE ai_channels SET key_cipher=?, key_last4=?, updated_at=?
		WHERE id=?`, blob, last, s.now().UTC().UnixMilli(), id); err != nil {
		return fmt.Errorf("provider: update channel key: %w", err)
	}
	return nil
}

// disableOtherStmt is the "exactly one enabled model" half of an enable write.
// It is always queued in the same transaction as the write that enables the
// chosen model: applied apart, a failure leaves two enabled rows and the chat
// path silently keeps the old model.
func disableOtherStmt(keepID string, now int64) writer.Stmt {
	return writer.Stmt{
		Query: `UPDATE ai_models SET enabled=0, updated_at=? WHERE enabled=1 AND id<>?`,
		Args:  []any{now, keepID},
	}
}

func (s *Service) sealKey(key string) (string, string, error) {
	if strings.TrimSpace(key) == "" {
		return "", "", nil
	}
	blob, err := seal(s.key, []byte(key))
	if err != nil {
		return "", "", err
	}
	return blob, last4(key), nil
}

// appendSettings adds only the knobs the caller actually named. This is why
// "改 Key" can omit settings without resetting thinking/context budgets.
func appendSettings(sets *[]string, args *[]any, p *SettingsPatch) {
	if p == nil {
		return
	}
	if p.Thinking != nil {
		*sets = append(*sets, "thinking=?")
		*args = append(*args, *p.Thinking)
	}
	if p.ReasoningEffort != nil {
		*sets = append(*sets, "reasoning_effort=?")
		*args = append(*args, *p.ReasoningEffort)
	}
	if p.ContextTokens != nil {
		*sets = append(*sets, "context_tokens=?")
		*args = append(*args, *p.ContextTokens)
	}
	if p.MaxOutputTokens != nil {
		*sets = append(*sets, "max_output_tokens=?")
		*args = append(*args, *p.MaxOutputTokens)
	}
}

// normalizeSettings keeps the stored values in a small, explicit vocabulary.
// Empty thinking is "auto" rather than a fourth state nobody can render.
func normalizeSettings(p *SettingsPatch) error {
	if p == nil {
		return nil
	}
	if p.Thinking != nil {
		t := strings.ToLower(strings.TrimSpace(*p.Thinking))
		if t == "" {
			t = "auto"
		}
		switch t {
		case "auto", "on", "off":
		default:
			return fmt.Errorf("provider: thinking must be auto, on or off")
		}
		*p.Thinking = t
	}
	if p.ReasoningEffort != nil {
		e := strings.ToLower(strings.TrimSpace(*p.ReasoningEffort))
		switch e {
		case "", "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf("provider: reasoning_effort must be low, medium, high, xhigh or max")
		}
		*p.ReasoningEffort = e
	}
	if p.ContextTokens != nil && (*p.ContextTokens < 0 || *p.ContextTokens > 1_000_000) {
		return fmt.Errorf("provider: context_tokens must be between 0 and 1000000")
	}
	if p.MaxOutputTokens != nil && (*p.MaxOutputTokens < 0 || *p.MaxOutputTokens > 384_000) {
		return fmt.Errorf("provider: max_output_tokens must be between 0 and 384000")
	}
	return nil
}

func settingsForInsert(p *SettingsPatch) (thinking, effort string, contextTokens, maxOutput int64,
	thinkSet, effortSet, contextSet, outputSet bool) {
	thinking, effort = "auto", ""
	if p == nil {
		return thinking, effort, 0, 0, false, false, false, false
	}
	if p.Thinking != nil {
		thinking, thinkSet = *p.Thinking, true
	}
	if p.ReasoningEffort != nil {
		effort, effortSet = *p.ReasoningEffort, true
	}
	if p.ContextTokens != nil {
		contextTokens, contextSet = *p.ContextTokens, true
	}
	if p.MaxOutputTokens != nil {
		maxOutput, outputSet = *p.MaxOutputTokens, true
	}
	return thinking, effort, contextTokens, maxOutput, thinkSet, effortSet, contextSet, outputSet
}
