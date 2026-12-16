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
	"saopanel/internal/core/approval"
)

const testConfig = `# keep this comment
data_dir: /srv/saopanel
log_level: info
token: super-secret-node-token
http:
  port: 8080
security:
  allowed_ips: []
  trusted_proxies: []
  require_2fa_on_public: true
panel_tls:
  enabled: false
  listen: ":8443"
  self_signed: true
  cert_file: ""
  key_file: ""
docker:
  enabled: false
  allowed_containers: []
  allow_all_containers: false
`

type validBody struct {
	LogLevel           string                  `json:"log_level"`
	MemoryProfile      string                  `json:"memory_profile,omitempty"`
	HTTPPort           int                     `json:"http_port"`
	AllowedIPs         []string                `json:"allowed_ips"`
	TrustedProxies     []string                `json:"trusted_proxies"`
	RequireTFAOnPublic bool                    `json:"require_2fa_on_public"`
	PanelTLS           config.PanelTLSSettings `json:"panel_tls"`
	Docker             config.DockerSettings   `json:"docker"`
}

func validPanelBody() validBody {
	return validBody{
		LogLevel:           "debug",
		MemoryProfile:      "standard",
		HTTPPort:           18080,
		AllowedIPs:         []string{"203.0.113.0/24"},
		TrustedProxies:     []string{"127.0.0.1/32"},
		RequireTFAOnPublic: true,
		PanelTLS: config.PanelTLSSettings{
			Enabled: false, Listen: ":9443", SelfSigned: true, CertFile: "", KeyFile: "",
		},
		Docker: config.DockerSettings{
			Enabled: true, AllowedContainers: []string{"web-*"}, AllowAllContainers: false,
		},
	}
}

func settingsHarness(t *testing.T) (http.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.yaml")
	if err := os.WriteFile(path, []byte(testConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	network, err := config.NewNetworkPolicy(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := New(Deps{
		ConfigPath: path,
		Network:    network,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return m.HTTP(), path
}

func request(method, path, body string, admin bool) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:4321"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	req.Header.Set("Content-Type", "application/json")
	if admin {
		ctx := approval.WithRole(req.Context(), "admin")
		ctx = approval.WithActor(ctx, "admin-user")
		req = req.WithContext(ctx)
	}
	return req
}

func TestPanelSettingsAdminGet(t *testing.T) {
	h, path := settingsHarness(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/panel", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "super-secret-node-token") || strings.Contains(body, `"token"`) {
		t.Fatalf("GET leaked the node token: %s", body)
	}
	var got struct {
		config.PanelSettingsView
		ConfigPath      string `json:"config_path"`
		CurrentClientIP string `json:"current_client_ip"`
		RestartRequired bool   `json:"restart_required"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ConfigPath != path || got.CurrentClientIP != "198.51.100.7" {
		t.Fatalf("path/client = %q/%q", got.ConfigPath, got.CurrentClientIP)
	}
	if got.RestartRequired || got.HTTPPort != 8080 || got.LogLevel != "info" ||
		got.MemoryProfile != "standard" {
		t.Fatalf("fields = %+v", got)
	}
	if !strings.Contains(body, `"memory_profile":"standard"`) {
		t.Fatalf("GET missing memory_profile: %s", body)
	}
}

func TestPanelSettingsAdminPut(t *testing.T) {
	h, path := settingsHarness(t)
	body, err := json.Marshal(validPanelBody())
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(body), true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	var got panelSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.RestartRequired {
		t.Fatal("PUT must say restart_required")
	}
	if got.HTTPPort != 18080 || got.LogLevel != "debug" || !got.Docker.Enabled {
		t.Fatalf("response = %+v", got)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("saved config: %v", err)
	}
	if cfg.HTTP.Port != 18080 || cfg.LogLevel != "debug" ||
		len(cfg.Security.AllowedIPs) != 1 || cfg.Security.AllowedIPs[0] != "203.0.113.0/24" {
		t.Fatalf("saved config = %+v", cfg)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# keep this comment") {
		t.Fatal("comment was not preserved")
	}
}

func TestPanelSettingsRequiresAdmin(t *testing.T) {
	h, _ := settingsHarness(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/panel", "", false))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin GET = %d, want 403", rec.Code)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	errObj, _ := got["error"].(map[string]any)
	if errObj["code"] != codeAdminRequired {
		t.Fatalf("error = %#v", got)
	}
}

func TestPanelSettingsRejectsUnknownAndInvalid(t *testing.T) {
	h, path := settingsHarness(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	unknown := strings.Replace(string(mustJSON(t, validPanelBody())), `"log_level":"debug"`,
		`"log_level":"debug","surprise":1`, 1)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", unknown, true))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	invalid := validPanelBody()
	invalid.AllowedIPs = []string{"not-an-ip"}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(mustJSON(t, invalid)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid IP = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}

	for name, mutate := range map[string]func(*validBody){
		"log level":      func(v *validBody) { v.LogLevel = "verbose" },
		"memory profile": func(v *validBody) { v.MemoryProfile = "huge" },
		"http port":      func(v *validBody) { v.HTTPPort = 0 },
		"tls pair":       func(v *validBody) { v.PanelTLS.CertFile = "/tmp/only.crt" },
		"tls listen": func(v *validBody) {
			v.PanelTLS.Listen = "8443"
		},
	} {
		body := validPanelBody()
		mutate(&body)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(mustJSON(t, body)), true))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d, want 422 (%s)", name, rec.Code, rec.Body.String())
		}
	}

	missing := map[string]any{"log_level": "debug"}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/panel", string(mustJSON(t, missing)), true))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing fields = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a rejected request modified the config")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
