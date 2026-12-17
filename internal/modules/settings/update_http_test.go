package settings

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/config"
	"saopanel/internal/update"
)

func updateHarness(t *testing.T) (http.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.yaml")
	if err := os.WriteFile(path, []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	network, err := config.NewNetworkPolicy(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := update.New(update.Options{
		CurrentVersion: "0.1.0",
		Arch:           "amd64",
		Settings: update.Settings{
			Enabled: false, Channel: "stable", URL: "", PubKey: "", IntervalHours: 24,
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	m := New(Deps{
		ConfigPath: path,
		Network:    network,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Update:     svc,
	})
	return m.HTTP(), path
}

func TestUpdateGetRequiresAdmin(t *testing.T) {
	h, _ := updateHarness(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/update", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d (%s)", rec.Code, rec.Body.String())
	}
	var got update.Status
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Current != "0.1.0" || got.Channel != "stable" || got.Arch != "amd64" {
		t.Fatalf("status = %+v", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/update", "", false))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin GET = %d", rec.Code)
	}
}

func TestUpdatePutIsStrictAndPersists(t *testing.T) {
	h, path := updateHarness(t)
	body := `{"enabled":true,"auto_install":false,"channel":"beta","url":"https://github.com/Asunano/saopanel/releases/latest/download/versions.json","pubkey":""}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/update", body, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ResolvedUpdate()
	if !got.Enabled || got.Channel != "beta" || got.IntervalHours != 24 {
		t.Fatalf("saved = %+v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# keep this comment") {
		t.Fatal("comment was not preserved")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/update",
		`{"enabled":true,"channel":"beta","url":"https://x/versions.json","pubkey":"","surprise":1}`, true))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/update",
		`{"enabled":true,"channel":"nightly","url":"https://x/versions.json","pubkey":""}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad channel = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/update",
		`{"enabled":true,"channel":"stable"}`, true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing fields = %d", rec.Code)
	}
}

func TestUpdateCheckManualIgnoresAutoDisabled(t *testing.T) {
	h, _ := updateHarness(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPost, "/update/check", "", true))
	if rec.Code != http.StatusConflict {
		t.Fatalf("disabled check = %d (%s)", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	errObj, _ := got["error"].(map[string]any)
	if errObj["code"] != "update_url_empty" {
		t.Fatalf("manual check while auto disabled = %#v, want update_url_empty", got)
	}
}

func TestUpdateEndpointsUnavailableWithoutService(t *testing.T) {
	m := New(Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	rec := httptest.NewRecorder()
	m.HTTP().ServeHTTP(rec, request(http.MethodGet, "/update", "", true))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET without service = %d", rec.Code)
	}
}
