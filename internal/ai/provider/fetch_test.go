package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestFetchModelsOpenAIShape: the standard {"data":[{"id":...}]} listing, with
// duplicates and unsorted names, comes back sorted and unique.
func TestFetchModelsOpenAIShape(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"gpt-4o"}]}`))
	}))
	defer server.Close()

	models, err := FetchModels(context.Background(), KindOpenAI, server.URL+"/v1", "sk-test-1234")
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	want := []string{"gpt-4o", "gpt-4o-mini"}
	if len(models) != len(want) || models[0] != want[0] || models[1] != want[1] {
		t.Fatalf("models = %v, want %v", models, want)
	}
	if gotAuth != "Bearer sk-test-1234" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
}

// TestFetchModelsOllamaFallback: an old Ollama without /v1/models still offers
// its native /api/tags list.
func TestFetchModelsOllamaFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			http.NotFound(w, r)
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5:latest"},{"name":"llama3"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	models, err := FetchModels(context.Background(), KindOllama, server.URL+"/v1", "")
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if len(models) != 2 || models[0] != "llama3" || models[1] != "qwen2.5:latest" {
		t.Fatalf("models = %v", models)
	}
}

// TestFetchModelsErrorKeepsTheKeyOutOfTheMessage: the upstream status is the
// only fact copied out; a body that echoes the request must not reach the page.
func TestFetchModelsErrorKeepsTheKeyOutOfTheMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key sk-secret-9999"}`))
	}))
	defer server.Close()

	_, err := FetchModels(context.Background(), KindOpenAI, server.URL+"/v1", "sk-secret-9999")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "sk-secret-9999") {
		t.Fatalf("error leaked the key: %v", err)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("error = %v, want the status code", err)
	}
}

// TestFetchModelsSavedChannelUsesTheChannelKey: the saved form reads the key
// from ai_channels, which is what lets the editor test without re-entering it.
func TestFetchModelsSavedChannelUsesTheChannelKey(t *testing.T) {
	h := newHarness(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-saved-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer server.Close()

	channel, err := h.svc.SaveChannel(context.Background(), ChannelSave{
		Name: "test", Kind: KindOpenAI, BaseURL: server.URL + "/v1", Key: "sk-saved-key",
	})
	if err != nil {
		t.Fatalf("SaveChannel: %v", err)
	}
	models, err := h.svc.FetchModels(context.Background(), channel.ID)
	if err != nil {
		t.Fatalf("FetchModels: %v", err)
	}
	if len(models) != 1 || models[0] != "m1" {
		t.Fatalf("models = %v", models)
	}
}
