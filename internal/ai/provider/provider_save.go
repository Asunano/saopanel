package provider

import (
	"context"
	"fmt"
	"strings"

	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/providerpolicy"
	"saopanel/internal/store/writer"
)

// Save inserts or updates the provider a request names. The database, not a
// caller id or an HTTP-side copy, decides whether the triple already exists.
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
	rows, err := s.rowsFor(ctx, in.Kind, in.Model)
	if err != nil {
		return Provider{}, err
	}
	idx, found := providerpolicy.Match(rows, in.Kind, in.BaseURL, in.Model)
	enabled := in.Enabled == nil || *in.Enabled
	if found {
		return s.saveMatched(ctx, in, rows[idx], enabled)
	}
	if !KindSupported(in.Kind) {
		return Provider{}, fmt.Errorf("%w: %q", ErrKindUnsupported, in.Kind)
	}
	normalized, err := endpoint.NormalizeBaseURL(in.BaseURL)
	if err != nil {
		return Provider{}, err
	}
	in.BaseURL = normalized
	if err := validate(in); err != nil {
		return Provider{}, err
	}
	return s.saveNew(ctx, in, enabled)
}

func normalizeSave(in Save) Save {
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.Model = strings.TrimSpace(in.Model)
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.ID = strings.TrimSpace(in.ID)
	in.Key = strings.TrimSpace(in.Key)
	return in
}

// rowsFor loads the candidates for one kind and model. Comparing canonical
// URLs in Go is what makes ".../v1/" and ".../v1" the same row.
func (s *Service) rowsFor(ctx context.Context, kind, model string) ([]providerpolicy.Row, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, base_url, model, enabled
		FROM ai_providers WHERE kind=? AND model=?`, kind, model)
	if err != nil {
		return nil, fmt.Errorf("provider: inspect existing: %w", err)
	}
	defer rows.Close()
	var out []providerpolicy.Row
	for rows.Next() {
		var row providerpolicy.Row
		var on int
		if err := rows.Scan(&row.ID, &row.Kind, &row.BaseURL, &row.Model, &on); err != nil {
			return nil, fmt.Errorf("provider: scan existing: %w", err)
		}
		row.Enabled = on != 0
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Service) saveMatched(ctx context.Context, in Save, row providerpolicy.Row, enabled bool) (Provider, error) {
	if !KindSupported(row.Kind) {
		if enabled || in.Key != "" {
			return Provider{}, fmt.Errorf("%w: only enabled=false and no key are allowed", ErrKindUnsupported)
		}
	}
	if err := providerpolicy.CheckExisting(row, enabled, in.Key != ""); err != nil {
		return Provider{}, err
	}
	if !providerpolicy.Valid(row.BaseURL) {
		// Only reachable with enabled=false and no key: the row may be turned
		// off, never rewritten into a working endpoint by guessing.
		if err := s.disableRow(ctx, row.ID); err != nil {
			return Provider{}, err
		}
		return s.readBack(ctx, row.ID, in.Key)
	}
	return s.writeExisting(ctx, in, row.ID, enabled)
}

func (s *Service) disableRow(ctx context.Context, id string) error {
	now := s.now().UTC().UnixMilli()
	if err := s.w.Exec(ctx, `UPDATE ai_providers SET enabled=0, updated_at=? WHERE id=?`,
		now, id); err != nil {
		return fmt.Errorf("provider: disable: %w", err)
	}
	return nil
}

func (s *Service) writeExisting(ctx context.Context, in Save, id string, enabled bool) (Provider, error) {
	cipherText, last, err := s.cipherForID(ctx, id, in.Key)
	if err != nil {
		return Provider{}, err
	}
	now := s.now().UTC().UnixMilli()
	sets := []string{"key_cipher=?", "key_last4=?", "enabled=?", "updated_at=?"}
	args := []any{cipherText, last, boolInt(enabled), now}
	appendSettings(&sets, &args, in.Settings)
	update := writer.Stmt{Query: "UPDATE ai_providers SET " + strings.Join(sets, ", ") +
		" WHERE id=?", Args: append(args, id)}
	if enabled {
		disableOthers := writer.Stmt{Query: `UPDATE ai_providers SET enabled=0, updated_at=?
			WHERE enabled=1 AND id<>?`, Args: []any{now, id}}
		err = s.w.ExecGroup(ctx, []writer.Stmt{disableOthers, update})
	} else {
		err = s.w.Exec(ctx, update.Query, update.Args...)
	}
	if err != nil {
		return Provider{}, fmt.Errorf("provider: save: %w", err)
	}
	return s.readBack(ctx, id, in.Key)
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

func (s *Service) saveNew(ctx context.Context, in Save, enabled bool) (Provider, error) {
	cipherText, last, err := s.cipherFor(ctx, in)
	if err != nil {
		return Provider{}, err
	}
	id := newID()
	now := s.now().UTC().UnixMilli()
	thinking, effort, contextTokens, maxOutput, thinkSet, effortSet, contextSet, outputSet :=
		settingsForInsert(in.Settings)
	insert := writer.Stmt{Query: `INSERT INTO ai_providers
		(id, kind, base_url, model, key_cipher, key_last4, enabled, created_at, updated_at,
		 thinking, reasoning_effort, context_tokens, max_output_tokens)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(kind, base_url, model) DO UPDATE SET
			key_cipher = excluded.key_cipher, key_last4 = excluded.key_last4,
			enabled = excluded.enabled, updated_at = excluded.updated_at,
			thinking = CASE WHEN ? THEN excluded.thinking ELSE thinking END,
			reasoning_effort = CASE WHEN ? THEN excluded.reasoning_effort ELSE reasoning_effort END,
			context_tokens = CASE WHEN ? THEN excluded.context_tokens ELSE context_tokens END,
			max_output_tokens = CASE WHEN ? THEN excluded.max_output_tokens ELSE max_output_tokens END`,
		Args: []any{id, in.Kind, in.BaseURL, in.Model, cipherText, last,
			boolInt(enabled), now, now, thinking, effort, contextTokens, maxOutput,
			boolInt(thinkSet), boolInt(effortSet), boolInt(contextSet), boolInt(outputSet)}}
	if enabled {
		// A direct API write cannot leave two enabled providers behind, even
		// when the new row's URL is spelled differently from the old one.
		disableOthers := writer.Stmt{Query: `UPDATE ai_providers SET enabled=0, updated_at=?
			WHERE enabled=1`, Args: []any{now}}
		err = s.w.ExecGroup(ctx, []writer.Stmt{disableOthers, insert})
	} else {
		err = s.w.Exec(ctx, insert.Query, insert.Args...)
	}
	if err != nil {
		return Provider{}, fmt.Errorf("provider: save: %w", err)
	}
	p, err := s.Get(ctx, id)
	if err != nil {
		// A concurrent insert of the same canonical triple won the conflict;
		// reading by endpoint returns the row that actually exists.
		p, err = s.byEndpoint(ctx, in.Kind, in.BaseURL, in.Model)
	}
	if err != nil {
		return Provider{}, err
	}
	emitSaved(ctx, p, in.Key)
	return p, nil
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

func (s *Service) readBack(ctx context.Context, id, rawKey string) (Provider, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return Provider{}, err
	}
	emitSaved(ctx, p, rawKey)
	return p, nil
}

func (s *Service) cipherForID(ctx context.Context, id, newKey string) (string, string, error) {
	if newKey != "" {
		blob, err := seal(s.key, []byte(newKey))
		if err != nil {
			return "", "", err
		}
		return blob, last4(newKey), nil
	}
	var blob, last string
	err := s.db.QueryRowContext(ctx, `SELECT key_cipher, key_last4 FROM ai_providers WHERE id=?`, id).
		Scan(&blob, &last)
	if err != nil {
		return "", "", fmt.Errorf("provider: read existing: %w", err)
	}
	return blob, last, nil
}

// cipherFor decides what a brand-new row stores: a fresh key or nothing.
func (s *Service) cipherFor(_ context.Context, in Save) (string, string, error) {
	if in.Key == "" {
		return "", "", nil
	}
	blob, err := seal(s.key, []byte(in.Key))
	if err != nil {
		return "", "", err
	}
	return blob, last4(in.Key), nil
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
