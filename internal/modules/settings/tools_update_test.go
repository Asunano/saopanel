package settings

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/update"
)

func updateToolModule(svc *update.Service) *Module {
	return New(Deps{Update: svc, Logger: testPanelLogger()})
}

func TestPanelUpdateToolsUnavailableWithoutService(t *testing.T) {
	m := New(Deps{Logger: testPanelLogger()})
	for _, name := range []string{"panel.update.status", "panel.update.check"} {
		tl := panelToolByName(t, m, name)
		if _, err := tl.Call(context.Background(), nil); panelCode(err) != "update_unavailable" {
			t.Fatalf("%s = %v, want update_unavailable", name, err)
		}
	}
}

func TestPanelUpdateStatusAndManualCheckIgnoresAutoDisabled(t *testing.T) {
	svc := update.New(update.Options{
		CurrentVersion: "0.1.0", Arch: "amd64",
		Settings: update.Settings{
			Enabled: false, Channel: "stable", IntervalHours: 24,
		},
		Logger: testPanelLogger(),
	})
	m := updateToolModule(svc)
	statusTool := panelToolByName(t, m, "panel.update.status")
	got, err := statusTool.Call(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	status, ok := got.(update.Status)
	if !ok || status.Current != "0.1.0" || status.Arch != "amd64" ||
		status.Channel != "stable" || status.Enabled {
		t.Fatalf("status = %#v", got)
	}

	checkTool := panelToolByName(t, m, "panel.update.check")
	// Auto-check off does not block an explicit check; the missing URL is the
	// next gate and proves the manual path reached configuration validation.
	if _, err := checkTool.Call(context.Background(), nil); panelCode(err) != "update_url_empty" {
		t.Fatalf("manual check while auto disabled = %v, want update_url_empty", err)
	}
}

func TestPanelUpdateCheckErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings update.Settings
		want     string
	}{
		{
			name: "url",
			settings: update.Settings{
				Enabled: true, Channel: "stable", IntervalHours: 24,
			},
			want: "update_url_empty",
		},
		{
			name: "pubkey",
			settings: update.Settings{
				Enabled: true, Channel: "stable", IntervalHours: 24,
				URL: "https://example.test/versions.json",
			},
			want: "update_pubkey_missing",
		},
	} {
		svc := update.New(update.Options{
			CurrentVersion: "0.1.0", Settings: tc.settings, Logger: testPanelLogger(),
		})
		tl := panelToolByName(t, updateToolModule(svc), "panel.update.check")
		if _, err := tl.Call(context.Background(), nil); panelCode(err) != tc.want {
			t.Fatalf("%s = %v, want %s", tc.name, err, tc.want)
		}
	}
}

func TestPanelUpdateCheckReturnsStatusThenRateLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	svc := update.New(update.Options{
		CurrentVersion: "0.1.0",
		Settings: update.Settings{
			Enabled: true, Channel: "stable", IntervalHours: 24,
			URL:    server.URL + "/versions.json",
			PubKey: base64.RawStdEncoding.EncodeToString(pub),
		},
		ManualEvery: time.Hour,
		Logger:      testPanelLogger(),
	})
	tl := panelToolByName(t, updateToolModule(svc), "panel.update.check")
	got, err := tl.Call(context.Background(), nil)
	if err != nil {
		t.Fatalf("first check = %v", err)
	}
	status, ok := got.(update.Status)
	if !ok || status.Current != "0.1.0" || status.CheckedAt == "" || status.Error == "" {
		t.Fatalf("first status = %#v", got)
	}
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "update_rate_limited" {
		t.Fatalf("second check = %v, want update_rate_limited", err)
	}
}
