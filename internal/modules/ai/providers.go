package ai

// The model-configuration endpoints (settings page). Three routes on the same
// module so that switching the assistant off removes them exactly like /chat:
//   GET    /providers       masked list
//   PUT    /providers       create or update (upsert on kind+base_url+model)
//   DELETE /providers/{id}  remove one
//
// A plaintext key only ever travels in the PUT body. Every response carries
// provider.Provider, whose key field is the mask, and this file never calls
// Secret, so no handler can echo a key even by accident.
//
// The HTTP layer talks to ProviderStore, not *provider.Service: a test can
// serve these routes with a fake store and no database.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/ai/client"
	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/provider"
)

// ProviderStore is the slice of provider.Service these routes need. Deps.Store
// injects a fake in tests; production leaves it nil and falls back to the
// service the composition root already built. Secret is here only for the
// connection test: no handler ever sends it back.
type ProviderStore interface {
	List(ctx context.Context) ([]provider.Provider, error)
	Save(ctx context.Context, in provider.Save) (provider.Provider, error)
	Delete(ctx context.Context, id string) error
	Secret(ctx context.Context, id string) (string, error)
}

// providerInput is the PUT body. It is a separate snake_case DTO on purpose:
// provider.Save has no json tags, so decoding into it would expect "BaseURL".
type providerInput struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Key     string `json:"key"`
	Enabled *bool  `json:"enabled"`
	// Flat settings keep the wire readable; omitted fields preserve the stored
	// knobs. The UI sends all four when the operator presses Save.
	Thinking        *string `json:"thinking"`
	ReasoningEffort *string `json:"reasoning_effort"`
	ContextTokens   *int64  `json:"context_tokens"`
	MaxOutputTokens *int64  `json:"max_output_tokens"`
}

type providersPayload struct {
	Providers []provider.Provider `json:"providers"`
}

// store returns the store these routes use, or nil when the module is not
// wired. A nil *provider.Service must not become a non-nil interface value.
func (m *Module) store() ProviderStore {
	if m.deps.Store != nil {
		return m.deps.Store
	}
	if m.deps.Providers == nil {
		return nil
	}
	return m.deps.Providers
}

// handleProvidersList answers GET /providers with masked rows only.
func (m *Module) handleProvidersList(w http.ResponseWriter, r *http.Request) {
	store := m.store()
	if store == nil {
		m.writeUnavailable(w)
		return
	}
	list, err := store.List(r.Context())
	if err != nil {
		m.log().Warn("ai providers: list failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "provider_list_failed",
			"could not read the model configuration")
		return
	}
	if list == nil {
		list = []provider.Provider{}
	}
	writeJSON(w, http.StatusOK, providersPayload{Providers: list})
}

// handleProviderSave answers PUT /providers. All existence and URL rules live
// in provider.Service: this layer decodes, delegates and maps the coded error.
// A second copy here was the reason an old row could be enabled through HTTP.
func (m *Module) handleProviderSave(w http.ResponseWriter, r *http.Request) {
	store := m.store()
	if store == nil {
		m.writeUnavailable(w)
		return
	}
	var in providerInput
	if !decodeJSON(w, r, &in) {
		return
	}
	p, err := store.Save(r.Context(), provider.Save{
		ID: strings.TrimSpace(in.ID), Kind: in.Kind, BaseURL: in.BaseURL,
		Model: in.Model, Key: in.Key, Enabled: in.Enabled, Settings: inputSettings(in),
	})
	if err != nil {
		writeProviderSaveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": p})
}

// inputSettings preserves the difference between "field omitted" and "field
// deliberately set to zero"; a rekey body does not carry settings at all.
func inputSettings(in providerInput) *provider.SettingsPatch {
	if in.Thinking == nil && in.ReasoningEffort == nil &&
		in.ContextTokens == nil && in.MaxOutputTokens == nil {
		return nil
	}
	return &provider.SettingsPatch{
		Thinking: in.Thinking, ReasoningEffort: in.ReasoningEffort,
		ContextTokens: in.ContextTokens, MaxOutputTokens: in.MaxOutputTokens,
	}
}

func writeProviderSaveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, provider.ErrKindUnsupported):
		writeJSONError(w, http.StatusBadRequest, "provider_kind_unsupported",
			"anthropic 只能停用或删除")
	case errors.Is(err, endpoint.ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, "provider_base_url_invalid", err.Error())
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid_provider", err.Error())
	}
}

// handleProviderDelete answers DELETE /providers/{id}. A missing id is a 404,
// not a silent success: the page must be able to say the row is already gone.
func (m *Module) handleProviderDelete(w http.ResponseWriter, r *http.Request) {
	store := m.store()
	if store == nil {
		m.writeUnavailable(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusNotFound, "provider_not_found", "provider id is required")
		return
	}
	list, err := store.List(r.Context())
	if err != nil {
		m.log().Warn("ai providers: list before delete failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "provider_list_failed",
			"could not read the model configuration")
		return
	}
	known := false
	for _, p := range list {
		if p.ID == id {
			known = true
			break
		}
	}
	if !known {
		writeJSONError(w, http.StatusNotFound, "provider_not_found", "no provider with that id")
		return
	}
	if err := store.Delete(r.Context(), id); err != nil {
		m.log().Warn("ai providers: delete failed", "provider_id", id, "err", err)
		writeJSONError(w, http.StatusInternalServerError, "provider_delete_failed",
			"could not delete the model configuration")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// providerTestInput is POST /providers/test. Exactly one form is used: an
// existing id, or a temporary kind+base_url+model+key that is never stored.
type providerTestInput struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Key     string `json:"key"`
}

// providerTestResult is always HTTP 200: a failed probe is a fact the form
// shows in place, not a broken request.
type providerTestResult struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Code      string `json:"code,omitempty"`
	Msg       string `json:"msg,omitempty"`
}

// probeTarget is the endpoint one connection test talks to.
type probeTarget struct {
	BaseURL string
	Model   string
	Key     string
}

// handleProviderTest sends one minimal turn and reports reachability. It never
// writes ai_providers, never audits the key, and never echoes it.
func (m *Module) handleProviderTest(w http.ResponseWriter, r *http.Request) {
	store := m.store()
	if store == nil {
		m.writeUnavailable(w)
		return
	}
	var in providerTestInput
	if !decodeJSON(w, r, &in) {
		return
	}
	target, code, msg := m.probeTarget(r.Context(), store, in)
	if code != "" {
		writeJSON(w, http.StatusOK, providerTestResult{OK: false, Code: code, Msg: msg})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	started := time.Now()
	_, err := m.client().Stream(ctx, client.Request{
		BaseURL: target.BaseURL, Model: target.Model, APIKey: target.Key,
		Messages: []client.Message{{Role: "user", Content: "ping"}},
	}, client.Callbacks{})
	if err != nil {
		res := testFailure(err)
		m.log().Warn("ai provider test failed", "code", res.Code, "msg", res.Msg)
		writeJSON(w, http.StatusOK, res)
		return
	}
	writeJSON(w, http.StatusOK, providerTestResult{OK: true,
		LatencyMS: time.Since(started).Milliseconds()})
}

// probeTarget resolves the config to test. The id form reads the saved secret;
// the temporary form uses the key from the body and stores nothing.
func (m *Module) probeTarget(ctx context.Context, store ProviderStore, in providerTestInput) (probeTarget, string, string) {
	if id := strings.TrimSpace(in.ID); id != "" {
		list, err := store.List(ctx)
		if err != nil {
			return probeTarget{}, "provider_list_failed", "could not read the model configuration"
		}
		for _, p := range list {
			if p.ID != id {
				continue
			}
			normalized, err := endpoint.NormalizeBaseURL(p.BaseURL)
			if err != nil {
				return probeTarget{}, "provider_base_url_invalid", "该行地址不合规，只能停用或删除后重新添加"
			}
			if !provider.KindSupported(p.Kind) {
				return probeTarget{}, "provider_kind_unsupported", "anthropic 只能停用或删除"
			}
			key, err := store.Secret(ctx, id)
			if err != nil {
				return probeTarget{}, "provider_key_unreadable", "the saved key could not be read"
			}
			return probeTarget{BaseURL: normalized, Model: p.Model, Key: key}, "", ""
		}
		return probeTarget{}, "provider_not_found", "no provider with that id"
	}
	base := strings.TrimSpace(in.BaseURL)
	model := strings.TrimSpace(in.Model)
	if !provider.KindSupported(in.Kind) {
		return probeTarget{}, "provider_kind_unsupported", "anthropic 只能停用或删除"
	}
	normalized, err := endpoint.NormalizeBaseURL(base)
	if err != nil {
		return probeTarget{}, "provider_base_url_invalid", "base_url 只填到 /v1，不要带 /chat/completions"
	}
	if model == "" {
		return probeTarget{}, "invalid_provider", "model is required"
	}
	return probeTarget{BaseURL: normalized, Model: model, Key: in.Key}, "", ""
}

// testFailure maps a probe error to the same codes the chat endpoint uses. The
// message has already been reduced to a status phrase by client.classifyStatus;
// this function never reads the response body and never formats the key.
func testFailure(err error) providerTestResult {
	var ce *client.Error
	if errors.As(err, &ce) {
		return providerTestResult{OK: false, Code: ce.Code, Msg: ce.Msg}
	}
	return providerTestResult{OK: false, Code: "provider_bad_response",
		Msg: "the model endpoint did not answer like an OpenAI-compatible API"}
}

func (m *Module) writeUnavailable(w http.ResponseWriter) {
	writeJSONError(w, http.StatusServiceUnavailable, "ai_unavailable",
		"the assistant is not wired on this panel")
}

// decodeJSON reads a JSON body inside the chat body budget and answers 422 on
// garbage, matching /chat's contract.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(dst); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "body is not valid JSON: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
