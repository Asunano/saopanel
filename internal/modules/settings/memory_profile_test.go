package settings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"saopanel/internal/config"
)

func TestPanelSettingsMemoryProfilePutAndOmit(t *testing.T) {
	h, path := settingsHarness(t)
	body := validPanelBody()
	body.MemoryProfile = "tiny"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(mustJSON(t, body)), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tiny = %d (%s)", rec.Code, rec.Body.String())
	}
	var got panelSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.MemoryProfile != "tiny" {
		t.Fatalf("response memory_profile = %q, want tiny", got.MemoryProfile)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MemoryProfile != "tiny" || !cfg.TinyMemoryProfile() {
		t.Fatalf("saved memory_profile = %q", cfg.MemoryProfile)
	}

	// An old client omits memory_profile: the existing tiny setting must stay.
	oldBody := validPanelBody()
	oldBody.MemoryProfile = ""
	raw := mustJSON(t, oldBody)
	if strings.Contains(string(raw), "memory_profile") {
		t.Fatalf("old-client body unexpectedly includes memory_profile: %s", raw)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(raw), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT without memory_profile = %d (%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.MemoryProfile != "tiny" {
		t.Fatalf("omitted memory_profile reset to %q, want tiny", got.MemoryProfile)
	}
	cfg, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MemoryProfile != "tiny" {
		t.Fatalf("file memory_profile = %q after omitted PUT, want tiny", cfg.MemoryProfile)
	}
}

func TestPanelSettingsInvalidMemoryProfileRejected(t *testing.T) {
	h, path := settingsHarness(t)
	body := validPanelBody()
	body.MemoryProfile = "huge"
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(mustJSON(t, body)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid memory_profile = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("rejected memory_profile modified the config")
	}
}
