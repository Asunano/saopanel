package ai

// Channel/model routes against a fake store: the wire contract (snake_case,
// masked keys, 400/404/502 mapping) without a database or a master key.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/provider"
)

type fakeChannelStore struct {
	channels    []provider.Channel
	saved       []provider.ChannelSave
	added       [][]provider.ModelSave
	addedTo     string
	updated     []provider.ModelSave
	deleted     []string
	deletedChan []string
	fetched     []string
	fetchErr    error
	err         error
}

func (f *fakeChannelStore) Channels(context.Context) ([]provider.Channel, error) {
	return f.channels, f.err
}

func (f *fakeChannelStore) SaveChannel(_ context.Context, in provider.ChannelSave) (provider.Channel, error) {
	if f.err != nil {
		return provider.Channel{}, f.err
	}
	f.saved = append(f.saved, in)
	return provider.Channel{ID: "aich_1", Name: in.Name, Kind: in.Kind,
		BaseURL: in.BaseURL, Masked: "sk-****9999", KeyLast4: "9999",
		BaseURLValid: true, Models: []provider.Model{}}, nil
}

func (f *fakeChannelStore) DeleteChannel(_ context.Context, id string) error {
	f.deletedChan = append(f.deletedChan, id)
	return f.err
}

func (f *fakeChannelStore) AddModels(_ context.Context, id string, in []provider.ModelSave) (provider.Channel, error) {
	if f.err != nil {
		return provider.Channel{}, f.err
	}
	f.addedTo = id
	f.added = append(f.added, in)
	return provider.Channel{ID: id, Models: []provider.Model{}}, nil
}

func (f *fakeChannelStore) UpdateModel(_ context.Context, in provider.ModelSave) (provider.Model, error) {
	if f.err != nil {
		return provider.Model{}, f.err
	}
	f.updated = append(f.updated, in)
	return provider.Model{ID: in.ID, Model: "m", Enabled: in.Enabled != nil && *in.Enabled}, nil
}

func (f *fakeChannelStore) FetchModels(context.Context, string) ([]string, error) {
	return f.fetched, f.fetchErr
}

func (f *fakeChannelStore) FetchDraftModels(_ context.Context, kind, baseURL, key string) ([]string, error) {
	if _, err := endpoint.NormalizeBaseURL(baseURL); err != nil {
		return nil, err
	}
	return f.fetched, f.fetchErr
}

func (f *fakeChannelStore) Delete(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return f.err
}

func (f *fakeChannelStore) Secret(context.Context, string) (string, error) { return "", nil }

func channelServer(t *testing.T, store ChannelStore) string {
	t.Helper()
	return newServerFor(t, New(Deps{Channels: store})).URL
}

func TestChannelsListCarriesActiveModel(t *testing.T) {
	store := &fakeChannelStore{channels: []provider.Channel{{
		ID: "aich_1", Name: "gw", Kind: "openai", BaseURL: "https://api.example.com/v1",
		Masked: "sk-****1234", KeyLast4: "1234", BaseURLValid: true,
		Models: []provider.Model{{ID: "aim_1", Model: "a", Enabled: false},
			{ID: "aim_2", Model: "b", Enabled: true}},
	}}}
	status, body := getJSON(t, channelServer(t, store)+"/channels")
	if status != 200 {
		t.Fatalf("status = %d: %s", status, body)
	}
	var out struct {
		Channels []provider.Channel `json:"channels"`
		Active   string             `json:"active_model_id"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Channels) != 1 || out.Active != "aim_2" {
		t.Fatalf("channels = %+v active = %q", out.Channels, out.Active)
	}
	if strings.Contains(body, "sk-live") {
		t.Fatalf("list body leaked a key: %s", body)
	}
}

func TestChannelPutMapsSnakeCase(t *testing.T) {
	store := &fakeChannelStore{}
	resp, err := httpPut(channelServer(t, store)+"/channels",
		`{"name":"gw","kind":"openai","base_url":"https://api.example.com/v1","key":"sk-abc-9999"}`)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	if resp.status != 200 {
		t.Fatalf("status = %d: %s", resp.status, resp.body)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved = %d", len(store.saved))
	}
	saved := store.saved[0]
	if saved.Name != "gw" || saved.Kind != "openai" ||
		saved.BaseURL != "https://api.example.com/v1" || saved.Key != "sk-abc-9999" {
		t.Fatalf("save = %+v", saved)
	}
	if strings.Contains(resp.body, "sk-abc-9999") {
		t.Fatalf("response echoed the key: %s", resp.body)
	}
}

func TestChannelModelFetchDraftNormalizesURL(t *testing.T) {
	store := &fakeChannelStore{fetched: []string{"a", "b"}}
	status, body := postJSON(t, channelServer(t, store)+"/channels/models",
		`{"kind":"openai","base_url":"https://api.example.com/v1/","key":"sk-x"}`)
	if status != 200 || !strings.Contains(body, `"a"`) {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	status, body = postJSON(t, channelServer(t, store)+"/channels/models",
		`{"kind":"openai","base_url":"https://api.example.com","key":"sk-x"}`)
	if status != 400 || !strings.Contains(body, "provider_base_url_invalid") {
		t.Fatalf("bare host: status = %d, body = %s", status, body)
	}
}

func TestChannelModelsAddSkipsEmptyNames(t *testing.T) {
	store := &fakeChannelStore{}
	resp, err := httpPut(channelServer(t, store)+"/channels/aich_1/models",
		`{"models":[{"model":"a"},{"model":"  "},{"model":"b","display_name":"B"}]}`)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	if resp.status != 200 || store.addedTo != "aich_1" {
		t.Fatalf("status = %d, addedTo = %q, body = %s", resp.status, store.addedTo, resp.body)
	}
	if len(store.added) != 1 || len(store.added[0]) != 2 {
		t.Fatalf("added = %+v", store.added)
	}
	if store.added[0][1].DisplayName == nil || *store.added[0][1].DisplayName != "B" {
		t.Fatalf("display name lost: %+v", store.added[0][1])
	}
}

func TestModelUpdateMapsSettingsAndEnable(t *testing.T) {
	store := &fakeChannelStore{}
	resp, err := httpPut(channelServer(t, store)+"/models/aim_1",
		`{"display_name":"Nice","enabled":true,"thinking":"off","reasoning_effort":"high",`+
			`"context_tokens":32000,"max_output_tokens":4096}`)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	if resp.status != 200 || len(store.updated) != 1 {
		t.Fatalf("status = %d, updated = %+v, body = %s", resp.status, store.updated, resp.body)
	}
	got := store.updated[0]
	if got.ID != "aim_1" || got.Enabled == nil || !*got.Enabled ||
		got.DisplayName == nil || *got.DisplayName != "Nice" {
		t.Fatalf("update = %+v", got)
	}
	if got.Settings == nil || got.Settings.Thinking == nil || *got.Settings.Thinking != "off" ||
		got.Settings.ContextTokens == nil || *got.Settings.ContextTokens != 32000 {
		t.Fatalf("settings = %+v", got.Settings)
	}
}

func TestChannelNotFoundMapsTo404(t *testing.T) {
	store := &fakeChannelStore{err: provider.ErrNotFound}
	resp, err := httpDelete(channelServer(t, store) + "/models/aim_missing")
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	if resp.status != 404 || !strings.Contains(resp.body, "not_found") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
}

func TestChannelFetchFailureMapsTo502(t *testing.T) {
	store := &fakeChannelStore{fetchErr: errors.Join(provider.ErrFetchFailed, errors.New("上游返回 HTTP 500"))}
	status, body := postJSON(t, channelServer(t, store)+"/channels/models", `{"id":"aich_1"}`)
	if status != http.StatusBadGateway || !strings.Contains(body, "models_fetch_failed") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

func TestChannelsUnwiredIs503(t *testing.T) {
	status, body := getJSON(t, newServerFor(t, New(Deps{})).URL+"/channels")
	if status != 503 || !strings.Contains(body, "ai_unavailable") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}

func postJSON(t *testing.T, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	return resp.status, resp.body
}
