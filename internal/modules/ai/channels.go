package ai

// Channel + model configuration. One channel owns an endpoint and a key; the
// models behind it are rows under that channel. This replaces "one row per
// kind+base_url+model" as the write path; the old /providers routes stay for
// the compatibility adapter in providers.go.
//
//   GET    /channels              channels with their models + active id
//   PUT    /channels              create or update one channel
//   DELETE /channels/{id}         remove a channel and its models
//   POST   /channels/models       list the upstream models (saved or draft)
//   PUT    /channels/{id}/models  add several models at once
//   PUT    /models/{id}           per-model knobs / display name / enabled
//   DELETE /models/{id}           remove one model

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/provider"
)

// ChannelStore is the slice of provider.Service these routes need. Deps.Channels
// injects a fake in tests; production leaves it nil and uses Providers.
type ChannelStore interface {
	Channels(ctx context.Context) ([]provider.Channel, error)
	SaveChannel(ctx context.Context, in provider.ChannelSave) (provider.Channel, error)
	DeleteChannel(ctx context.Context, id string) error
	AddModels(ctx context.Context, channelID string, in []provider.ModelSave) (provider.Channel, error)
	UpdateModel(ctx context.Context, in provider.ModelSave) (provider.Model, error)
	FetchModels(ctx context.Context, channelID string) ([]string, error)
	FetchDraftModels(ctx context.Context, kind, baseURL, key string) ([]string, error)
	Delete(ctx context.Context, modelID string) error
	Secret(ctx context.Context, modelID string) (string, error)
}

func (m *Module) channelStore() (ChannelStore, bool) {
	if m.deps.Channels != nil {
		return m.deps.Channels, true
	}
	if m.deps.Providers == nil {
		return nil, false
	}
	return m.deps.Providers, true
}

type channelInput struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Key     string `json:"key"`
}

type channelModelInput struct {
	Model       string `json:"model"`
	DisplayName string `json:"display_name"`
}

type modelsInput struct {
	Models []channelModelInput `json:"models"`
}

type modelUpdateInput struct {
	DisplayName     *string `json:"display_name"`
	Enabled         *bool   `json:"enabled"`
	Thinking        *string `json:"thinking"`
	ReasoningEffort *string `json:"reasoning_effort"`
	ContextTokens   *int64  `json:"context_tokens"`
	MaxOutputTokens *int64  `json:"max_output_tokens"`
}

type channelFetchInput struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Key     string `json:"key"`
}

func (m *Module) handleChannelsList(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	channels, err := store.Channels(r.Context())
	if err != nil {
		m.log().Warn("ai channels: list failed", "err", err)
		writeJSONError(w, http.StatusInternalServerError, "channel_list_failed",
			"could not read the model configuration")
		return
	}
	if channels == nil {
		channels = []provider.Channel{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"channels":        channels,
		"active_model_id": activeModelID(channels),
	})
}

func activeModelID(channels []provider.Channel) string {
	for _, channel := range channels {
		for _, model := range channel.Models {
			if model.Enabled {
				return model.ID
			}
		}
	}
	return ""
}

func (m *Module) handleChannelSave(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	var in channelInput
	if !decodeJSON(w, r, &in) {
		return
	}
	channel, err := store.SaveChannel(r.Context(), provider.ChannelSave{
		ID: strings.TrimSpace(in.ID), Name: in.Name, Kind: in.Kind,
		BaseURL: in.BaseURL, Key: in.Key,
	})
	if err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": channel})
}

func (m *Module) handleChannelDelete(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusNotFound, "channel_not_found", "channel id is required")
		return
	}
	if err := store.DeleteChannel(r.Context(), id); err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleChannelModelFetch answers POST /channels/models. The saved form reads
// the stored key by id; the draft form uses the key from the body so the "add
// provider" dialog can test before saving. Neither form stores anything.
func (m *Module) handleChannelModelFetch(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	var in channelFetchInput
	if !decodeJSON(w, r, &in) {
		return
	}
	var models []string
	var err error
	if id := strings.TrimSpace(in.ID); id != "" {
		models, err = store.FetchModels(r.Context(), id)
	} else {
		models, err = store.FetchDraftModels(r.Context(), in.Kind, in.BaseURL, in.Key)
	}
	if err != nil {
		writeChannelError(w, err)
		return
	}
	if models == nil {
		models = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (m *Module) handleChannelModelsAdd(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	channelID := strings.TrimSpace(r.PathValue("id"))
	var in modelsInput
	if !decodeJSON(w, r, &in) {
		return
	}
	models := make([]provider.ModelSave, 0, len(in.Models))
	for _, item := range in.Models {
		name := strings.TrimSpace(item.Model)
		if name == "" {
			continue
		}
		display := strings.TrimSpace(item.DisplayName)
		models = append(models, provider.ModelSave{
			ChannelID: channelID, Model: name, DisplayName: &display,
		})
	}
	channel, err := store.AddModels(r.Context(), channelID, models)
	if err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": channel})
}

func (m *Module) handleModelUpdate(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var in modelUpdateInput
	if !decodeJSON(w, r, &in) {
		return
	}
	settings := (*provider.SettingsPatch)(nil)
	if in.Thinking != nil || in.ReasoningEffort != nil ||
		in.ContextTokens != nil || in.MaxOutputTokens != nil {
		settings = &provider.SettingsPatch{
			Thinking: in.Thinking, ReasoningEffort: in.ReasoningEffort,
			ContextTokens: in.ContextTokens, MaxOutputTokens: in.MaxOutputTokens,
		}
	}
	model, err := store.UpdateModel(r.Context(), provider.ModelSave{
		ID: id, DisplayName: in.DisplayName, Enabled: in.Enabled, Settings: settings,
	})
	if err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model": model})
}

func (m *Module) handleModelDelete(w http.ResponseWriter, r *http.Request) {
	store, ok := m.channelStore()
	if !ok {
		m.writeUnavailable(w)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusNotFound, "model_not_found", "model id is required")
		return
	}
	if err := store.Delete(r.Context(), id); err != nil {
		writeChannelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeChannelError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, provider.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, provider.ErrChannelConflict):
		writeJSONError(w, http.StatusConflict, "channel_exists", "该地址已经有一个同名渠道")
	case errors.Is(err, provider.ErrKindUnsupported):
		writeJSONError(w, http.StatusBadRequest, "provider_kind_unsupported",
			"anthropic 只能停用或删除")
	case errors.Is(err, endpoint.ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, "provider_base_url_invalid", err.Error())
	case errors.Is(err, provider.ErrFetchFailed):
		writeJSONError(w, http.StatusBadGateway, "models_fetch_failed", err.Error())
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid_channel", err.Error())
	}
}
