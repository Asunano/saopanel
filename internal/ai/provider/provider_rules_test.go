package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"saopanel/internal/ai/endpoint"
)

// TestListAndGetAreMasked: no read path returns the secret.
func TestListAndGetAreMasked(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	list, err := h.svc.List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	one, err := h.svc.Get(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	for _, p := range []Provider{list[0], one} {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(b), testKey) || strings.Contains(string(b), "sk-live") {
			t.Fatalf("provider JSON leaks the key: %s", b)
		}
		if p.Masked != "sk-****"+testLast4 {
			t.Fatalf("masked = %q", p.Masked)
		}
		if !p.BaseURLValid {
			t.Fatalf("a legal row reported base_url_valid=false: %+v", p)
		}
	}
}

// TestKeylessProviderStoresNothing: ollama has no key, and Secret says so.
func TestKeylessProviderStoresNothing(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), Save{
		Kind: KindOllama, BaseURL: "http://127.0.0.1:11434/v1", Model: "llama3",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.KeyLast4 != "" || saved.Masked != "" {
		t.Fatalf("keyless provider has a mask: %+v", saved)
	}
	secret, err := h.svc.Secret(context.Background(), saved.ID)
	if err != nil || secret != "" {
		t.Fatalf("Secret = %q, %v", secret, err)
	}
}

// TestValidationRejectsNonsense: a typo must fail here, not at the first call.
func TestValidationRejectsNonsense(t *testing.T) {
	h := newHarness(t)
	cases := []Save{
		{Kind: "openai"}, // no base_url
		{Kind: "openai", BaseURL: "api.example.com/v1", Model: "m"},        // not a URL
		{Kind: "openai", BaseURL: "https://x/v1", Model: ""},               // no model
		{Kind: "wat", BaseURL: "https://x/v1", Model: "m"},                 // unknown kind
		{Kind: KindOpenAI, BaseURL: "https://api.example.com", Model: "m"}, // bare host
		{Kind: KindOpenAI, BaseURL: "https://api.example.com/v1beta", Model: "m"},
		{Kind: KindOpenAI, BaseURL: "https://api.example.com/v2", Model: "m"},
		{Kind: KindOpenAI, BaseURL: "https://api.example.com/v1/chat/completions", Model: "m"},
		{Kind: KindOpenAI, BaseURL: "https://api.example.com/v1?key=x", Model: "m"},
		{Kind: KindOpenAI, BaseURL: "https://api.example.com/v1#frag", Model: "m"},
	}
	for _, in := range cases {
		if _, err := h.svc.Save(context.Background(), in); err == nil {
			t.Fatalf("Save(%+v) accepted nonsense", in)
		}
	}
}

// A new triple is new even when the request carries an id: the id may not
// smuggle a non-/v1 endpoint into the table.
func TestNewTripleWithIDStillRequiresV1(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Save(context.Background(), Save{
		ID: "aip_caller_supplied", Kind: KindOpenAI,
		BaseURL: "https://api.example.com", Model: "gpt-4o", Key: testKey,
	})
	if err == nil || !errors.Is(err, endpoint.ErrInvalid) {
		t.Fatalf("Save with id and bare base_url: err = %v", err)
	}
}

// Two enabled saves in a row: the second must atomically disable the first,
// without the settings page having to send the disable request first.
func TestSaveKeepsOnlyOneEnabled(t *testing.T) {
	h := newHarness(t)
	first, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save first: %v", err)
	}
	second, err := h.svc.Save(context.Background(), Save{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Model: "gpt-4o", Key: testKey,
	})
	if err != nil {
		t.Fatalf("Save second: %v", err)
	}
	if second.Enabled != true {
		t.Fatalf("second row is not enabled: %+v", second)
	}
	list, err := h.svc.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, p := range list {
		if p.ID != second.ID && p.Enabled {
			t.Fatalf("two enabled rows: first=%s second=%s list=%+v", first.ID, second.ID, list)
		}
	}
}

// Anthropic has no client in this panel. A new anthropic row is refused, and an
// old row may only be switched off; enabling it again is refused.
func TestAnthropicOnlyDisableExisting(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.Save(context.Background(), Save{
		Kind: KindAnthropic, BaseURL: "https://api.anthropic.com/v1", Model: "claude", Enabled: boolPtr(false),
	}); err == nil || !errors.Is(err, ErrKindUnsupported) {
		t.Fatalf("new anthropic row: err = %v", err)
	}
	now := h.svc.now().UTC().UnixMilli()
	seedLegacyRow(t, h, "aich_old_anthropic", "aim_old_anthropic",
		KindAnthropic, "https://api.anthropic.com", "claude", now)
	if _, err := h.svc.Save(context.Background(), Save{
		ID: "aim_old_anthropic", Kind: KindAnthropic,
		BaseURL: "https://api.anthropic.com", Model: "claude",
	}); err == nil || !errors.Is(err, ErrKindUnsupported) {
		t.Fatalf("enabling legacy anthropic: err = %v", err)
	}
	if _, err := h.svc.Save(context.Background(), Save{
		ID: "aim_old_anthropic", Kind: KindAnthropic,
		BaseURL: "https://api.anthropic.com", Model: "claude", Enabled: boolPtr(false),
	}); err != nil {
		t.Fatalf("disabling legacy anthropic: %v", err)
	}
}

func boolPtr(b bool) *bool { return &b }

// A row seeded before the /v1 rule can only be switched off. Enabling it again
// is refused, even if the request otherwise looks like a no-op save.
func TestLegacyBaseURLCanOnlyDisable(t *testing.T) {
	h := newHarness(t)
	now := h.svc.now().UTC().UnixMilli()
	seedLegacyRow(t, h, "aich_legacy_bare", "aim_legacy_bare",
		KindOpenAI, "https://api.openai.com", "gpt-4o", now)
	on := true
	_, err := h.svc.Save(context.Background(), Save{
		ID: "aim_legacy_bare", Kind: KindOpenAI,
		BaseURL: "https://api.openai.com", Model: "gpt-4o", Enabled: &on,
	})
	if !errors.Is(err, endpoint.ErrInvalid) {
		t.Fatalf("enabling a legacy bare row: err = %v", err)
	}
	off := false
	saved, err := h.svc.Save(context.Background(), Save{
		ID: "aim_legacy_bare", Kind: KindOpenAI,
		BaseURL: "https://api.openai.com", Model: "gpt-4o", Enabled: &off,
	})
	if err != nil {
		t.Fatalf("disabling a legacy row: %v", err)
	}
	if saved.ID != "aim_legacy_bare" || saved.Enabled || saved.BaseURLValid {
		t.Fatalf("legacy row after disable = %+v", saved)
	}
}

// A legal row stored with a trailing slash is one row, not two. Closing it via
// the canonical spelling must update the original id and leave it disabled.
func TestTrailingSlashLegacyRowIsClosedInPlace(t *testing.T) {
	h := newHarness(t)
	now := h.svc.now().UTC().UnixMilli()
	seedLegacyRow(t, h, "aich_slash", "aim_slash",
		KindOpenAI, "https://api.example.com/v1/", "gpt-4o", now)
	off := false
	saved, err := h.svc.Save(context.Background(), Save{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Model: "gpt-4o", Enabled: &off,
	})
	if err != nil {
		t.Fatalf("close slash row: %v", err)
	}
	if saved.ID != "aim_slash" || saved.Enabled {
		t.Fatalf("saved = %+v, want the original id disabled", saved)
	}
	list, err := h.svc.List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("rows = %+v, %v; want exactly one", list, err)
	}
}


// seedLegacyRow writes the two new tables the way the 0040 migration does: one
// channel per endpoint, one model under it. The old ai_providers table is no
// longer read, so a legacy-row test seeds these instead.
func seedLegacyRow(t *testing.T, h *harness, channelID, modelID, kind, baseURL, model string, now int64) {
	t.Helper()
	if _, err := h.svc.db.Exec(`INSERT INTO ai_channels
		(id, name, kind, base_url, key_cipher, key_last4, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)`, channelID, "", kind, baseURL, "", "", now, now); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if _, err := h.svc.db.Exec(`INSERT INTO ai_models
		(id, channel_id, model, display_name, enabled, thinking, reasoning_effort,
		 context_tokens, max_output_tokens, created_at, updated_at)
		VALUES (?,?,?,'',1,'auto','',0,0,?,?)`, modelID, channelID, model, now, now); err != nil {
		t.Fatalf("seed model: %v", err)
	}
}
