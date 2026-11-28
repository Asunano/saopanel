package ai

// The connection-test endpoints, kept in their own file so the settings
// contracts and the probe contracts each stay inside the file budget.

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/ai/provider"
)

func httpPost(url, body string) (httpResult, error) {
	return httpJSON(http.MethodPost, url, body)
}

func httpJSON(method, url, body string) (httpResult, error) {
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		return httpResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	return do(req)
}

// fakeProbeServer answers like a minimal OpenAI-compatible stream.
func fakeProbeServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "unauthorized")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"pong"},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProviderTestUsesSavedSecretWithoutEcho(t *testing.T) {
	model := fakeProbeServer(t, http.StatusOK)
	store := &fakeProviderStore{
		list: []provider.Provider{{ID: "aip_1", Kind: "openai", BaseURL: model.URL + "/v1",
			Model: "tiny", KeyLast4: "4444", Masked: "sk-****4444", Enabled: true}},
		secret: "sk-secret-value",
	}
	resp, err := httpPost(providerServer(t, store)+"/providers/test", `{"id":"aip_1"}`)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 200 || !strings.Contains(resp.body, `"ok":true`) {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if strings.Contains(resp.body, "sk-secret-value") {
		t.Fatalf("the probe echoed the key: %s", resp.body)
	}
	if len(store.secretSeen) != 1 || store.secretSeen[0] != "aip_1" {
		t.Fatalf("secret calls = %+v", store.secretSeen)
	}
	if len(store.saved) != 0 {
		t.Fatalf("a probe wrote a provider: %+v", store.saved)
	}
}

func TestProviderTestBareHostIsInvalidWithoutReadingSecret(t *testing.T) {
	model := fakeProbeServer(t, http.StatusOK)
	store := &fakeProviderStore{
		list: []provider.Provider{{ID: "aip_bare", Kind: "openai", BaseURL: model.URL,
			Model: "tiny", KeyLast4: "4444", Masked: "sk-****4444", Enabled: true}},
		secret: "sk-secret-value",
	}
	resp, err := httpPost(providerServer(t, store)+"/providers/test", `{"id":"aip_bare"}`)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 200 || !strings.Contains(resp.body, "provider_base_url_invalid") ||
		!strings.Contains(resp.body, `"ok":false`) {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if len(store.secretSeen) != 0 {
		t.Fatalf("a bare host read the secret: %+v", store.secretSeen)
	}
}

func TestProviderTestTemporaryConfigStoresNothing(t *testing.T) {
	model := fakeProbeServer(t, http.StatusOK)
	store := &fakeProviderStore{}
	payload := `{"kind":"openai","base_url":"` + model.URL + `/v1","model":"tiny","key":"sk-temp-value"}`
	resp, err := httpPost(providerServer(t, store)+"/providers/test", payload)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 200 || !strings.Contains(resp.body, `"ok":true`) {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if strings.Contains(resp.body, "sk-temp-value") || len(store.saved) != 0 || len(store.secretSeen) != 0 {
		t.Fatalf("a temporary probe leaked or stored: %s", resp.body)
	}
}

func TestProviderTestFailureIs200WithCode(t *testing.T) {
	model := fakeProbeServer(t, http.StatusUnauthorized)
	store := &fakeProviderStore{}
	payload := `{"kind":"openai","base_url":"` + model.URL + `/v1","model":"tiny","key":"sk-bad-value"}`
	resp, err := httpPost(providerServer(t, store)+"/providers/test", payload)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 200 || !strings.Contains(resp.body, `"ok":false`) ||
		!strings.Contains(resp.body, "provider_unauthorized") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if strings.Contains(resp.body, "sk-bad-value") {
		t.Fatalf("the failure echoed the key: %s", resp.body)
	}
}

func TestProviderTestUnknownIDIsReported(t *testing.T) {
	store := &fakeProviderStore{}
	resp, err := httpPost(providerServer(t, store)+"/providers/test", `{"id":"aip_missing"}`)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 200 || !strings.Contains(resp.body, "provider_not_found") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if len(store.secretSeen) != 0 {
		t.Fatalf("secret was read for a missing id: %+v", store.secretSeen)
	}
}

func TestProviderTestUnwiredIs503(t *testing.T) {
	resp, err := httpPost(newServerFor(t, New(Deps{})).URL+"/providers/test", `{"kind":"openai"}`)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 503 || !strings.Contains(resp.body, "ai_unavailable") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
}

func TestProviderTestEchoedAuthorizationStaysOutOfResponseAndLog(t *testing.T) {
	const key = "sk-echo-SECRET-9999"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"bad token `+r.Header.Get("Authorization")+`"}}`)
	}))
	t.Cleanup(upstream.Close)

	logs := &bytes.Buffer{}
	m := New(Deps{Store: &fakeProviderStore{},
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	srv := newServerFor(t, m)
	payload := `{"kind":"openai","base_url":"` + upstream.URL + `/v1","model":"tiny","key":"` + key + `"}`
	resp, err := httpPost(srv.URL+"/providers/test", payload)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.status != 200 || !strings.Contains(resp.body, "provider_unauthorized") {
		t.Fatalf("status = %d, body = %s", resp.status, resp.body)
	}
	if strings.Contains(resp.body, key) || strings.Contains(resp.body, "sk-echo") {
		t.Fatalf("the test response echoed the key: %s", resp.body)
	}
	if strings.Contains(logs.String(), key) || strings.Contains(logs.String(), "sk-echo") {
		t.Fatalf("the test log echoed the key: %s", logs.String())
	}
}

func TestProvidersUnavailableIs503(t *testing.T) {
	status, body := getJSON(t, newServerFor(t, New(Deps{})).URL+"/providers")
	if status != 503 || !strings.Contains(body, "ai_unavailable") {
		t.Fatalf("status = %d, body = %s", status, body)
	}
}
