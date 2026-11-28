package ai

// The settings endpoints, against a fake store: no database, no master key.
// What matters here is the wire contract — masked output, snake_case input,
// 404 on an unknown delete, 503 when the module is not wired.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/endpoint"
	"saopanel/internal/ai/provider"
	"saopanel/internal/ai/providerpolicy"
)

type fakeProviderStore struct {
	list       []provider.Provider
	saved      []provider.Save
	deleted    []string
	listErr    error
	saveErr    error
	secret     string
	secretErr  error
	secretSeen []string
}

func (f *fakeProviderStore) List(context.Context) ([]provider.Provider, error) {
	return f.list, f.listErr
}

func (f *fakeProviderStore) Save(_ context.Context, in provider.Save) (provider.Provider, error) {
	if f.saveErr != nil {
		return provider.Provider{}, f.saveErr
	}
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Model = strings.TrimSpace(in.Model)
	enabled := in.Enabled == nil || *in.Enabled
	rows := make([]providerpolicy.Row, 0, len(f.list))
	for _, p := range f.list {
		rows = append(rows, providerpolicy.Row{ID: p.ID, Kind: p.Kind,
			BaseURL: p.BaseURL, Model: p.Model, Enabled: p.Enabled})
	}
	idx, found := providerpolicy.Match(rows, in.Kind, in.BaseURL, in.Model)
	if found {
		row := rows[idx]
		if !provider.KindSupported(row.Kind) && (enabled || in.Key != "") {
			return provider.Provider{}, provider.ErrKindUnsupported
		}
		if err := providerpolicy.CheckExisting(row, enabled, in.Key != ""); err != nil {
			return provider.Provider{}, err
		}
	} else {
		if !provider.KindSupported(in.Kind) {
			return provider.Provider{}, provider.ErrKindUnsupported
		}
		normalized, err := endpoint.NormalizeBaseURL(in.BaseURL)
		if err != nil {
			return provider.Provider{}, err
		}
		in.BaseURL = normalized
	}
	f.saved = append(f.saved, in)
	return provider.Provider{
		ID: "aip_1", Kind: in.Kind, BaseURL: in.BaseURL, Model: in.Model,
		KeyLast4: "9999", Masked: "sk-****9999", Enabled: enabled,
		BaseURLValid: providerpolicy.Valid(in.BaseURL),
	}, nil
}

func (f *fakeProviderStore) Delete(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeProviderStore) Secret(_ context.Context, id string) (string, error) {
	f.secretSeen = append(f.secretSeen, id)
	return f.secret, f.secretErr
}

func providerServer(t *testing.T, store ProviderStore) string {
	t.Helper()
	srv := newServerFor(t, New(Deps{Store: store}))
	return srv.URL
}

func getJSON(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := httpGet(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return resp.status, resp.body
}

type httpResult struct {
	status int
	body   string
}

func do(req *http.Request) (httpResult, error) {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return httpResult{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return httpResult{}, err
	}
	return httpResult{status: resp.StatusCode, body: string(raw)}, nil
}

func httpGet(url string) (httpResult, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return httpResult{}, err
	}
	return do(req)
}

func httpPut(url, body string) (httpResult, error) {
	req, err := http.NewRequest(http.MethodPut, url, strings.NewReader(body))
	if err != nil {
		return httpResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	return do(req)
}

func httpDelete(url string) (httpResult, error) {
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		return httpResult{}, err
	}
	return do(req)
}

func TestProvidersListReturnsOnlyMaskedKeys(t *testing.T) {
	store := &fakeProviderStore{list: []provider.Provider{{
		ID: "aip_1", Kind: "openai", BaseURL: "https://api.example.com/v1",
		Model: "gpt-4o", KeyLast4: "1234", Masked: "sk-****1234", Enabled: true,
	}}}
	status, body := getJSON(t, providerServer(t, store)+"/providers")
	if status != 200 {
		t.Fatalf("status = %d: %s", status, body)
	}
	var out struct {
		Providers []provider.Provider `json:"providers"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Providers) != 1 || out.Providers[0].Masked != "sk-****1234" {
		t.Fatalf("providers = %+v", out.Providers)
	}
	if strings.Contains(body, "sk-live") || !strings.Contains(body, "key_last4") {
		t.Fatalf("list body violates the mask contract: %s", body)
	}
}

func TestProviderPutMapsSnakeCaseFields(t *testing.T) {
	store := &fakeProviderStore{}
	payload := `{"id":"aip_9","kind":"openai","base_url":"https://api.example.com/v1",` +
		`"model":"gpt-4o","key":"sk-ant-secret-9999","enabled":false}`
	resp, err := httpPut(providerServer(t, store)+"/providers", payload)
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
	if saved.ID != "aip_9" || saved.Kind != "openai" ||
		saved.BaseURL != "https://api.example.com/v1" || saved.Model != "gpt-4o" ||
		saved.Key != "sk-ant-secret-9999" || saved.Enabled == nil || *saved.Enabled {
		t.Fatalf("save = %+v", saved)
	}
	if strings.Contains(resp.body, "sk-ant-secret-9999") {
		t.Fatalf("the response echoed the plaintext key: %s", resp.body)
	}
}

func TestProviderPutValidationIs400(t *testing.T) {
	store := &fakeProviderStore{saveErr: errors.New("provider: model is required")}
	resp, err := httpPut(providerServer(t, store)+"/providers",
		`{"kind":"openai","base_url":"https://api.example.com/v1","model":"m"}`)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	if resp.status != 400 || !strings.Contains(resp.body, "invalid_provider") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if !strings.Contains(resp.body, "model is required") {
		t.Fatalf("the provider error text was swallowed: %s", resp.body)
	}
}

func TestProviderPutEndpointRules(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		list    []provider.Provider
		want    int
		code    string
	}{
		{"bare host", `{"id":"aip_new","kind":"openai","base_url":"https://api.openai.com","model":"gpt-4o","key":"sk-x"}`, nil, 400, "provider_base_url_invalid"},
		{"v1beta", `{"kind":"openai","base_url":"https://api.openai.com/v1beta","model":"gpt-4o"}`, nil, 400, "provider_base_url_invalid"},
		{"v2", `{"kind":"openai","base_url":"https://api.openai.com/v2","model":"gpt-4o"}`, nil, 400, "provider_base_url_invalid"},
		{"completions", `{"kind":"openai","base_url":"https://api.openai.com/v1/chat/completions","model":"gpt-4o"}`, nil, 400, "provider_base_url_invalid"},
		{"query", `{"kind":"openai","base_url":"https://api.openai.com/v1?key=x","model":"gpt-4o"}`, nil, 400, "provider_base_url_invalid"},
		{"fragment", `{"kind":"openai","base_url":"https://api.openai.com/v1#x","model":"gpt-4o"}`, nil, 400, "provider_base_url_invalid"},
		{"v1", `{"kind":"openai","base_url":"https://api.openai.com/v1","model":"gpt-4o"}`, nil, 200, ""},
		{"v1 slash", `{"kind":"openai","base_url":"https://api.openai.com/v1/","model":"gpt-4o"}`, nil, 200, ""},
		{"proxy v1", `{"kind":"ollama","base_url":"http://127.0.0.1:11434/api/v1","model":"llama3"}`, nil, 200, ""},
		{"new anthropic", `{"kind":"anthropic","base_url":"https://api.anthropic.com/v1","model":"claude","enabled":false}`, nil, 400, "provider_kind_unsupported"},
		{"enable old anthropic", `{"id":"aip_old","kind":"anthropic","base_url":"https://api.anthropic.com","model":"claude","enabled":true}`,
			[]provider.Provider{{ID: "aip_old", Kind: "anthropic", BaseURL: "https://api.anthropic.com", Model: "claude", Enabled: true}},
			400, "provider_kind_unsupported"},
		{"disable old anthropic", `{"id":"aip_old","kind":"anthropic","base_url":"https://api.anthropic.com","model":"claude","enabled":false}`,
			[]provider.Provider{{ID: "aip_old", Kind: "anthropic", BaseURL: "https://api.anthropic.com", Model: "claude", Enabled: true}},
			200, ""},
		{"enable old bare openai", `{"id":"aip_legacy","kind":"openai","base_url":"https://api.openai.com","model":"gpt-4o","enabled":true}`,
			[]provider.Provider{{ID: "aip_legacy", Kind: "openai", BaseURL: "https://api.openai.com", Model: "gpt-4o", Enabled: true}},
			400, "provider_base_url_invalid"},
		{"disable old bare openai", `{"id":"aip_legacy","kind":"openai","base_url":"https://api.openai.com","model":"gpt-4o","enabled":false}`,
			[]provider.Provider{{ID: "aip_legacy", Kind: "openai", BaseURL: "https://api.openai.com", Model: "gpt-4o", Enabled: true}},
			200, ""},
		{"close trailing slash without duplicate", `{"kind":"openai","base_url":"https://api.openai.com/v1","model":"gpt-4o","enabled":false}`,
			[]provider.Provider{{ID: "aip_slash", Kind: "openai", BaseURL: "https://api.openai.com/v1/", Model: "gpt-4o", Enabled: true}},
			200, ""},
	}
	for _, tc := range cases {
		store := &fakeProviderStore{list: tc.list}
		resp, err := httpPut(providerServer(t, store)+"/providers", tc.payload)
		if err != nil {
			t.Fatalf("%s: PUT: %v", tc.name, err)
		}
		if resp.status != tc.want {
			t.Fatalf("%s: status = %d, body = %s", tc.name, resp.status, resp.body)
		}
		if tc.code != "" && !strings.Contains(resp.body, tc.code) {
			t.Fatalf("%s: body = %s, want code %s", tc.name, resp.body, tc.code)
		}
		if tc.want == 400 && len(store.saved) != 0 {
			t.Fatalf("%s: a rejected save reached the store: %+v", tc.name, store.saved)
		}
	}
}

func TestProviderDeleteMissingIs404(t *testing.T) {
	store := &fakeProviderStore{list: []provider.Provider{{ID: "aip_1"}}}
	resp, err := httpDelete(providerServer(t, store) + "/providers/aip_missing")
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	if resp.status != 404 || !strings.Contains(resp.body, "provider_not_found") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if len(store.deleted) != 0 {
		t.Fatalf("a missing id was deleted: %+v", store.deleted)
	}

	resp, err = httpDelete(providerServer(t, store) + "/providers/aip_1")
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	if resp.status != 200 || !strings.Contains(store.deleted[0], "aip_1") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
}
