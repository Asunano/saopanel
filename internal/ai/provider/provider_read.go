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

// storedCiphertexts reports whether any provider already has a key. A missing
// ai_providers table (fresh install before migrations) counts as none.
func storedCiphertexts(db *sql.DB) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM ai_providers WHERE key_cipher <> ''`).Scan(&n)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return false, nil
		}
		return false, fmt.Errorf("provider: inspect stored keys: %w", err)
	}
	return n > 0, nil
}

// List returns every provider, masked, with validity computed from the URL.
func (s *Service) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, base_url, model, key_last4, enabled,
		thinking, reasoning_effort, context_tokens, max_output_tokens
		FROM ai_providers ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("provider: list: %w", err)
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		var p Provider
		var on int
		if err := rows.Scan(&p.ID, &p.Kind, &p.BaseURL, &p.Model, &p.KeyLast4, &on,
			&p.Thinking, &p.ReasoningEffort, &p.ContextTokens, &p.MaxOutputTokens); err != nil {
			return nil, fmt.Errorf("provider: scan: %w", err)
		}
		finish(&p, on)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get returns one provider by id, masked.
func (s *Service) Get(ctx context.Context, id string) (Provider, error) {
	var p Provider
	var on int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, kind, base_url, model, key_last4, enabled,
			thinking, reasoning_effort, context_tokens, max_output_tokens
			FROM ai_providers WHERE id=?`, id).
		Scan(&p.ID, &p.Kind, &p.BaseURL, &p.Model, &p.KeyLast4, &on,
			&p.Thinking, &p.ReasoningEffort, &p.ContextTokens, &p.MaxOutputTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, fmt.Errorf("provider: no provider %q", id)
	}
	if err != nil {
		return Provider{}, fmt.Errorf("provider: get: %w", err)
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

// byEndpoint reads a row by its canonical triple after a concurrent insert.
func (s *Service) byEndpoint(ctx context.Context, kind, baseURL, model string) (Provider, error) {
	var p Provider
	var on int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, kind, base_url, model, key_last4, enabled,
			thinking, reasoning_effort, context_tokens, max_output_tokens
			FROM ai_providers
		 WHERE kind=? AND base_url=? AND model=?`, kind, baseURL, model).
		Scan(&p.ID, &p.Kind, &p.BaseURL, &p.Model, &p.KeyLast4, &on,
			&p.Thinking, &p.ReasoningEffort, &p.ContextTokens, &p.MaxOutputTokens)
	if err != nil {
		return Provider{}, fmt.Errorf("provider: read back: %w", err)
	}
	finish(&p, on)
	return p, nil
}

// Secret returns the plaintext key for one provider. It is the single call in
// the panel that produces a key, and every caller must keep it out of logs,
// responses and audit events.
func (s *Service) Secret(ctx context.Context, id string) (string, error) {
	var blob string
	err := s.db.QueryRowContext(ctx, `SELECT key_cipher FROM ai_providers WHERE id=?`, id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("provider: no provider %q", id)
	}
	if err != nil {
		return "", fmt.Errorf("provider: secret: %w", err)
	}
	if blob == "" {
		return "", nil // keyless provider
	}
	return open(s.key, blob)
}

// Delete removes a provider. It exists for the settings page, not for the AI.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.w.Exec(ctx, "DELETE FROM ai_providers WHERE id=?", id); err != nil {
		return fmt.Errorf("provider: delete: %w", err)
	}
	audit.Emit(ctx, audit.Event{Event: "ai.provider_deleted", Module: "ai",
		Extra: map[string]any{"provider_id": id}})
	return nil
}
