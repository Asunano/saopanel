package settings

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/config"
	"saopanel/internal/core/mirror"
	"saopanel/internal/update"
)

func writeMirrorConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mirrorModule(path string, svc *update.Service) http.Handler {
	return New(Deps{
		ConfigPath: path,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Update:     svc,
	}).HTTP()
}

func TestMirrorGetDefaultsAndStored(t *testing.T) {
	h := mirrorModule(writeMirrorConfig(t, "# keep\ndata_dir: /srv/saopanel\n"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/mirror", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d (%s)", rec.Code, rec.Body.String())
	}
	var got mirrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "auto" || got.DefaultMode != "auto" {
		t.Fatalf("GET default = %+v", got)
	}
	if len(got.Mirrors) != 2 || got.Mirrors[0] != "https://mirror-axis.drxian.qzz.io/" ||
		got.Mirrors[1] != "https://v4.gh-proxy.org/" {
		t.Fatalf("mirrors = %v", got.Mirrors)
	}

	h = mirrorModule(writeMirrorConfig(t, "data_dir: /srv/saopanel\nmirror:\n  mode: direct\n"), nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/mirror", "", true))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET stored = %d (%s)", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "direct" {
		t.Fatalf("stored GET = %+v", got)
	}
}

func TestMirrorRequiresAdmin(t *testing.T) {
	h := mirrorModule(writeMirrorConfig(t, "data_dir: /srv/saopanel\n"), nil)
	for _, tc := range []struct {
		method string
		body   string
	}{
		{http.MethodGet, ""},
		{http.MethodPut, `{"mode":"auto"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request(tc.method, "/mirror", tc.body, false))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s non-admin = %d", tc.method, rec.Code)
		}
	}
}

func TestMirrorPutSavesAndReloadsUpdate(t *testing.T) {
	path := writeMirrorConfig(t, "# keep this comment\ndata_dir: /srv/saopanel\n")
	svc := update.New(update.Options{
		Settings: update.Settings{
			Enabled: true, Channel: "stable", URL: "https://example.test/versions.json",
			IntervalHours: 24, MirrorMode: "auto",
		},
		LoadSettings: func() (update.Settings, error) {
			cfg, err := config.Load(path)
			if err != nil {
				return update.Settings{}, err
			}
			return update.Settings{
				Enabled: true, Channel: "stable", URL: "https://example.test/versions.json",
				IntervalHours: 24, MirrorMode: cfg.ResolvedMirrorMode(),
			}, nil
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	h := mirrorModule(path, svc)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/mirror", `{"mode":"mirror"}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	var got mirrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "mirror" || len(got.Mirrors) != 2 || got.DefaultMode != "auto" {
		t.Fatalf("PUT response = %+v", got)
	}
	if svc.Settings().MirrorMode != "mirror" {
		t.Fatalf("update mirror after reload = %q", svc.Settings().MirrorMode)
	}
	saved, err := config.ReadMirrorSettings(path)
	if err != nil || saved.Mode != "mirror" {
		t.Fatalf("persisted = %+v, %v", saved, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# keep this comment") {
		t.Fatalf("comment lost:\n%s", raw)
	}
}

func TestMirrorPutReloadFailureKeepsOtherUpdateFields(t *testing.T) {
	path := writeMirrorConfig(t, "data_dir: /srv/saopanel\n")
	svc := update.New(update.Options{
		Settings: update.Settings{
			Enabled: true, Channel: "beta", URL: "https://feed.test/versions.json",
			IntervalHours: 6, MirrorMode: "auto",
		},
		LoadSettings: func() (update.Settings, error) {
			return update.Settings{}, errors.New("reload failed")
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	h := mirrorModule(path, svc)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodPut, "/mirror", `{"mode":"direct"}`, true))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d (%s)", rec.Code, rec.Body.String())
	}
	got := svc.Settings()
	if got.MirrorMode != "direct" || !got.Enabled || got.Channel != "beta" ||
		got.URL != "https://feed.test/versions.json" || got.IntervalHours != 6 {
		t.Fatalf("fallback settings = %+v", got)
	}
}

func TestMirrorPutValidationAndErrors(t *testing.T) {
	path := writeMirrorConfig(t, "data_dir: /srv/saopanel\n")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := mirrorModule(path, nil)
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"unknown field", `{"mode":"auto","extra":1}`, http.StatusBadRequest},
		{"malformed", `not json`, http.StatusBadRequest},
		{"missing mode", `{}`, http.StatusUnprocessableEntity},
		{"invalid mode", `{"mode":"nightly"}`, http.StatusUnprocessableEntity},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request(http.MethodPut, "/mirror", tc.body, true))
		if rec.Code != tc.want {
			t.Fatalf("%s = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
		if tc.name == "invalid mode" && !strings.Contains(rec.Body.String(), "invalid_args") {
			t.Fatalf("invalid mode body = %s", rec.Body.String())
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("rejected requests modified panel.yaml")
	}
}

func TestMirrorUnavailableWithoutConfigPath(t *testing.T) {
	m := New(Deps{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	for _, tc := range []struct {
		method string
		body   string
	}{
		{http.MethodGet, ""},
		{http.MethodPut, `{"mode":"auto"}`},
	} {
		rec := httptest.NewRecorder()
		m.HTTP().ServeHTTP(rec, request(tc.method, "/mirror", tc.body, true))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without config path = %d", tc.method, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "settings_unavailable") {
			t.Fatalf("%s body = %s", tc.method, rec.Body.String())
		}
	}
}

func TestMirrorResponseUsesOfficialList(t *testing.T) {
	got := mirrorConfigResponse(mirror.ModeAuto)
	if len(got.Mirrors) != len(mirror.OfficialMirrors) {
		t.Fatalf("mirrors = %v", got.Mirrors)
	}
}
